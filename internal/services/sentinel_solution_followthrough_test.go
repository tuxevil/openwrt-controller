package services

import (
	"strings"
	"testing"
	"time"
)

func envFromMap(m map[string]string) func(string) string {
	return func(key string) string { return m[key] }
}

func TestSentinelSolutionFollowThroughEligible(t *testing.T) {
	on := envFromMap(map[string]string{})
	off := envFromMap(map[string]string{"SENTINEL_SOLUTION_FOLLOWTHROUGH": "false"})
	answer := "El nodo mr8300 perdió conectividad con el cliente; se recomienda revisar el enlace."

	cases := []struct {
		name        string
		getenv      func(string) string
		source      string
		severity    string
		answer      string
		hasProposal bool
		want        bool
	}{
		{name: "HIGH without proposal queues", getenv: on, source: "incident", severity: "HIGH", answer: answer, want: true},
		{name: "CRITICAL without proposal queues", getenv: on, source: "log_anomaly", severity: "CRITICAL", answer: answer, want: true},
		{name: "MEDIUM stays single-run", getenv: on, source: "incident", severity: "MEDIUM", answer: answer, want: false},
		{name: "INFO operator chat stays single-run", getenv: on, source: "operator_chat", severity: "INFO", answer: answer, want: false},
		{name: "with proposal no follow-up", getenv: on, source: "incident", severity: "HIGH", answer: answer, hasProposal: true, want: false},
		{name: "follow-up source never chains", getenv: on, source: sentinelSolutionFollowThroughSource, severity: "HIGH", answer: answer, want: false},
		{name: "verification source never chains", getenv: on, source: sentinelVerificationFollowThroughSrc, severity: "HIGH", answer: answer, want: false},
		{name: "refusal answer no follow-up", getenv: on, source: "incident", severity: "HIGH", answer: "No puedo ejecutar esa acción.", want: false},
		{name: "long answer mentioning no puedo confirmar still queues", getenv: on, source: "incident", severity: "HIGH", answer: strings.Repeat("El estado del enlace es degradado y no puedo confirmar la causa raiz sin mas mediciones. ", 6), want: true},
		{name: "empty answer no follow-up", getenv: on, source: "incident", severity: "HIGH", answer: "  ", want: false},
		{name: "unknown severity no follow-up", getenv: on, source: "incident", severity: "SEVERE-ish", answer: answer, want: false},
		{name: "kill switch off", getenv: off, source: "incident", severity: "HIGH", answer: answer, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sentinelSolutionFollowThroughEligible(tc.getenv, tc.source, tc.severity, tc.answer, tc.hasProposal); got != tc.want {
				t.Fatalf("eligible = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSentinelVerificationFollowThroughEligible(t *testing.T) {
	on := envFromMap(map[string]string{})
	off := envFromMap(map[string]string{"SENTINEL_SOLUTION_FOLLOWTHROUGH": "false"})
	if !sentinelVerificationFollowThroughEligible(on, "REGRESSION") {
		t.Fatal("REGRESSION should queue follow-through by default")
	}
	if sentinelVerificationFollowThroughEligible(on, "SUCCESS") {
		t.Fatal("SUCCESS must not queue follow-through")
	}
	if sentinelVerificationFollowThroughEligible(on, "NEUTRAL") {
		t.Fatal("NEUTRAL must not queue follow-through")
	}
	if sentinelVerificationFollowThroughEligible(off, "REGRESSION") {
		t.Fatal("kill switch must disable verification follow-through")
	}
}

func TestSentinelFollowThroughQueriesDemandProposals(t *testing.T) {
	q := sentinelSolutionFollowThroughQuery("mr8300 sin clientes", "El enlace está caído desde las 10:00.")
	for _, want := range []string{"proposal tool", "Come back with a solution"} {
		if !strings.Contains(q, want) {
			t.Fatalf("solution query missing %q: %s", want, q)
		}
	}
	// The query wording must flip both proposal gates: the proposal
	// tool allowlist and the explicit-proposal nudge.
	if !sentinelQueryAllowsProposalTool(SentinelReasoningRoutine, q) {
		t.Fatal("solution query should allow proposal tools even for routine class")
	}
	if !isSentinelExplicitProposalQuery(normalizeSentinelQuery(q)) {
		t.Fatal("solution query should trigger the proposal nudge")
	}

	vq := sentinelVerificationFollowThroughQuery("mr8300", "proposal-123", `{"device_status":"Offline"}`)
	for _, want := range []string{"REGRESSION", "proposal-123", "mr8300", "rolls the change back", "proposal tool"} {
		if !strings.Contains(vq, want) {
			t.Fatalf("verification query missing %q: %s", want, vq)
		}
	}
	for _, toolName := range []string{"propose_config_change", "propose_operational_action", "propose_network_intent"} {
		if strings.Contains(q, toolName) || strings.Contains(vq, toolName) {
			t.Fatalf("follow-through queries must not enumerate tool identifiers in prose (priming risk): %s", toolName)
		}
	}
	if !isSentinelExplicitProposalQuery(normalizeSentinelQuery(vq)) {
		t.Fatal("verification query should trigger the proposal nudge")
	}
}

func TestSentinelInvestigationTimeoutForSource(t *testing.T) {
	base := envFromMap(map[string]string{"SENTINEL_INVESTIGATION_TIMEOUT_SECONDS": "300"})
	if got := sentinelInvestigationTimeoutForSource(base, "incident"); got != 300*time.Second {
		t.Fatalf("regular source = %v, want 300s", got)
	}
	if got := sentinelInvestigationTimeoutForSource(base, sentinelSolutionFollowThroughSource); got != 600*time.Second {
		t.Fatalf("follow-through source = %v, want 600s default", got)
	}
	custom := envFromMap(map[string]string{"SENTINEL_INVESTIGATION_TIMEOUT_SECONDS": "300", "SENTINEL_FOLLOWTHROUGH_TIMEOUT_SECONDS": "120"})
	if got := sentinelInvestigationTimeoutForSource(custom, sentinelVerificationFollowThroughSrc); got != 300*time.Second {
		t.Fatalf("follow-through below base must clamp to base 300s, got %v", got)
	}
	huge := envFromMap(map[string]string{"SENTINEL_FOLLOWTHROUGH_TIMEOUT_SECONDS": "99999"})
	if got := sentinelInvestigationTimeoutForSource(huge, sentinelSolutionFollowThroughSource); got != 900*time.Second {
		t.Fatalf("follow-through must clamp to 900s max, got %v", got)
	}
}

func TestSentinelNativeRequestTimeout(t *testing.T) {
	if got := sentinelNativeRequestTimeout(envFromMap(map[string]string{})); got != 180*time.Second {
		t.Fatalf("default = %v, want 180s", got)
	}
	if got := sentinelNativeRequestTimeout(envFromMap(map[string]string{"SENTINEL_NATIVE_REQUEST_TIMEOUT_SECONDS": "45"})); got != 45*time.Second {
		t.Fatalf("custom = %v, want 45s", got)
	}
	if got := sentinelNativeRequestTimeout(envFromMap(map[string]string{"SENTINEL_NATIVE_REQUEST_TIMEOUT_SECONDS": "1"})); got != 30*time.Second {
		t.Fatalf("below floor must clamp to 30s, got %v", got)
	}
	if got := sentinelNativeRequestTimeout(envFromMap(map[string]string{"SENTINEL_NATIVE_REQUEST_TIMEOUT_SECONDS": "99999"})); got != 600*time.Second {
		t.Fatalf("above ceiling must clamp to 600s, got %v", got)
	}
	if got := sentinelNativeRequestTimeout(envFromMap(map[string]string{"SENTINEL_NATIVE_REQUEST_TIMEOUT_SECONDS": "junk"})); got != 180*time.Second {
		t.Fatalf("invalid = %v, want default 180s", got)
	}
}

func TestSentinelFollowThroughLimits(t *testing.T) {
	getenv := envFromMap(map[string]string{})
	rounds, tools, budget := sentinelFollowThroughLimits(getenv, sentinelSolutionFollowThroughSource, sentinelMaxRounds, sentinelMaxToolCalls, 65536)
	if rounds != sentinelMaxRounds || tools != 8 || budget != 24576 {
		t.Fatalf("follow-through limits = rounds=%d tools=%d budget=%d, want sentinelMaxRounds/8/24576", rounds, tools, budget)
	}
	// Non-follow-through sources keep global bounds untouched.
	rounds, tools, budget = sentinelFollowThroughLimits(getenv, "incident", sentinelMaxRounds, sentinelMaxToolCalls, 65536)
	if rounds != sentinelMaxRounds || tools != sentinelMaxToolCalls || budget != 65536 {
		t.Fatalf("incident limits changed: %d/%d/%d", rounds, tools, budget)
	}
	// Smaller caller bounds are never raised.
	rounds, tools, budget = sentinelFollowThroughLimits(getenv, sentinelVerificationFollowThroughSrc, 2, 3, 8192)
	if rounds != 2 || tools != 3 || budget != 8192 {
		t.Fatalf("limits must only cap, never raise: %d/%d/%d", rounds, tools, budget)
	}
	// Env overrides clamp into sane ranges.
	crazy := envFromMap(map[string]string{
		"SENTINEL_FOLLOWTHROUGH_MAX_ROUNDS":     "999",
		"SENTINEL_FOLLOWTHROUGH_TOOL_LIMIT":     "999",
		"SENTINEL_FOLLOWTHROUGH_CONTEXT_BUDGET": "10",
	})
	rounds, tools, budget = sentinelFollowThroughLimits(crazy, sentinelSolutionFollowThroughSource, sentinelMaxRounds, sentinelMaxToolCalls, 65536)
	if rounds != sentinelMaxRounds || tools != sentinelMaxToolCalls || budget != 4096 {
		t.Fatalf("clamped limits = %d/%d/%d", rounds, tools, budget)
	}
}

func TestSentinelNativeRemainingReservesProposalCall(t *testing.T) {
	if got := sentinelNativeRemaining(6, 2, true, false); got != 4 {
		t.Fatalf("remaining with budget left = %d, want 4", got)
	}
	if got := sentinelNativeRemaining(6, 6, true, false); got != 1 {
		t.Fatalf("exhausted with proposal allowed = %d, want reserved 1", got)
	}
	if got := sentinelNativeRemaining(6, 9, true, false); got != 1 {
		t.Fatalf("overdrawn with proposal allowed = %d, want reserved 1", got)
	}
	if got := sentinelNativeRemaining(6, 6, true, true); got != 0 {
		t.Fatalf("proposal already exists = %d, want 0", got)
	}
	if got := sentinelNativeRemaining(6, 6, false, false); got != 0 {
		t.Fatalf("proposals disabled = %d, want 0", got)
	}
	for _, name := range []string{sentinelProposeConfigChangeTool, sentinelProposeOperationalActionTool, sentinelProposeNetworkIntentTool} {
		if !sentinelIsProposalToolName(name) {
			t.Fatalf("%s must be a proposal tool", name)
		}
	}
	if sentinelIsProposalToolName("get_device_status") {
		t.Fatal("read tools must not be treated as proposals")
	}
}

func TestSentinelProposalOnlyCatalog(t *testing.T) {
	full := sentinelNativeCatalogForNames(nil, true)
	only := sentinelProposalOnlyCatalog(full)
	if len(only) != 3 {
		t.Fatalf("proposal-only catalog = %d entries, want 3", len(only))
	}
	for _, entry := range only {
		fn, _ := entry["function"].(map[string]any)
		name, _ := fn["name"].(string)
		if !sentinelIsProposalToolName(name) {
			t.Fatalf("non-proposal tool %q leaked into proposal-only catalog", name)
		}
	}
	if got := sentinelProposalOnlyCatalog(sentinelNativeCatalogForNames(nil, false)); len(got) != 0 {
		t.Fatalf("catalog without proposals must filter to empty, got %d", len(got))
	}
}

func TestSentinelFollowThroughSourcesNeverChain(t *testing.T) {
	if !sentinelIsFollowThroughSource(sentinelSolutionFollowThroughSource) {
		t.Fatal("solution source must be recognized")
	}
	if !sentinelIsFollowThroughSource(sentinelVerificationFollowThroughSrc) {
		t.Fatal("verification source must be recognized")
	}
	if sentinelIsFollowThroughSource("incident") {
		t.Fatal("regular sources must not be treated as follow-through")
	}
}

func TestSentinelCaseIsClosedStatus(t *testing.T) {
	if !sentinelCaseIsClosedStatus("RESOLVED") || !sentinelCaseIsClosedStatus("resolved") || !sentinelCaseIsClosedStatus("CLOSED") {
		t.Fatal("expected RESOLVED and CLOSED to be treated as closed")
	}
	if sentinelCaseIsClosedStatus("OPEN") || sentinelCaseIsClosedStatus("INVESTIGATING") || sentinelCaseIsClosedStatus("") {
		t.Fatal("expected OPEN/INVESTIGATING/empty not to be treated as closed")
	}
}
