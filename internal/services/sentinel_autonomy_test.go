package services

import "testing"

func TestSentinelAutonomyModeParsing(t *testing.T) {
	cases := map[string]string{
		"":         "assist",
		"observe":  "observe",
		"GUARDED":  "guarded",
		"assist":   "assist",
		"autonomous": "assist",
	}
	for in, want := range cases {
		got := sentinelAutonomyMode(func(string) string { return in })
		if got != want {
			t.Fatalf("mode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSentinelGuardedAutoApproveEligible(t *testing.T) {
	plan := []byte(`{"kind":"operational_action","operational_action":"vault_backup","config":"system","commands":[{"action":"set","config":"system","section":"@system[0]","option":"notes","value":"op:vault_backup"}]}`)
	p := SentinelProposal{ID: "p1", Status: "PENDING", Plan: plan}
	if !sentinelGuardedAutoApproveEligible("guarded", p) {
		t.Fatal("vault_backup should be eligible in guarded mode")
	}
	if sentinelGuardedAutoApproveEligible("assist", p) {
		t.Fatal("vault_backup must not auto-approve in assist mode")
	}
	restartPlan := []byte(`{"kind":"operational_action","operational_action":"restart_service","service":"sqm","config":"system","commands":[]}`)
	p.Plan = restartPlan
	if sentinelGuardedAutoApproveEligible("guarded", p) {
		t.Fatal("restart sqm must not auto-approve (only usteer is guarded-eligible)")
	}
}
