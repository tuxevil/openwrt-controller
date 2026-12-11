package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"openwrt-controller/internal/database"
)

var (
	sentinelCaseRunMu                sync.Mutex
	sentinelCaseRuns                 = map[string]time.Time{}
	ErrSentinelProposalUnknownDevice = errors.New("proposal device_id does not match a managed device")
)

// Conversation lifecycle stored in sentinel_conversations.status.
// Archiving is reversible and keeps messages/runs; hard delete is a
// separate, explicit operation available only from the archived view.
const (
	SentinelConversationOpen     = "OPEN"
	SentinelConversationArchived = "ARCHIVED"
)

var ErrSentinelConversationArchived = fmt.Errorf("conversation is archived")

type SentinelConversation struct {
	ID        string                `json:"id"`
	Title     string                `json:"title"`
	Status    string                `json:"status"`
	CreatedBy string                `json:"created_by"`
	CreatedAt time.Time             `json:"created_at"`
	UpdatedAt time.Time             `json:"updated_at"`
	Messages  []SentinelMessageView `json:"messages,omitempty"`
}

type SentinelMessageView struct {
	ID        string          `json:"id"`
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	Metadata  json.RawMessage `json:"metadata,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

type SentinelCase struct {
	ID             string          `json:"id"`
	Fingerprint    string          `json:"fingerprint"`
	Source         string          `json:"source"`
	SiteID         string          `json:"site_id,omitempty"`
	DeviceID       string          `json:"device_id,omitempty"`
	Severity       string          `json:"severity"`
	Status         string          `json:"status"`
	Title          string          `json:"title"`
	Summary        string          `json:"summary"`
	Evidence       json.RawMessage `json:"evidence,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	ResolvedAt     *time.Time      `json:"resolved_at,omitempty"`
	AcknowledgedAt *time.Time      `json:"acknowledged_at,omitempty"`
	AcknowledgedBy string          `json:"acknowledged_by,omitempty"`
}

type SentinelNote struct {
	ID        string    `json:"id"`
	SiteID    string    `json:"site_id,omitempty"`
	DeviceID  string    `json:"device_id,omitempty"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type SentinelProposal struct {
	ID             string          `json:"id"`
	CaseID         string          `json:"case_id,omitempty"`
	ConversationID string          `json:"conversation_id,omitempty"`
	DeviceID       string          `json:"device_id"`
	Config         string          `json:"config"`
	Summary        string          `json:"summary"`
	Plan           json.RawMessage `json:"plan"`
	Status         string          `json:"status"`
	BlockedReason  string          `json:"blocked_reason,omitempty"`
	CreatedBy      string          `json:"created_by"`
	ApprovedBy     string          `json:"approved_by,omitempty"`
	ApprovedAt     *time.Time      `json:"approved_at,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	ExpiresAt      time.Time       `json:"expires_at"`
}

type SentinelRun struct {
	ID             string            `json:"id"`
	ConversationID string            `json:"conversation_id"`
	SiteID         string            `json:"site_id,omitempty"`
	Query          string            `json:"query"`
	Status         string            `json:"status"`
	Answer         string            `json:"answer,omitempty"`
	Evidence       json.RawMessage   `json:"evidence,omitempty"`
	ProposalID     string            `json:"proposal_id,omitempty"`
	Proposal       *SentinelProposal `json:"proposal,omitempty"`
	Error          string            `json:"error,omitempty"`
	CreatedBy      string            `json:"created_by"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

const SentinelHistoryRetentionDays = 90

func QueueSentinelMessage(schema, conversationID, query, createdBy string) (SentinelRun, error) {
	return QueueSentinelMessageForSite(schema, conversationID, query, "", createdBy)
}

func QueueSentinelMessageForSite(schema, conversationID, query, siteID, createdBy string) (SentinelRun, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelRun{}, err
	}
	if strings.TrimSpace(query) == "" || len(query) > 8000 {
		return SentinelRun{}, fmt.Errorf("query must contain between 1 and 8000 characters")
	}
	conversation, err := GetSentinelConversation(schema, conversationID)
	if err != nil {
		return SentinelRun{}, err
	}
	if conversation.Status == SentinelConversationArchived {
		return SentinelRun{}, ErrSentinelConversationArchived
	}
	if err := appendSentinelMessage(schema, conversationID, "user", query, nil); err != nil {
		return SentinelRun{}, err
	}
	var run SentinelRun
	err = database.DB.QueryRow(fmt.Sprintf(`INSERT INTO %s.sentinel_runs (conversation_id, site_id, query, created_by)
		VALUES ($1, NULLIF($2, '')::uuid, $3, $4) RETURNING id::text, conversation_id::text, COALESCE(site_id::text,''), query, status, COALESCE(answer,''), evidence,
		COALESCE(proposal_id::text,''), COALESCE(error,''), created_by, created_at, updated_at`, safeSchema), conversationID, siteID, query, createdBy).
		Scan(&run.ID, &run.ConversationID, &run.SiteID, &run.Query, &run.Status, &run.Answer, &run.Evidence, &run.ProposalID, &run.Error, &run.CreatedBy, &run.CreatedAt, &run.UpdatedAt)
	return run, err
}

func RunSentinelMessage(schema, runID string) {
	if database.DB == nil {
		return
	}
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		logSentinelInvestigationError(runID, err)
		return
	}
	var conversationID, siteID, query string
	var createdBy string
	err = database.DB.QueryRow(fmt.Sprintf(`UPDATE %s.sentinel_runs SET status = 'RUNNING', updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND status = 'QUEUED' RETURNING conversation_id::text, COALESCE(site_id::text,''), query, created_by`, safeSchema), runID).Scan(&conversationID, &siteID, &query, &createdBy)
	if err == sql.ErrNoRows {
		return
	}
	if err != nil {
		logSentinelInvestigationError(runID, err)
		return
	}
	history, err := loadSentinelHistory(schema, conversationID)
	if err != nil {
		failSentinelRun(safeSchema, runID, err)
		return
	}
	result, err := runSentinelInvestigationForSite(schema, history, query, siteID)
	if err != nil {
		failSentinelRun(safeSchema, runID, err)
		return
	}
	metadata, _ := json.Marshal(map[string]interface{}{
		"evidence": result.Evidence, "tool_calls": result.ToolCalls, "rounds": result.Rounds,
		"llm_model": result.LLMModel, "tokens_used": result.TokensUsed,
	})
	if err := appendSentinelMessage(schema, conversationID, "assistant", result.Answer, metadata); err != nil {
		failSentinelRun(safeSchema, runID, err)
		return
	}
	proposalID := ""
	if result.Proposal != nil && sentinelAutonomyMode(os.Getenv) != "observe" {
		proposal, proposalErr := CreateSentinelProposal(schema, conversationID, "", createdBy, result.Proposal)
		if proposalErr != nil {
			failSentinelRun(safeSchema, runID, proposalErr)
			return
		}
		maybeAutoApproveGuardedProposal(schema, &proposal)
		proposalID = proposal.ID
	}
	evidence, evidenceErr := json.Marshal(result.Evidence)
	if evidenceErr != nil {
		logSentinelInvestigationError(runID, evidenceErr)
		evidence = []byte("[]")
	}
	_, err = database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_runs SET status = 'COMPLETED', answer = $1,
		evidence = $2, proposal_id = NULLIF($3, '')::uuid, updated_at = CURRENT_TIMESTAMP WHERE id = $4`, safeSchema), result.Answer, evidence, proposalID, runID)
	if err != nil {
		logSentinelInvestigationError(runID, err)
	}
}

