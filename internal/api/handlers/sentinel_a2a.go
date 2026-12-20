package handlers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/auth"

	"openwrt-controller/internal/services"
)

const (
	sentinelA2AMaxBodyBytes = 65536
	sentinelA2AMaxTasks     = 200
)

type sentinelA2ARPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type sentinelA2AMessagePart struct {
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
}

type sentinelA2AMessage struct {
	Role      string                   `json:"role"`
	MessageID string                   `json:"messageId,omitempty"`
	ContextID string                   `json:"contextId,omitempty"`
	TaskID    string                   `json:"taskId,omitempty"`
	Kind      string                   `json:"kind,omitempty"`
	Parts     []sentinelA2AMessagePart `json:"parts"`
}

type sentinelA2ASendParams struct {
	Message sentinelA2AMessage `json:"message"`
}

type sentinelA2ATaskIDParams struct {
	ID string `json:"id"`
}

type sentinelA2ATaskRecord struct {
	ID             string
	ContextID      string
	TenantSchema   string
	SiteID         string
	ClientName     string
	ConversationID string
	CaseID         string
	State          string // submitted | working | completed | failed | canceled
	Message        string
	Artifacts      []map[string]any
	Proposal       *sentinelA2AProposalRef
	CreatedAt      time.Time
	UpdatedAt      time.Time
	cancel         context.CancelFunc
}

type sentinelA2AProposalRef struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	DeviceID      string `json:"device_id,omitempty"`
	Summary       string `json:"summary,omitempty"`
	BlockedReason string `json:"blocked_reason,omitempty"`
	Note          string `json:"note"`
}

type sentinelA2ATaskStore struct {
	mu    sync.Mutex
	tasks map[string]*sentinelA2ATaskRecord
	order []string
}

func newSentinelA2ATaskStore() *sentinelA2ATaskStore {
	return &sentinelA2ATaskStore{
		tasks: make(map[string]*sentinelA2ATaskRecord),
	}
}

func (s *sentinelA2ATaskStore) put(rec *sentinelA2ATaskRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.tasks[rec.ID]; !exists {
		s.order = append(s.order, rec.ID)
		for len(s.order) > sentinelA2AMaxTasks {
			oldest := s.order[0]
			s.order = s.order[1:]
			delete(s.tasks, oldest)
		}
	}
	s.tasks[rec.ID] = rec
}

func (s *sentinelA2ATaskStore) get(id string) (*sentinelA2ATaskRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.tasks[id]
	if !ok {
		return nil, false
	}
	cp := *rec
	return &cp, true
}

func (s *sentinelA2ATaskStore) update(id string, fn func(*sentinelA2ATaskRecord)) (*sentinelA2ATaskRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.tasks[id]
	if !ok {
		return nil, false
	}
	fn(rec)
	rec.UpdatedAt = time.Now().UTC()
	cp := *rec
	return &cp, true
}

func (r *sentinelA2ATaskRecord) toJSON() map[string]any {
	status := map[string]any{
		"state":     r.State,
		"timestamp": r.UpdatedAt.Format(time.RFC3339Nano),
	}
	if r.Message != "" {
		status["message"] = map[string]any{
			"role":      "agent",
			"kind":      "message",
			"messageId": "msg-" + r.ID,
			"parts":     []sentinelA2AMessagePart{{Kind: "text", Text: r.Message}},
		}
	}
	out := map[string]any{
		"id":        r.ID,
		"contextId": r.ContextID,
		"kind":      "task",
		"status":    status,
		"metadata": map[string]any{
			"site_id":         r.SiteID,
			"case_id":         r.CaseID,
			"conversation_id": r.ConversationID,
		},
	}
	if len(r.Artifacts) > 0 {
		out["artifacts"] = r.Artifacts
	}
	if r.Proposal != nil {
		out["metadata"].(map[string]any)["proposal"] = r.Proposal
	}
	return out
}

func extractSentinelA2AText(msg sentinelA2AMessage) string {
	var parts []string
	for _, p := range msg.Parts {
		if (p.Kind == "" || p.Kind == "text") && strings.TrimSpace(p.Text) != "" {
			parts = append(parts, strings.TrimSpace(p.Text))
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func extractSentinelA2ABearer(r *http.Request) string {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	return ""
}

func verifySentinelA2AIdentity(identitiesPath, token string) (sentinelMCPIdentity, error) {
	if token == "" {
		return sentinelMCPIdentity{}, auth.ErrInvalidToken
	}
	return verifySentinelMCPIdentity(identitiesPath, token)
}

func sentinelA2ACardURL(r *http.Request) string {
	if explicit := strings.TrimRight(strings.TrimSpace(os.Getenv("SENTINEL_A2A_PUBLIC_URL")), "/"); explicit != "" {
		return explicit + "/api/sentinel/a2a"
	}
	scheme := "https"
	if proto := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])); proto == "https" || proto == "http" {
		scheme = proto
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = "localhost"
	}
	return fmt.Sprintf("%s://%s/api/sentinel/a2a", scheme, host)
}

