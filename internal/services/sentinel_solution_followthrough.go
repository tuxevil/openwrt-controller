package services

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"openwrt-controller/internal/database"
)

// Solution follow-through makes Sentinel proactive in the operator's
// sense: "come back with a solution, not with a problem". When a
// serious investigation ends without a concrete proposal, or a
// post-change verification detects a REGRESSION, Sentinel opens a
// bounded follow-up Case whose investigation must end with a typed,
// approval-gated correction/rollback proposal — or an explicit
// statement that no safe action exists yet, naming the missing
// evidence and the exact next diagnostic step.
//
// Bounds: follow-up Cases never spawn further follow-ups (their
// sources are excluded), opening is deduplicated by Case fingerprint
// while a follow-up is OPEN/INVESTIGATING, and queuing goes through
// the existing auto-investigation cooldown slots. Nothing executes
// without the usual proposal approval flow; the worst case is an
// extra investigation run. Disable with
// SENTINEL_SOLUTION_FOLLOWTHROUGH=false.
const (
	sentinelSolutionFollowThroughSource  = "solution_followthrough"
	sentinelVerificationFollowThroughSrc = "verification_regression"
	sentinelSolutionFollowThroughEnvKey  = "SENTINEL_SOLUTION_FOLLOWTHROUGH"
	sentinelSolutionFollowThroughMinRank = 3 // HIGH
)

// sentinelInvestigationTimeoutForSource gives background
// follow-through investigations a larger budget than interactive
// chat runs: they are not blocking an operator, and burning the
// interactive 300s cap mid-proposal (observed live: 3 rounds, ~49k
// tokens, deadline exceeded) would silently defeat the follow-up.
// Configurable via SENTINEL_FOLLOWTHROUGH_TIMEOUT_SECONDS
// (default 600, clamped to [base, 900s]).
func sentinelInvestigationTimeoutForSource(getenv func(string) string, source string) time.Duration {
	if getenv == nil {
		getenv = os.Getenv
	}
	base := sentinelInvestigationTimeout(getenv)
	if !sentinelIsFollowThroughSource(source) {
		return base
	}
	d := 600 * time.Second
	if raw := strings.TrimSpace(getenv("SENTINEL_FOLLOWTHROUGH_TIMEOUT_SECONDS")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			d = time.Duration(secs) * time.Second
		}
	}
	if d < base {
		return base
	}
	if d > sentinelMaxInvestigationTimeout {
		return sentinelMaxInvestigationTimeout
	}
	return d
}

// sentinelNativeRequestTimeout bounds a single native model request.
// Without it, one stalled generation burns the entire investigation
// budget (observed live: a request hung until the 300s/600s case
// deadline with almost no tokens accounted).
func sentinelNativeRequestTimeout(getenv func(string) string) time.Duration {
	if getenv == nil {
		getenv = os.Getenv
	}
	d := 180 * time.Second
	if raw := strings.TrimSpace(getenv("SENTINEL_NATIVE_REQUEST_TIMEOUT_SECONDS")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			d = time.Duration(secs) * time.Second
		}
	}
	if d < 30*time.Second {
		return 30 * time.Second
	}
	if d > 600*time.Second {
		return 600 * time.Second
	}
	return d
}

func sentinelFollowThroughContextBudget(getenv func(string) string) int {
	if getenv == nil {
		getenv = os.Getenv
	}
	budget := 24576
	if raw := strings.TrimSpace(getenv("SENTINEL_FOLLOWTHROUGH_CONTEXT_BUDGET")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			budget = parsed
		}
	}
	if budget < 4096 {
		return 4096
	}
	if budget > 65536 {
		return 65536
	}
	return budget
}

func sentinelFollowThroughMaxRounds(getenv func(string) string) int {
	if getenv == nil {
		getenv = os.Getenv
	}
	maxRounds := sentinelMaxRounds
	if raw := strings.TrimSpace(getenv("SENTINEL_FOLLOWTHROUGH_MAX_ROUNDS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			maxRounds = parsed
		}
	}
	if maxRounds < 2 {
		return 2
	}
	if maxRounds > sentinelMaxRounds {
		return sentinelMaxRounds
	}
	return maxRounds
}