func failSentinelRun(safeSchema, runID string, investigationErr error) {
	_, _ = database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_runs SET status = 'FAILED', error = $1,
        updated_at = CURRENT_TIMESTAMP WHERE id = $2`, safeSchema), investigationErr.Error(), runID)
	logSentinelInvestigationError(runID, investigationErr)
}

func GetSentinelRun(schema, runID string) (SentinelRun, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelRun{}, err
	}
	var run SentinelRun
	err = database.DB.QueryRow(fmt.Sprintf(`SELECT id::text, conversation_id::text, COALESCE(site_id::text,''), query, status, COALESCE(answer,''), evidence,
        COALESCE(proposal_id::text,''), COALESCE(error,''), created_by, created_at, updated_at
        FROM %s.sentinel_runs WHERE id = $1`, safeSchema), runID).
		Scan(&run.ID, &run.ConversationID, &run.SiteID, &run.Query, &run.Status, &run.Answer, &run.Evidence, &run.ProposalID, &run.Error, &run.CreatedBy, &run.CreatedAt, &run.UpdatedAt)
	run.Answer = redactSentinelSecrets(run.Answer)
	if err == nil && run.ProposalID != "" {
		if proposal, proposalErr := GetSentinelProposal(schema, run.ProposalID); proposalErr == nil {
			run.Proposal = &proposal
		}
	}
	return run, err
}

// SweepSentinelHistory removes completed conversational history after the
// retention window while preserving unresolved cases and infrastructure notes.
func SweepSentinelHistory(ctx context.Context, days int) (int64, error) {
	if days < 1 {
		days = SentinelHistoryRetentionDays
	}
	if database.DB == nil {
		return 0, nil
	}
	tenants, err := ListTenants()
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	var total int64
	for _, tenant := range tenants {
		schema, err := database.SafeTenantSchema(tenant.SchemaAlias)
		if err != nil {
			continue
		}
		if err := ensureSentinelLearningTables(schema); err != nil {
			return total, err
		}
		result, err := database.DB.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s.sentinel_messages m USING %s.sentinel_conversations c
            WHERE m.conversation_id = c.id AND c.updated_at < $1`, schema, schema), cutoff)
		if err != nil {
			return total, err
		}
		count, _ := result.RowsAffected()
		total += count
		result, err = database.DB.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s.sentinel_conversations WHERE updated_at < $1`, schema), cutoff)
		if err != nil {
			return total, err
		}
		count, _ = result.RowsAffected()
		total += count
		result, err = database.DB.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s.sentinel_proposals
            WHERE created_at < $1 AND status <> 'PENDING'`, schema), cutoff)
		if err != nil {
			return total, err
		}
		count, _ = result.RowsAffected()
		total += count
		result, err = database.DB.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s.sentinel_cases c
            WHERE c.resolved_at IS NOT NULL AND c.resolved_at < $1
            AND NOT EXISTS (
                SELECT 1 FROM %s.sentinel_learned_memories m
                WHERE m.validation_state IN ('CANDIDATE','VALIDATED')
                AND m.expires_at > CURRENT_TIMESTAMP
                AND (
                    m.source_case_id = c.id
                    OR EXISTS (SELECT 1 FROM jsonb_array_elements(m.evidence_refs) e WHERE e->>'case_id' = c.id::text)
                    OR EXISTS (SELECT 1 FROM jsonb_array_elements(m.counter_evidence_refs) e WHERE e->>'case_id' = c.id::text)
                )
            )
            AND NOT EXISTS (
                SELECT 1 FROM %s.sentinel_skills s
                WHERE s.source_case_id = c.id
                AND s.state IN ('DRAFT','VALIDATED','SHADOW','TRUSTED')
            )`, schema, schema, schema), cutoff)
		if err != nil {
			return total, err
		}
		count, _ = result.RowsAffected()
		total += count
	}
	return total, nil
}

// ProcessSentinelMessage persists the operator message, runs the bounded
// read-only investigation, persists the answer, and records any proposal. It
// intentionally keeps execution separate from proposal creation.
func ProcessSentinelMessage(schema, conversationID, query, createdBy string) (SentinelInvestigationResult, *SentinelProposal, error) {
	return ProcessSentinelMessageForSite(schema, conversationID, query, "", createdBy)
}

func ProcessSentinelMessageForSite(schema, conversationID, query, siteID, createdBy string) (SentinelInvestigationResult, *SentinelProposal, error) {
	if strings.TrimSpace(query) == "" || len(query) > 8000 {
		return SentinelInvestigationResult{}, nil, fmt.Errorf("query must contain between 1 and 8000 characters")
	}
	if _, err := GetSentinelConversation(schema, conversationID); err != nil {
		return SentinelInvestigationResult{}, nil, err
	}
	history, err := loadSentinelHistory(schema, conversationID)
	if err != nil {
		return SentinelInvestigationResult{}, nil, err
	}
	if err := appendSentinelMessage(schema, conversationID, "user", query, nil); err != nil {
		return SentinelInvestigationResult{}, nil, err
	}
	result, err := runSentinelInvestigationForSite(schema, history, query, siteID)
	if err != nil {
		return result, nil, err
	}
	metadata, _ := json.Marshal(map[string]interface{}{
		"evidence":    result.Evidence,
		"tool_calls":  result.ToolCalls,
		"rounds":      result.Rounds,
		"llm_model":   result.LLMModel,
		"tokens_used": result.TokensUsed,
	})
	if err := appendSentinelMessage(schema, conversationID, "assistant", result.Answer, metadata); err != nil {
		return result, nil, err
	}
	if result.Proposal == nil || sentinelAutonomyMode(os.Getenv) == "observe" {
		return result, nil, nil
	}
	proposal, err := CreateSentinelProposal(schema, conversationID, "", createdBy, result.Proposal)
	if err != nil {
		return result, nil, err
	}
	maybeAutoApproveGuardedProposal(schema, &proposal)
	return result, &proposal, nil
}

func sentinelSchema(schema string) (string, error) {
	return database.SafeSchemaIdent(schema)
}

func CreateSentinelConversation(schema, title, createdBy string) (SentinelConversation, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelConversation{}, err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Sentinel investigation"
	}
	if len(title) > 200 {
		title = title[:200]
	}
	var conversation SentinelConversation
	err = database.DB.QueryRow(fmt.Sprintf(`INSERT INTO %s.sentinel_conversations (title, created_by)
        VALUES ($1, $2) RETURNING id::text, title, status, created_by, created_at, updated_at`, safeSchema), title, createdBy).
		Scan(&conversation.ID, &conversation.Title, &conversation.Status, &conversation.CreatedBy, &conversation.CreatedAt, &conversation.UpdatedAt)
	return conversation, err
}

func ListSentinelConversations(schema string, limit int) ([]SentinelConversation, error) {
	return ListSentinelConversationsWithArchived(schema, limit, false)
}

// ListSentinelConversationsWithArchived lists either the active
// conversations (default, archived excluded) or only the archived
// ones, so the console can offer a reversible archive view.
func ListSentinelConversationsWithArchived(schema string, limit int, archived bool) ([]SentinelConversation, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	statusFilter := "status <> $2"
	statusArg := SentinelConversationArchived
	if archived {
		statusFilter = "status = $2"
	}
	rows, err := database.DB.Query(fmt.Sprintf(`SELECT id::text, title, status, created_by, created_at, updated_at
        FROM %s.sentinel_conversations WHERE %s ORDER BY updated_at DESC LIMIT $1`, safeSchema, statusFilter), limit, statusArg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SentinelConversation{}
	for rows.Next() {
		var item SentinelConversation
		if err := rows.Scan(&item.ID, &item.Title, &item.Status, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func GetSentinelConversation(schema, conversationID string) (SentinelConversation, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelConversation{}, err
	}
	var conversation SentinelConversation
	err = database.DB.QueryRow(fmt.Sprintf(`SELECT id::text, title, status, created_by, created_at, updated_at
        FROM %s.sentinel_conversations WHERE id = $1`, safeSchema), conversationID).
		Scan(&conversation.ID, &conversation.Title, &conversation.Status, &conversation.CreatedBy, &conversation.CreatedAt, &conversation.UpdatedAt)
	if err != nil {
		return conversation, err
	}
	conversation.Messages, err = listSentinelMessageViews(safeSchema, conversationID)
	return conversation, err
}

// SetSentinelConversationArchived toggles the reversible archive
// state of a conversation. Archived conversations disappear from the
// default list and reject new messages until restored.
func SetSentinelConversationArchived(schema, conversationID string, archived bool) (SentinelConversation, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelConversation{}, err
	}
	status := SentinelConversationArchived
	if !archived {
		status = SentinelConversationOpen
	}
	var conversation SentinelConversation
	err = database.DB.QueryRow(fmt.Sprintf(`UPDATE %s.sentinel_conversations
		SET status = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1
		RETURNING id::text, title, status, created_by, created_at, updated_at`, safeSchema), conversationID, status).
		Scan(&conversation.ID, &conversation.Title, &conversation.Status, &conversation.CreatedBy, &conversation.CreatedAt, &conversation.UpdatedAt)
	return conversation, err
}

// DeleteSentinelConversation hard-deletes a conversation. Messages
// and runs cascade; proposals keep their row with conversation_id
// set NULL by the FK, so approval history is not lost.
func DeleteSentinelConversation(schema, conversationID string) error {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return err
	}
	result, err := database.DB.Exec(fmt.Sprintf(`DELETE FROM %s.sentinel_conversations WHERE id = $1`, safeSchema), conversationID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func listSentinelMessageViews(safeSchema, conversationID string) ([]SentinelMessageView, error) {
	rows, err := database.DB.Query(fmt.Sprintf(`SELECT id::text, role, content, metadata, created_at
        FROM %s.sentinel_messages WHERE conversation_id = $1 ORDER BY created_at ASC`, safeSchema), conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SentinelMessageView{}
	for rows.Next() {
		var item SentinelMessageView
		if err := rows.Scan(&item.ID, &item.Role, &item.Content, &item.Metadata, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Content = redactSentinelSecrets(item.Content)
		result = append(result, item)
	}
	return result, rows.Err()
}

func loadSentinelHistory(schema, conversationID string) ([]SentinelStoredMessage, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return nil, err
	}
	rows, err := database.DB.Query(fmt.Sprintf(`SELECT role, content FROM %s.sentinel_messages
        WHERE conversation_id = $1 ORDER BY created_at ASC`, safeSchema), conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SentinelStoredMessage{}
	for rows.Next() {
		var item SentinelStoredMessage
		if err := rows.Scan(&item.Role, &item.Content); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func appendSentinelMessage(schema, conversationID, role, content string, metadata interface{}) error {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return err
	}
	if role != "user" && role != "assistant" && role != "system" && role != "tool" {
		return fmt.Errorf("invalid sentinel message role")
	}
	if strings.TrimSpace(content) == "" || len(content) > 50000 {
		return fmt.Errorf("invalid sentinel message content")
	}
	_, err = database.DB.Exec(fmt.Sprintf(`INSERT INTO %s.sentinel_messages (conversation_id, role, content, metadata)
        VALUES ($1, $2, $3, COALESCE($4::jsonb, '{}'::jsonb))`, safeSchema), conversationID, role, redactSentinelSecrets(content), metadata)
	if err != nil {
		return err
	}
	_, err = database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_conversations SET updated_at = CURRENT_TIMESTAMP WHERE id = $1`, safeSchema), conversationID)
	return err
}

