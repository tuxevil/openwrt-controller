package services

import (
	"strings"
	"testing"
)

// Golden regression suite for Sentinel Harness v4 behaviors that must not
// regress when the model, prompt, or tool catalog changes.

func TestSentinelRegressionSuite(t *testing.T) {
	t.Run("router keeps speed probes lean", func(t *testing.T) {
		tools := selectSentinelNativeTools("mide la velocidad al nodo uapmesh", SentinelCase{Source: "operator_chat"}, nil)
		found := false
		for _, tool := range tools {
			if tool == "run_iperf3_test" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected run_iperf3_test in routed tools %v", tools)
		}
	})

	t.Run("intent compiler rejects network intent", func(t *testing.T) {
		if _, _, err := compileSentinelNetworkIntent("ap-lab", "x", "network.ip.set", map[string]string{"value": "192.168.99.1"}); err == nil {
			t.Fatal("network intents must remain unsupported")
		}
	})

	t.Run("notification policy: critical yes, warning no", func(t *testing.T) {
		if !sentinelNotificationShouldNotify("CRITICAL", "incident_created") {
			t.Fatal("CRITICAL should notify")
		}
		if sentinelNotificationShouldNotify("WARNING", "incident_created") {
			t.Fatal("WARNING should not immediately notify")
		}
	})

	t.Run("guarded autonomy only auto-approves vault backup", func(t *testing.T) {
		p := SentinelProposal{Status: "PENDING", Plan: []byte(`{"kind":"operational_action","operational_action":"vault_backup","config":"system","commands":[]}`)}
		if !sentinelGuardedAutoApproveEligible("guarded", p) {
			t.Fatal("vault_backup should be guarded-eligible")
		}
		if sentinelGuardedAutoApproveEligible("assist", p) {
			t.Fatal("vault_backup must not auto-approve in assist mode")
		}
	})

	t.Run("packet summary counts dns and resets", func(t *testing.T) {
		out := parsePacketSummaryOutput("10:00:00.000000 IP 10.0.0.2.1234 > 1.1.1.1.53: Flags [R.], length 0")
		if out["dns_packets"] != 1 || out["tcp_resets"] != 1 {
			t.Fatalf("unexpected summary: %#v", out)
		}
	})

	t.Run("curation shadow gate is severity-scoped", func(t *testing.T) {
		if !sentinelShouldQueueCuration(SentinelCase{Severity: "HIGH", Source: "incident"}, true) {
			t.Fatal("HIGH incident should queue shadow curation")
		}
		if sentinelShouldQueueCuration(SentinelCase{Severity: "INFO", Source: "operator_chat"}, true) {
			t.Fatal("INFO operator chat should not queue curation")
		}
		if sentinelShouldQueueCuration(SentinelCase{Severity: "CRITICAL", Source: "incident"}, false) {
			t.Fatal("disabled curation must never queue")
		}
	})

	t.Run("system prompt contains evidence guidance", func(t *testing.T) {
		prompt := sentinelNativeSystemPrompt(false)
		for _, needle := range []string{"get_rf_spectrum", "get_adguard_stats", "Markdown"} {
			if !strings.Contains(prompt, needle) {
				t.Fatalf("system prompt missing %q", needle)
			}
		}
	})
}