func sentinelFollowThroughToolLimit(getenv func(string) string) int {
	if getenv == nil {
		getenv = os.Getenv
	}
	limit := 8
	if raw := strings.TrimSpace(getenv("SENTINEL_FOLLOWTHROUGH_TOOL_LIMIT")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit < 2 {
		return 2
	}
	if limit > sentinelMaxToolCalls {
		return sentinelMaxToolCalls
	}
	return limit
}

// sentinelFollowThroughLimits caps investigation bounds for
// follow-through cases so the second pass converges on a proposal
// instead of accumulating evidence until it dies by timeout. The
// follow-up job is narrow: evidence was already gathered by the
// originating investigation; this pass must choose an action.
func sentinelFollowThroughLimits(getenv func(string) string, source string, maxRounds, toolLimit, contextBudget int) (int, int, int) {
	if !sentinelIsFollowThroughSource(source) {
		return maxRounds, toolLimit, contextBudget
	}
	if capped := sentinelFollowThroughMaxRounds(getenv); maxRounds > capped {
		maxRounds = capped
	}
	if capped := sentinelFollowThroughToolLimit(getenv); toolLimit > capped {
		toolLimit = capped
	}
	if capped := sentinelFollowThroughContextBudget(getenv); contextBudget > capped {
		contextBudget = capped
	}
	return maxRounds, toolLimit, contextBudget
}

func sentinelIsProposalToolName(name string) bool {
	switch name {
	case sentinelProposeConfigChangeTool, sentinelProposeOperationalActionTool, sentinelProposeNetworkIntentTool:
		return true
	default:
		return false
	}
}

// sentinelNativeRemaining computes the tool budget handed to the
// native conversation for the next turn. Once read budgets are
// exhausted it still reserves exactly one call for a proposal when
// proposals are allowed and none exists yet — otherwise the
// proposal nudge can never be answered (tool_choice=none at
// remaining<=0) and investigations die with evidence but no draft.
func sentinelNativeRemaining(toolLimit, toolCalls int, allowProposal, hasProposal bool) int {
	remaining := toolLimit - toolCalls
	if remaining <= 0 && allowProposal && !hasProposal {
		return 1
	}
	return remaining
}

// sentinelProposalOnlyCatalog filters a native tool catalog down to
// the proposal tools, for the forced-convergence final turn of a
// follow-through investigation.
func sentinelProposalOnlyCatalog(catalog []map[string]any) []map[string]any {
	filtered := make([]map[string]any, 0, 3)
	for _, entry := range catalog {
		fn, _ := entry["function"].(map[string]any)
		name, _ := fn["name"].(string)
		if sentinelIsProposalToolName(name) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func sentinelSolutionFollowThroughEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	return sentinelBoolEnv(getenv, sentinelSolutionFollowThroughEnvKey, true)
}

func sentinelIsFollowThroughSource(source string) bool {
	switch strings.TrimSpace(source) {
	case sentinelSolutionFollowThroughSource, sentinelVerificationFollowThroughSrc:
		return true
	default:
		return false
	}
}

// sentinelSolutionFollowThroughEligible decides whether a completed
// investigation should spawn a solution follow-up. Only HIGH+
// severity, non-chat-origin Cases qualify: routine INFO chat stays a
// single run (the operator can ask for a proposal explicitly, which
// the existing proposal nudge already handles).
func sentinelSolutionFollowThroughEligible(getenv func(string) string, source, severity, answer string, hasProposal bool) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	if !sentinelSolutionFollowThroughEnabled(getenv) || hasProposal {
		return false
	}
	if sentinelIsFollowThroughSource(source) {
		return false
	}
	rank, ok := sentinelSeverityRank(severity)
	if !ok || rank < sentinelSolutionFollowThroughMinRank {
		return false
	}
	answer = strings.TrimSpace(answer)
	if answer == "" || sentinelAnswerLooksLikeRefusal(answer) {
		return false
	}
	return true
}

func sentinelCaseIsClosedStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "RESOLVED", "CLOSED":
		return true
	default:
		return false
	}
}

// sentinelAnswerLooksLikeRefusal limits refusal detection to short
// answers that are essentially a refusal. Long diagnostic answers
// routinely contain phrases like "no puedo confirmar X" — those are
// problem-only conclusions that SHOULD trigger follow-through, not
// refusals (observed live: a HIGH case answer was suppressed by the
// substring "no puedo" inside "no puedo confirmar").
func sentinelAnswerLooksLikeRefusal(answer string) bool {
	trimmed := strings.TrimSpace(answer)
	if len([]rune(trimmed)) > 280 {
		return false
	}
	return sentinelLooksLikeRefusal(trimmed)
}

func sentinelVerificationFollowThroughEligible(getenv func(string) string, outcome string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	return sentinelSolutionFollowThroughEnabled(getenv) && strings.EqualFold(strings.TrimSpace(outcome), "REGRESSION")
}