func OpenSentinelCase(schema, source, siteID, deviceID, severity, title, summary string, evidence interface{}) (string, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return "", err
	}
	fingerprint := strings.Join([]string{source, siteID, deviceID, title}, ":")
	evidenceJSON, err := json.Marshal(evidence)
	if err != nil {
		return "", err
	}
	var existing string
	err = database.DB.QueryRow(fmt.Sprintf(`SELECT id::text FROM %s.sentinel_cases
        WHERE fingerprint = $1 AND status IN ('OPEN','INVESTIGATING') ORDER BY updated_at DESC LIMIT 1`, safeSchema), fingerprint).Scan(&existing)
	if err == nil {
		_, updateErr := database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_cases SET severity = $1, summary = $2,
            evidence = $3, updated_at = CURRENT_TIMESTAMP WHERE id = $4`, safeSchema), severity, summary, evidenceJSON, existing)
		return existing, updateErr
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	var id string
	err = database.DB.QueryRow(fmt.Sprintf(`INSERT INTO %s.sentinel_cases
        (fingerprint, source, site_id, device_id, severity, status, title, summary, evidence)
        VALUES ($1, $2, NULLIF($3, '')::uuid, NULLIF($4, ''), $5, 'OPEN', $6, $7, $8)
        RETURNING id::text`, safeSchema), fingerprint, source, siteID, deviceID, severity, title, summary, evidenceJSON).Scan(&id)
	return id, err
}

func InvestigateSentinelCase(schema, caseID string) {
	if database.DB == nil {
		return
	}
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		logSentinelInvestigationError(caseID, err)
		return
	}
	_, _ = database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_cases SET status = 'INVESTIGATING', updated_at = CURRENT_TIMESTAMP WHERE id = $1`, safeSchema), caseID)
	var siteID, title, summary string
	var evidence []byte
	if err := database.DB.QueryRow(fmt.Sprintf(`SELECT COALESCE(site_id::text,''), title, summary, evidence FROM %s.sentinel_cases WHERE id = $1`, safeSchema), caseID).Scan(&siteID, &title, &summary, &evidence); err != nil {
		logSentinelInvestigationError(caseID, err)
		return
	}
	query := fmt.Sprintf("Investigate proactive case %s. Event title: %s\nInitial summary: %s\nEvidence: %s", caseID, title, summary, redactSentinelSecrets(string(evidence)))
	result, err := runSentinelInvestigationForSite(schema, nil, query, siteID)
	if err != nil {
		_, _ = database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_cases SET status = 'OPEN', summary = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2`, safeSchema), "Investigation failed: "+err.Error(), caseID)
		logSentinelInvestigationError(caseID, err)
		return
	}
	resultEvidence, evidenceErr := json.Marshal(result.Evidence)
	if evidenceErr != nil {
		logSentinelInvestigationError(caseID, evidenceErr)
		resultEvidence = []byte("[]")
	}
	_, updateErr := database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_cases SET status = 'OPEN', summary = $1,
        evidence = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $3`, safeSchema), result.Answer, resultEvidence, caseID)
	if updateErr != nil {
		logSentinelInvestigationError(caseID, updateErr)
	}
	if result.Proposal != nil && sentinelAutonomyMode(os.Getenv) != "observe" {
		if created, err := CreateSentinelProposal(schema, "", caseID, "system", result.Proposal); err != nil {
			logSentinelInvestigationError(caseID, err)
		} else {
			maybeAutoApproveGuardedProposal(schema, &created)
		}
	}
}

