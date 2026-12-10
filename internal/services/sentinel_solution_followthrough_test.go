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