func sentinelTruncateForFollowThrough(text string, maxRunes int) string {
	text = redactSentinelSecrets(strings.TrimSpace(text))
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func sentinelSolutionFollowThroughQuery(originTitle, previousAnswer string) string {
	return fmt.Sprintf(
		"SOLUTION FOLLOW-THROUGH: the previous investigation of this case ended with a diagnosis but NO concrete proposal. "+
			"Come back with a solution, not just a problem statement. Re-read the current evidence with read-only tools, "+
			"identify the safest corrective action, and propose a typed, approval-gated draft by calling the appropriate native proposal tool from your catalog right now. "+
			"Be concise and decisive: gather only the evidence needed to choose the safest action, then emit the proposal tool call; do not write a long report. "+
			"If no safe action exists yet, state that explicitly, name the missing evidence, and give the exact next diagnostic step. "+
			"Do NOT claim a draft was recorded unless you invoked a proposal tool. "+
			"Case title: %s. Previous conclusion: %s",
		sentinelTruncateForFollowThrough(originTitle, 160),
		sentinelTruncateForFollowThrough(previousAnswer, 600),
	)
}

func sentinelVerificationFollowThroughQuery(deviceID, proposalID, checks string) string {
	return fmt.Sprintf(
		"REGRESSION FOLLOW-THROUGH: after an approved change (proposal %s) on device %s, the post-change verification concluded REGRESSION. "+
			"Verification checks: %s. Compare the current device state against the Case evidence and the verification baseline, "+
			"then come back with a solution: propose a typed, approval-gated draft right now by calling the appropriate native proposal tool from your catalog, one that either "+
			"corrects the regression or safely rolls the change back. Be concise and decisive: gather only the evidence needed to choose between correcting and rolling back, then emit the proposal tool call; do not write a long report. If no safe correction or rollback exists yet, state that explicitly, "+
			"name the missing evidence, and give the exact next diagnostic step. Do NOT claim a draft was recorded unless you invoked a proposal tool.",
		proposalID, deviceID, sentinelTruncateForFollowThrough(checks, 600),
	)
}

// maybeQueueSentinelSolutionFollowThrough opens (or reuses) the
// follow-up Case for a serious investigation that ended without a
// proposal and queues its solution-oriented investigation. Returns
// true only when an investigation was actually queued.
func maybeQueueSentinelSolutionFollowThrough(schema string, origin SentinelCase, result SentinelInvestigationResult, hasProposal bool, originRunID string) bool {
	if database.DB == nil {
		return false
	}
	if sentinelCaseIsClosedStatus(origin.Status) {
		return false
	}
	if !sentinelSolutionFollowThroughEligible(os.Getenv, origin.Source, origin.Severity, result.Answer, hasProposal) {
		return false
	}
	if current, err := GetSentinelCase(schema, origin.ID); err == nil && sentinelCaseIsClosedStatus(current.Status) {
		log.Printf("[SENTINEL_FOLLOWTHROUGH] skipping origin_case=%s because status=%s", origin.ID, current.Status)
		return false
	}
	title := fmt.Sprintf("Solución pendiente para el caso %s: %s", origin.ID, sentinelTruncateForFollowThrough(origin.Title, 90))
	summary := sentinelTruncateForFollowThrough(result.Answer, 600)
	caseID, err := OpenSentinelCasePreservingEvidence(schema, sentinelSolutionFollowThroughSource, origin.SiteID, origin.DeviceID, origin.Severity,
		title,
		"Seguimiento orientado a solución del caso "+origin.ID+": "+summary,
		map[string]interface{}{
			"origin_case_id":   origin.ID,
			"origin_run_id":    originRunID,
			"origin_title":     origin.Title,
			"origin_severity":  origin.Severity,
			"origin_source":    origin.Source,
			"previous_summary": summary,
		})
	if err != nil {
		log.Printf("[SENTINEL_FOLLOWTHROUGH] open follow-up for case %s failed: %v", origin.ID, err)
		return false
	}
	queued := QueueAutoSentinelCaseInvestigationWithQuery(schema, caseID, origin.Severity,
		"solution_followthrough:"+origin.ID,
		sentinelSolutionFollowThroughQuery(origin.Title, result.Answer))
	log.Printf("[SENTINEL_FOLLOWTHROUGH] origin_case=%s follow_case=%s queued=%v", origin.ID, caseID, queued)
	return queued
}

// queueSentinelVerificationFollowThrough opens (or reuses) the
// follow-up Case for a post-change REGRESSION and queues an
// investigation that must return with a correction/rollback draft.
func queueSentinelVerificationFollowThrough(schema string, v SentinelVerification, checks string) bool {
	if database.DB == nil {
		return false
	}
	if !sentinelVerificationFollowThroughEligible(os.Getenv, v.Outcome) {
		return false
	}
	deviceLabel := strings.TrimSpace(v.DeviceID)
	if deviceLabel == "" {
		deviceLabel = v.ProposalID
	}
	title := fmt.Sprintf("Regresión post-cambio en %s: corrección o rollback", deviceLabel)
	summary := fmt.Sprintf("La verificación del proposal %s concluyó REGRESSION. Checks: %s", v.ProposalID, sentinelTruncateForFollowThrough(checks, 400))
	caseID, err := OpenSentinelCasePreservingEvidence(schema, sentinelVerificationFollowThroughSrc, v.SiteID, v.DeviceID, "HIGH",
		title, summary,
		map[string]interface{}{
			"verification_id":     v.ID,
			"proposal_id":         v.ProposalID,
			"origin_case_id":      v.CaseID,
			"device_id":           v.DeviceID,
			"target_generation":   v.TargetGen,
			"verification_checks": checks,
		})
	if err != nil {
		log.Printf("[SENTINEL_FOLLOWTHROUGH] open verification follow-up for proposal %s failed: %v", v.ProposalID, err)
		return false
	}
	queued := QueueAutoSentinelCaseInvestigationWithQuery(schema, caseID, "HIGH",
		"verification_regression:"+v.ProposalID,
		sentinelVerificationFollowThroughQuery(v.DeviceID, v.ProposalID, checks))
	log.Printf("[SENTINEL_FOLLOWTHROUGH] verification proposal=%s follow_case=%s queued=%v", v.ProposalID, caseID, queued)
	return queued
}