// QueueSentinelCaseInvestigation coalesces repeated telemetry/log triggers so
// one noisy device cannot consume the entire model budget.
func QueueSentinelCaseInvestigation(schema, caseID string) {
	key := schema + ":" + caseID
	sentinelCaseRunMu.Lock()
	last, seen := sentinelCaseRuns[key]
	if seen && time.Since(last) < 5*time.Minute {
		sentinelCaseRunMu.Unlock()
		return
	}
	sentinelCaseRuns[key] = time.Now()
	sentinelCaseRunMu.Unlock()
	go InvestigateSentinelCase(schema, caseID)
}

func ListSentinelCases(schema string, limit int) ([]SentinelCase, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := database.DB.Query(fmt.Sprintf(`SELECT id::text, fingerprint, source, COALESCE(site_id::text,''),
        COALESCE(device_id,''), severity, status, title, summary, evidence, created_at, updated_at, resolved_at, acknowledged_at, COALESCE(acknowledged_by,'')
        FROM %s.sentinel_cases ORDER BY updated_at DESC LIMIT $1`, safeSchema), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SentinelCase{}
	for rows.Next() {
		var item SentinelCase
		if err := rows.Scan(&item.ID, &item.Fingerprint, &item.Source, &item.SiteID, &item.DeviceID, &item.Severity, &item.Status, &item.Title, &item.Summary, &item.Evidence, &item.CreatedAt, &item.UpdatedAt, &item.ResolvedAt, &item.AcknowledgedAt, &item.AcknowledgedBy); err != nil {
			return nil, err
		}
		item.Summary = redactSentinelSecrets(item.Summary)
		result = append(result, item)
	}
	return result, rows.Err()
}

func GetSentinelCase(schema, caseID string) (SentinelCase, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelCase{}, err
	}
	var item SentinelCase
	err = database.DB.QueryRow(fmt.Sprintf(`SELECT id::text, fingerprint, source, COALESCE(site_id::text,''),
        COALESCE(device_id,''), severity, status, title, summary, evidence, created_at, updated_at, resolved_at
        FROM %s.sentinel_cases WHERE id = $1`, safeSchema), caseID).Scan(&item.ID, &item.Fingerprint, &item.Source, &item.SiteID, &item.DeviceID, &item.Severity, &item.Status, &item.Title, &item.Summary, &item.Evidence, &item.CreatedAt, &item.UpdatedAt, &item.ResolvedAt)
	if err != nil {
		return item, err
	}
	item.Summary = redactSentinelSecrets(item.Summary)
	return item, nil
}