// NewSentinelA2AAgentCardHandler serves the public A2A Agent Card at
// /.well-known/agent-card.json (and alias /.well-known/agent.json).
// It exposes only static capability metadata — never tenant, site, or device data.
func NewSentinelA2AAgentCardHandler(identitiesPath string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(identitiesPath) == "" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		card := map[string]any{
			"name":               "Sentinel AI",
			"description":        "Cautious OpenWrt / Nerve Center network operator agent. Performs read-only site diagnostics and creates approval-gated configuration drafts (never executes mutations directly).",
			"url":                sentinelA2ACardURL(r),
			"protocolVersion":    "0.3.0",
			"version":            "1.0.0",
			"preferredTransport": "JSONRPC",
			"capabilities": map[string]any{
				"streaming":              true,
				"pushNotifications":      false,
				"stateTransitionHistory": false,
			},
			"defaultInputModes":  []string{"text/plain"},
			"defaultOutputModes": []string{"text/plain", "application/json"},
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "opaque",
					"description":  "Per-client revocable token shared with SENTINEL_MCP_IDENTITIES_FILE (SHA-256 hashed, tenant/site scoped).",
				},
			},
			"security": []map[string][]string{
				{"bearerAuth": {}},
			},
			"skills": []map[string]any{
				{
					"id":          "network_diagnostics",
					"name":        "Network diagnostics & RCA",
					"description": "Investigate WAN/Starlink health, Wi-Fi RF/roaming, clients, DNS/AdGuardHome, firewall, flows, drift, and incidents for the caller's authorized site.",
					"tags":        []string{"openwrt", "network", "diagnostics", "read-only"},
					"examples": []string{
						"Revisa la salud de la WAN y las anomalías recientes.",
						"¿Qué clientes Wi-Fi tienen problemas de señal o desconexiones?",
					},
				},
				{
					"id":          "approval_gated_proposals",
					"name":        "Approval-gated change proposals",
					"description": "When requested, drafts a typed, safety-validated PENDING proposal in Nerve Center for human approval. Never applies changes directly.",
					"tags":        []string{"proposal", "approval-gated", "safety-kernel"},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(card)
	})
}

func writeSentinelA2ARPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}

func writeSentinelA2ARPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func sentinelA2ARunInvestigation(ctx context.Context, identity sentinelMCPIdentity, query, contextID string) (*sentinelA2ATaskRecord, error) {
	createdBy := "a2a:" + identity.Name
	conv, err := services.CreateSentinelConversation(identity.TenantSchema, "A2A "+identity.Name, createdBy)
	if err != nil {
		return nil, errors.New("could not create Sentinel conversation")
	}
	res, proposal, caseID, err := services.ProcessSentinelCaseMessageForSite(ctx, identity.TenantSchema, conv.ID, query, identity.SiteID, "", createdBy)
	slog.Info("Sentinel A2A investigation", "client", identity.Name, "site", identity.SiteID, "case", caseID, "ok", err == nil, "rounds", res.Rounds, "tool_calls", res.ToolCalls, "has_proposal", proposal != nil)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, context.Canceled
		}
		return nil, errors.New("Sentinel investigation failed")
	}
	artifacts := []map[string]any{
		{
			"artifactId": uuid.NewString(),
			"name":       "sentinel_answer",
			"parts":      []sentinelA2AMessagePart{{Kind: "text", Text: res.Answer}},
		},
	}
	var proposalRef *sentinelA2AProposalRef
	if proposal != nil {
		proposalRef = &sentinelA2AProposalRef{
			ID:            proposal.ID,
			Status:        proposal.Status,
			DeviceID:      proposal.DeviceID,
			Summary:       proposal.Summary,
			BlockedReason: proposal.BlockedReason,
			Note:          "Approval-gated draft stored as PENDING in Nerve Center; requires human approval and was NOT executed.",
		}
		if encoded, err := json.Marshal(proposalRef); err == nil {
			artifacts = append(artifacts, map[string]any{
				"artifactId": uuid.NewString(),
				"name":       "approval_gated_proposal",
				"parts":      []sentinelA2AMessagePart{{Kind: "text", Text: string(encoded)}},
			})
		}
	}
	return &sentinelA2ATaskRecord{
		ContextID:      contextID,
		TenantSchema:   identity.TenantSchema,
		SiteID:         identity.SiteID,
		ClientName:     identity.Name,
		ConversationID: conv.ID,
		CaseID:         caseID,
		State:          "completed",
		Message:        res.Answer,
		Artifacts:      artifacts,
		Proposal:       proposalRef,
	}, nil
}