// GetSentinelCaseForSite returns a reduced case view for an assigned external site.
func GetSentinelCaseForSite(ctx context.Context, schema, siteID, caseID string) (SentinelCase, error) {
	safeSchema, err := database.SafeSQLSchemaIdent(schema)
	if err != nil {
		return SentinelCase{}, err
	}
	var item SentinelCase
	err = database.DB.QueryRowContext(ctx, fmt.Sprintf(`SELECT id::text, site_id::text, severity, status, title, summary, updated_at
		FROM %s.sentinel_cases WHERE site_id = $1 AND id = $2`, safeSchema), siteID, caseID).
		Scan(&item.ID, &item.SiteID, &item.Severity, &item.Status, &item.Title, &item.Summary, &item.UpdatedAt)
	item.Title = redactSentinelSecrets(item.Title)
	item.Summary = redactSentinelSecrets(item.Summary)
	return item, err
}

// ListSentinelCasesForSite returns recent reduced case views scoped strictly to
// an assigned external site (for MCP / external AI assistant callers).
func ListSentinelCasesForSite(ctx context.Context, schema, siteID string, limit int) ([]SentinelCase, error) {
	safeSchema, err := database.SafeSQLSchemaIdent(schema)
	if err != nil {
		return nil, err
	}
	if limit < 1 || limit > 50 {
		limit = 20
	}
	rows, err := database.DB.QueryContext(ctx, fmt.Sprintf(`SELECT id::text, site_id::text, severity, status, title, summary, updated_at
		FROM %s.sentinel_cases WHERE site_id = $1 ORDER BY updated_at DESC LIMIT $2`, safeSchema), siteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SentinelCase{}
	for rows.Next() {
		var item SentinelCase
		if err := rows.Scan(&item.ID, &item.SiteID, &item.Severity, &item.Status, &item.Title, &item.Summary, &item.UpdatedAt); err != nil {
			continue
		}
		item.Title = redactSentinelSecrets(item.Title)
		item.Summary = redactSentinelSecrets(item.Summary)
		out = append(out, item)
	}
	return out, rows.Err()
}

func CreateSentinelNote(schema, siteID, deviceID, title, content, createdBy string) (SentinelNote, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelNote{}, err
	}
	if strings.TrimSpace(title) == "" || strings.TrimSpace(content) == "" || len(content) > 20000 {
		return SentinelNote{}, fmt.Errorf("note title and content are required")
	}
	var note SentinelNote
	err = database.DB.QueryRow(fmt.Sprintf(`INSERT INTO %s.sentinel_notes (site_id, device_id, title, content, created_by)
        VALUES (NULLIF($1, '')::uuid, NULLIF($2, ''), $3, $4, $5)
        RETURNING id::text, COALESCE(site_id::text,''), COALESCE(device_id,''), title, content, created_by, created_at, updated_at`, safeSchema), siteID, deviceID, title, content, createdBy).
		Scan(&note.ID, &note.SiteID, &note.DeviceID, &note.Title, &note.Content, &note.CreatedBy, &note.CreatedAt, &note.UpdatedAt)
	return note, err
}

func ListSentinelNotes(schema, siteID, deviceID string, limit int) ([]SentinelNote, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	query := fmt.Sprintf(`SELECT id::text, COALESCE(site_id::text,''), COALESCE(device_id,''), title, content, created_by, created_at, updated_at
        FROM %s.sentinel_notes WHERE 1=1`, safeSchema)
	args := []interface{}{}
	if siteID != "" {
		args = append(args, siteID)
		query += fmt.Sprintf(" AND site_id = $%d", len(args))
	}
	if deviceID != "" {
		args = append(args, deviceID)
		query += fmt.Sprintf(" AND device_id = $%d", len(args))
	}
	args = append(args, limit)
	query += fmt.Sprintf(" ORDER BY updated_at DESC LIMIT $%d", len(args))
	rows, err := database.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SentinelNote{}
	for rows.Next() {
		var note SentinelNote
		if err := rows.Scan(&note.ID, &note.SiteID, &note.DeviceID, &note.Title, &note.Content, &note.CreatedBy, &note.CreatedAt, &note.UpdatedAt); err != nil {
			return nil, err
		}
		note.Content = redactSentinelSecrets(note.Content)
		result = append(result, note)
	}
	return result, rows.Err()
}

func DeleteSentinelNote(schema, noteID string) error {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return err
	}
	_, err = database.DB.Exec(fmt.Sprintf("DELETE FROM %s.sentinel_notes WHERE id = $1", safeSchema), noteID)
	return err
}

func UpdateSentinelNote(schema, noteID, title, content string) (SentinelNote, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelNote{}, err
	}
	if strings.TrimSpace(title) == "" || strings.TrimSpace(content) == "" || len(content) > 20000 {
		return SentinelNote{}, fmt.Errorf("note title and content are required")
	}
	var note SentinelNote
	err = database.DB.QueryRow(fmt.Sprintf(`UPDATE %s.sentinel_notes SET title = $1, content = $2,
        updated_at = CURRENT_TIMESTAMP WHERE id = $3
        RETURNING id::text, COALESCE(site_id::text,''), COALESCE(device_id,''), title, content, created_by, created_at, updated_at`, safeSchema), title, content, noteID).
		Scan(&note.ID, &note.SiteID, &note.DeviceID, &note.Title, &note.Content, &note.CreatedBy, &note.CreatedAt, &note.UpdatedAt)
	return note, err
}

func CreateSentinelProposal(schema, conversationID, caseID, createdBy string, draft *SentinelProposalDraft) (SentinelProposal, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelProposal{}, err
	}
	if draft == nil {
		return SentinelProposal{}, fmt.Errorf("proposal is required")
	}
	status := "PENDING"
	blockedReason := draft.BlockedReason
	var plan []byte
	if err := validateSentinelProposal(draft); err != nil {
		blockedReason = err.Error()
	}
	if strings.TrimSpace(blockedReason) != "" {
		status = "BLOCKED"
		plan, _ = json.Marshal(draft)
	} else {
		operation, err := NewDeviceOperationPlan(draft.Config, draft.Commands, draft.HealthChecks, false)
		if err != nil {
			return SentinelProposal{}, err
		}
		operation.Kind = draft.Kind
		operation.OperationalAction = draft.OperationalAction
		operation.ClientMAC = draft.ClientMAC
		operation.Service = draft.Service
		operation.ExpectedMetric = draft.ExpectedOutcome.Metric
		operation.ExpectedDirection = draft.ExpectedOutcome.Direction
		operation.ExpectedWindowMin = draft.ExpectedOutcome.WindowMinutes
		plan, err = json.Marshal(operation)
		if err != nil {
			return SentinelProposal{}, err
		}
	}
	var deviceExists bool
	// #nosec G201 -- safeSchema is validated by sentinelSchema; device_id is parameterized.
	if err := database.DB.QueryRow(fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s.devices WHERE id = $1)", safeSchema), draft.DeviceID).Scan(&deviceExists); err != nil {
		return SentinelProposal{}, err
	}
	if !deviceExists {
		return SentinelProposal{}, fmt.Errorf("%w: %s", ErrSentinelProposalUnknownDevice, draft.DeviceID)
	}
	var proposal SentinelProposal
	err = database.DB.QueryRow(fmt.Sprintf(`INSERT INTO %s.sentinel_proposals
        (conversation_id, case_id, device_id, config, summary, plan, status, blocked_reason, created_by, expires_at)
        VALUES (NULLIF($1,'')::uuid, NULLIF($2,'')::uuid, $3, $4, $5, $6, $7, NULLIF($8,''), $9, CURRENT_TIMESTAMP + INTERVAL '30 minutes')
        RETURNING id::text, COALESCE(case_id::text,''), COALESCE(conversation_id::text,''), device_id, config, summary, plan, status,
        COALESCE(blocked_reason,''), created_by, COALESCE(approved_by,''), approved_at, created_at, expires_at`, safeSchema), conversationID, caseID, draft.DeviceID, draft.Config, draft.Summary, plan, status, blockedReason, createdBy).
		Scan(&proposal.ID, &proposal.CaseID, &proposal.ConversationID, &proposal.DeviceID, &proposal.Config, &proposal.Summary, &proposal.Plan, &proposal.Status, &proposal.BlockedReason, &proposal.CreatedBy, &proposal.ApprovedBy, &proposal.ApprovedAt, &proposal.CreatedAt, &proposal.ExpiresAt)
	if err == nil {
		eventName := "proposal_pending"
		title := "Sentinel creó una propuesta para tu aprobación"
		if status == "BLOCKED" {
			eventName = "proposal_blocked"
			title = "Sentinel creó una propuesta bloqueada"
		}
		if _, _, nErr := QueueSentinelNotification(schema, SentinelNotificationInput{
			Event:      eventName,
			Severity:   "HIGH",
			Priority:   "high",
			Title:      title,
			Body:       fmt.Sprintf("%s · %s · %s", proposal.Summary, proposal.DeviceID, proposal.Config),
			DeviceID:   proposal.DeviceID,
			CaseID:     proposal.CaseID,
			ProposalID: proposal.ID,
			DedupeKey:  "proposal:" + proposal.ID,
		}); nErr != nil {
			log.Printf("[SENTINEL_NOTIFICATIONS] queue proposal notification failed: %v", nErr)
		}
	}
	return proposal, err
}