// SentinelA2AInvestigateFunc allows unit tests to stub the Sentinel investigation call.
type SentinelA2AInvestigateFunc func(ctx context.Context, identity sentinelMCPIdentity, query, contextID string) (*sentinelA2ATaskRecord, error)

// NewSentinelA2AHandler exposes the A2A JSON-RPC 2.0 endpoint at POST /api/sentinel/a2a.
// It reuses SENTINEL_MCP_IDENTITIES_FILE (SHA-256 hashed Bearer tokens, TLS required,
// immediate revocation, tenant+site scoped).
func NewSentinelA2AHandler(identitiesPath string, investigate SentinelA2AInvestigateFunc) http.Handler {
	if strings.TrimSpace(identitiesPath) == "" {
		return http.NotFoundHandler()
	}
	if investigate == nil {
		investigate = sentinelA2ARunInvestigation
	}
	store := newSentinelA2ATaskStore()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !sentinelMCPRequestIsTLS(r) || r.Header.Get("Origin") != "" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		token := extractSentinelA2ABearer(r)
		identity, err := verifySentinelA2AIdentity(identitiesPath, token)
		if err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeSentinelA2ARPCError(w, http.StatusUnauthorized, nil, -32001, "authentication required")
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, sentinelA2AMaxBodyBytes+1))
		if err != nil || len(body) > sentinelA2AMaxBodyBytes {
			writeSentinelA2ARPCError(w, http.StatusRequestEntityTooLarge, nil, -32600, "request body too large")
			return
		}
		var rpc sentinelA2ARPCRequest
		if err := json.Unmarshal(body, &rpc); err != nil || rpc.JSONRPC != "2.0" || strings.TrimSpace(rpc.Method) == "" {
			writeSentinelA2ARPCError(w, http.StatusBadRequest, rpc.ID, -32600, "invalid JSON-RPC 2.0 request")
			return
		}

		switch rpc.Method {
		case "message/send":
			var params sentinelA2ASendParams
			if err := json.Unmarshal(rpc.Params, &params); err != nil {
				writeSentinelA2ARPCError(w, http.StatusBadRequest, rpc.ID, -32602, "invalid message/send params")
				return
			}
			query := extractSentinelA2AText(params.Message)
			if query == "" || len(query) > 4000 {
				writeSentinelA2ARPCError(w, http.StatusBadRequest, rpc.ID, -32602, "message text must contain between 1 and 4000 characters")
				return
			}
			taskID := uuid.NewString()
			contextID := strings.TrimSpace(params.Message.ContextID)
			if contextID == "" {
				contextID = uuid.NewString()
			}
			now := time.Now().UTC()
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
			rec := &sentinelA2ATaskRecord{
				ID:           taskID,
				ContextID:    contextID,
				TenantSchema: identity.TenantSchema,
				SiteID:       identity.SiteID,
				ClientName:   identity.Name,
				State:        "working",
				CreatedAt:    now,
				UpdatedAt:    now,
				cancel:       cancel,
			}
			store.put(rec)
			result, invErr := investigate(ctx, identity, query, contextID)
			cancel()
			if invErr != nil {
				state := "failed"
				msg := invErr.Error()
				if errors.Is(invErr, context.Canceled) {
					state = "canceled"
					msg = "task canceled"
				}
				updated, _ := store.update(taskID, func(tr *sentinelA2ATaskRecord) {
					tr.State = state
					tr.Message = msg
					tr.cancel = nil
				})
				writeSentinelA2ARPCResult(w, rpc.ID, updated.toJSON())
				return
			}
			updated, _ := store.update(taskID, func(tr *sentinelA2ATaskRecord) {
				tr.State = "completed"
				tr.Message = result.Message
				tr.Artifacts = result.Artifacts
				tr.CaseID = result.CaseID
				tr.ConversationID = result.ConversationID
				tr.Proposal = result.Proposal
				tr.cancel = nil
			})
			writeSentinelA2ARPCResult(w, rpc.ID, updated.toJSON())

		case "message/stream":
			var params sentinelA2ASendParams
			if err := json.Unmarshal(rpc.Params, &params); err != nil {
				writeSentinelA2ARPCError(w, http.StatusBadRequest, rpc.ID, -32602, "invalid message/stream params")
				return
			}
			query := extractSentinelA2AText(params.Message)
			if query == "" || len(query) > 4000 {
				writeSentinelA2ARPCError(w, http.StatusBadRequest, rpc.ID, -32602, "message text must contain between 1 and 4000 characters")
				return
			}
			flusher, ok := w.(http.Flusher)
			if !ok {
				writeSentinelA2ARPCError(w, http.StatusInternalServerError, rpc.ID, -32603, "streaming unsupported")
				return
			}
			taskID := uuid.NewString()
			contextID := strings.TrimSpace(params.Message.ContextID)
			if contextID == "" {
				contextID = uuid.NewString()
			}
			now := time.Now().UTC()
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
			defer cancel()
			rec := &sentinelA2ATaskRecord{
				ID:           taskID,
				ContextID:    contextID,
				TenantSchema: identity.TenantSchema,
				SiteID:       identity.SiteID,
				ClientName:   identity.Name,
				State:        "working",
				CreatedAt:    now,
				UpdatedAt:    now,
				cancel:       cancel,
			}
			store.put(rec)
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Connection", "keep-alive")
			writeEvent := func(payload map[string]any) {
				b, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc.ID,
					"result":  payload,
				})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
				flusher.Flush()
			}
			writeEvent(map[string]any{
				"kind":      "status-update",
				"taskId":    taskID,
				"contextId": contextID,
				"final":     false,
				"status": map[string]any{
					"state":     "working",
					"timestamp": now.Format(time.RFC3339Nano),
				},
			})
			result, invErr := investigate(ctx, identity, query, contextID)
			if invErr != nil {
				state := "failed"
				msg := invErr.Error()
				if errors.Is(invErr, context.Canceled) {
					state = "canceled"
					msg = "task canceled"
				}
				updated, _ := store.update(taskID, func(tr *sentinelA2ATaskRecord) {
					tr.State = state
					tr.Message = msg
					tr.cancel = nil
				})
				writeEvent(updated.toJSON())
				return
			}
			updated, _ := store.update(taskID, func(tr *sentinelA2ATaskRecord) {
				tr.State = "completed"
				tr.Message = result.Message
				tr.Artifacts = result.Artifacts
				tr.CaseID = result.CaseID
				tr.ConversationID = result.ConversationID
				tr.Proposal = result.Proposal
				tr.cancel = nil
			})
			for _, art := range updated.Artifacts {
				writeEvent(map[string]any{
					"kind":      "artifact-update",
					"taskId":    taskID,
					"contextId": contextID,
					"artifact":  art,
				})
			}
			writeEvent(map[string]any{
				"kind":      "status-update",
				"taskId":    taskID,
				"contextId": contextID,
				"final":     true,
				"status": map[string]any{
					"state":     "completed",
					"timestamp": updated.UpdatedAt.Format(time.RFC3339Nano),
				},
			})

		case "tasks/get":
			var params sentinelA2ATaskIDParams
			if err := json.Unmarshal(rpc.Params, &params); err != nil || strings.TrimSpace(params.ID) == "" {
				writeSentinelA2ARPCError(w, http.StatusBadRequest, rpc.ID, -32602, "invalid tasks/get params")
				return
			}
			rec, ok := store.get(strings.TrimSpace(params.ID))
			if !ok || !sameSentinelA2AOwner(rec, identity) {
				writeSentinelA2ARPCError(w, http.StatusNotFound, rpc.ID, -32001, "task not found")
				return
			}
			writeSentinelA2ARPCResult(w, rpc.ID, rec.toJSON())

		case "tasks/cancel":
			var params sentinelA2ATaskIDParams
			if err := json.Unmarshal(rpc.Params, &params); err != nil || strings.TrimSpace(params.ID) == "" {
				writeSentinelA2ARPCError(w, http.StatusBadRequest, rpc.ID, -32602, "invalid tasks/cancel params")
				return
			}
			rec, ok := store.get(strings.TrimSpace(params.ID))
			if !ok || !sameSentinelA2AOwner(rec, identity) {
				writeSentinelA2ARPCError(w, http.StatusNotFound, rpc.ID, -32001, "task not found")
				return
			}
			if rec.cancel != nil {
				rec.cancel()
			}
			updated, _ := store.update(rec.ID, func(tr *sentinelA2ATaskRecord) {
				if tr.State == "submitted" || tr.State == "working" {
					tr.State = "canceled"
					tr.Message = "task canceled"
				}
				tr.cancel = nil
			})
			writeSentinelA2ARPCResult(w, rpc.ID, updated.toJSON())

		default:
			writeSentinelA2ARPCError(w, http.StatusNotFound, rpc.ID, -32601, "method not found")
		}
	})
}

func sameSentinelA2AOwner(rec *sentinelA2ATaskRecord, id sentinelMCPIdentity) bool {
	if rec == nil {
		return false
	}
	return rec.TenantSchema == id.TenantSchema &&
		rec.SiteID == id.SiteID &&
		subtle.ConstantTimeCompare([]byte(hashToken(rec.ClientName)), []byte(hashToken(id.Name))) == 1
}

func hashToken(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}