func ListSentinelProposals(schema, status string, limit int) ([]SentinelProposal, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	query := fmt.Sprintf(`SELECT id::text, COALESCE(case_id::text,''), COALESCE(conversation_id::text,''), device_id, config, summary, plan, status,
        COALESCE(blocked_reason,''), created_by, COALESCE(approved_by,''), approved_at, created_at, expires_at FROM %s.sentinel_proposals`, safeSchema)
	args := []interface{}{}
	if status != "" {
		args = append(args, status)
		query += " WHERE status = $1"
	}
	args = append(args, limit)
	query += fmt.Sprintf(" ORDER BY created_at DESC LIMIT $%d", len(args))
	rows, err := database.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SentinelProposal{}
	for rows.Next() {
		var item SentinelProposal
		if err := rows.Scan(&item.ID, &item.CaseID, &item.ConversationID, &item.DeviceID, &item.Config, &item.Summary, &item.Plan, &item.Status, &item.BlockedReason, &item.CreatedBy, &item.ApprovedBy, &item.ApprovedAt, &item.CreatedAt, &item.ExpiresAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func GetSentinelProposal(schema, proposalID string) (SentinelProposal, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelProposal{}, err
	}
	var item SentinelProposal
	err = database.DB.QueryRow(fmt.Sprintf(`SELECT id::text, COALESCE(case_id::text,''), COALESCE(conversation_id::text,''), device_id, config, summary, plan, status,
        COALESCE(blocked_reason,''), created_by, COALESCE(approved_by,''), approved_at, created_at, expires_at
        FROM %s.sentinel_proposals WHERE id = $1`, safeSchema), proposalID).
		Scan(&item.ID, &item.CaseID, &item.ConversationID, &item.DeviceID, &item.Config, &item.Summary, &item.Plan, &item.Status, &item.BlockedReason, &item.CreatedBy, &item.ApprovedBy, &item.ApprovedAt, &item.CreatedAt, &item.ExpiresAt)
	return item, err
}

func ApproveSentinelProposal(ctx context.Context, schema, proposalID, username string) (DeviceOperationPlan, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return DeviceOperationPlan{}, err
	}
	// Operational (R2) proposals execute controller-side after approval instead
	// of being queued as a UCI device operation. Peek at the stored plan first.
	if _, hasTx := ctx.Value(database.TxKey).(*sql.Tx); !hasTx && database.DB != nil {
		var peekPlan []byte
		// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
		peekErr := database.DB.QueryRowContext(ctx, fmt.Sprintf(`SELECT plan FROM %s.sentinel_proposals
			WHERE id = $1 AND status = 'PENDING' AND COALESCE(BTRIM(blocked_reason), '') = '' AND expires_at > CURRENT_TIMESTAMP`, safeSchema), proposalID).Scan(&peekPlan)
		if peekErr == nil {
			var peek DeviceOperationPlan
			if jsonErr := json.Unmarshal(peekPlan, &peek); jsonErr == nil && peek.Kind == "operational_action" {
				return approveOperationalSentinelProposal(ctx, schema, safeSchema, proposalID, username, peek)
			}
		}
	}
	tx, ok := ctx.Value(database.TxKey).(*sql.Tx)
	if !ok {
		tx, err = database.DB.BeginTx(ctx, nil)
		if err != nil {
			return DeviceOperationPlan{}, err
		}
		ctx = context.WithValue(ctx, database.TxKey, tx)
	}
	defer tx.Rollback()
	var deviceID string
	var plan []byte
	err = tx.QueryRowContext(ctx, fmt.Sprintf(`UPDATE %[1]s.sentinel_proposals AS proposal SET status = 'APPROVING'
        WHERE proposal.id = $1 AND proposal.status = 'PENDING'
          AND COALESCE(BTRIM(proposal.blocked_reason), '') = '' AND proposal.expires_at > CURRENT_TIMESTAMP
          AND EXISTS (
              SELECT 1 FROM %[1]s.devices AS device
              LEFT JOIN %[1]s.sentinel_cases AS related_case ON related_case.id = proposal.case_id
              WHERE device.id = proposal.device_id
                AND (related_case.site_id IS NULL OR device.site_id = related_case.site_id)
                AND (related_case.device_id IS NULL OR device.id = related_case.device_id)
              FOR UPDATE OF device
          )
        RETURNING proposal.device_id, proposal.plan`, safeSchema), proposalID).Scan(&deviceID, &plan)
	if err == sql.ErrNoRows {
		return DeviceOperationPlan{}, fmt.Errorf("proposal expired, blocked, outside current Case scope, or already handled")
	}
	if err != nil {
		return DeviceOperationPlan{}, err
	}
	var operation DeviceOperationPlan
	if err := json.Unmarshal(plan, &operation); err != nil {
		return DeviceOperationPlan{}, fmt.Errorf("invalid proposal operation: %w", err)
	}
	queuePayload := plan
	if deviceChangeSetConfigAllowed(operation.Config) && len(operation.Commands) > 0 {
		if cs, csErr := NewDeviceChangeSet(deviceID, operation.Config, operation.Commands, "", operation.HealthChecks, ConfirmationLocalAuto); csErr == nil {
			if encodedCS, mErr := json.Marshal(cs); mErr == nil {
				queuePayload = encodedCS
				operation.PlanHash = cs.PlanHash
			}
		}
	}
	operation.Generation, err = database.QueueDeviceOperation(ctx, schema, deviceID, queuePayload)
	if err != nil {
		return DeviceOperationPlan{}, err
	}
	if _, err = tx.ExecContext(ctx, fmt.Sprintf(`UPDATE %s.sentinel_proposals SET status = 'APPROVED', approved_by = $1,
        approved_at = CURRENT_TIMESTAMP WHERE id = $2`, safeSchema), username, proposalID); err != nil {
		return DeviceOperationPlan{}, err
	}
	if err := tx.Commit(); err != nil {
		return DeviceOperationPlan{}, err
	}
	scheduleSentinelPostChangeVerification(schema, proposalID, deviceID, operation)
	return operation, nil
}

func approveOperationalSentinelProposal(ctx context.Context, schema, safeSchema, proposalID, username string, operation DeviceOperationPlan) (DeviceOperationPlan, error) {
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		return DeviceOperationPlan{}, err
	}
	defer tx.Rollback()
	var deviceID, siteID string
	// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
	err = tx.QueryRowContext(ctx, fmt.Sprintf(`UPDATE %[1]s.sentinel_proposals AS proposal SET status = 'APPROVING'
		WHERE proposal.id = $1 AND proposal.status = 'PENDING'
		  AND COALESCE(BTRIM(proposal.blocked_reason), '') = '' AND proposal.expires_at > CURRENT_TIMESTAMP
		  AND EXISTS (
		      SELECT 1 FROM %[1]s.devices AS device
		      LEFT JOIN %[1]s.sentinel_cases AS related_case ON related_case.id = proposal.case_id
		      WHERE device.id = proposal.device_id
		        AND (related_case.site_id IS NULL OR device.site_id = related_case.site_id)
		        AND (related_case.device_id IS NULL OR device.id = related_case.device_id)
		      FOR UPDATE OF device
		  )
		RETURNING proposal.device_id, COALESCE((SELECT site_id::text FROM %[1]s.devices WHERE id = proposal.device_id), '')`, safeSchema), proposalID).Scan(&deviceID, &siteID)
	if err == sql.ErrNoRows {
		return DeviceOperationPlan{}, fmt.Errorf("proposal expired, blocked, outside current Case scope, or already handled")
	}
	if err != nil {
		return DeviceOperationPlan{}, err
	}
	if err := tx.Commit(); err != nil {
		return DeviceOperationPlan{}, err
	}

	output, execErr := executeSentinelOperationalAction(ctx, schema, siteID, deviceID, operation)
	if execErr != nil {
		// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
		_, _ = database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_proposals SET status = 'FAILED', blocked_reason = $2 WHERE id = $1`, safeSchema), proposalID, redactSentinelSecrets(execErr.Error()))
		return DeviceOperationPlan{}, execErr
	}
	_ = output
	// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
	if _, err := database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_proposals SET status = 'APPROVED', approved_by = $1,
		approved_at = CURRENT_TIMESTAMP WHERE id = $2`, safeSchema), username, proposalID); err != nil {
		return DeviceOperationPlan{}, err
	}
	scheduleSentinelPostChangeVerification(schema, proposalID, deviceID, operation)
	return operation, nil
}

func RejectSentinelProposal(schema, proposalID, username, reason string) error {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		reason = "Rejected by operator"
	}
	result, err := database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_proposals SET status = 'REJECTED', approved_by = $1,
        blocked_reason = $2 WHERE id = $3 AND status = 'PENDING'`, safeSchema), username, reason, proposalID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("proposal is no longer pending")
	}
	return nil
}

// RecoverStaleSentinelRuns marks chat runs stuck in RUNNING or QUEUED for more
// than 15 minutes as FAILED so interrupted runs never remain orphaned after a
// controller restart.
func RecoverStaleSentinelRuns(schema string) (int64, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return 0, err
	}
	if database.DB == nil {
		return 0, nil
	}
	// #nosec G201 -- safeSchema is validated by sentinelSchema and contains no data values.
	res, err := database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_runs
		SET status = 'FAILED', error = 'interrupted by controller restart', updated_at = CURRENT_TIMESTAMP
		WHERE status IN ('RUNNING', 'QUEUED') AND updated_at < CURRENT_TIMESTAMP - INTERVAL '15 minutes'`, safeSchema))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// StartSentinelCaseRecovery retries investigations that were interrupted by a
// controller restart. Cases are persisted before the model call, so an
// in-flight case can be resumed without losing the original trigger.
func StartSentinelCaseRecovery(stopCh <-chan struct{}) {
	go func() {
		recoverSentinelCases()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				recoverSentinelCases()
			}
		}
	}()
}

func recoverSentinelCases() {
	if database.DB == nil {
		return
	}
	tenants, err := ListTenants()
	if err != nil {
		return
	}
	for _, tenant := range tenants {
		schema, err := database.SafeTenantSchema(tenant.SchemaAlias)
		if err != nil {
			continue
		}
		rows, err := database.DB.Query(fmt.Sprintf("SELECT id::text FROM %s.sentinel_cases WHERE status = 'INVESTIGATING' ORDER BY updated_at ASC LIMIT 10", schema))
		if err != nil {
			continue
		}
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			QueueSentinelCaseInvestigation(schema, id)
		}
	}
}
