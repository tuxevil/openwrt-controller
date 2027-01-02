package services

import (
	"testing"
	"time"
)

func TestMatchesSentinelIgnoreRule(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	future := now.Add(24 * time.Hour)
	past := now.Add(-1 * time.Hour)

	p2pRule := SentinelIgnoreRule{
		Source:    "flow_sense",
		MatchType: "SUSPECTED_P2P",
		SrcIP:     "192.0.2.22",
		Enabled:   true,
	}

	if !MatchesSentinelIgnoreRule(p2pRule, SentinelIgnoreMatch{
		Source:    "flow_sense",
		DeviceID:  "e8:9f:80:14:69:c5",
		MatchType: "SUSPECTED_P2P",
		SrcIP:     "192.0.2.22",
		DstIP:     "198.199.68.149",
		DstPort:   6881,
	}, now) {
		t.Fatal("expected P2P rule for 192.0.2.22 to match")
	}

	if MatchesSentinelIgnoreRule(p2pRule, SentinelIgnoreMatch{
		Source:    "flow_sense",
		MatchType: "SUSPECTED_P2P",
		SrcIP:     "192.0.2.99",
		DstPort:   6881,
	}, now) {
		t.Fatal("expected rule not to match a different source IP")
	}

	if MatchesSentinelIgnoreRule(p2pRule, SentinelIgnoreMatch{
		Source:    "flow_sense",
		MatchType: "SUSPECTED_TUNNEL_C2",
		SrcIP:     "192.0.2.22",
		DstPort:   4444,
	}, now) {
		t.Fatal("expected P2P rule not to suppress C2 detections")
	}

	expiredRule := p2pRule
	expiredRule.ExpiresAt = &past
	if MatchesSentinelIgnoreRule(expiredRule, SentinelIgnoreMatch{
		Source:    "flow_sense",
		MatchType: "SUSPECTED_P2P",
		SrcIP:     "192.0.2.22",
	}, now) {
		t.Fatal("expected expired rule not to match")
	}

	activeExpRule := p2pRule
	activeExpRule.ExpiresAt = &future
	if !MatchesSentinelIgnoreRule(activeExpRule, SentinelIgnoreMatch{
		Source:    "flow_sense",
		MatchType: "SUSPECTED_P2P",
		SrcIP:     "192.0.2.22",
	}, now) {
		t.Fatal("expected non-expired rule to match")
	}

	disabledRule := p2pRule
	disabledRule.Enabled = false
	if MatchesSentinelIgnoreRule(disabledRule, SentinelIgnoreMatch{
		Source:    "flow_sense",
		MatchType: "SUSPECTED_P2P",
		SrcIP:     "192.0.2.22",
	}, now) {
		t.Fatal("expected disabled rule not to match")
	}
}

func TestValidateSentinelIgnoreRuleInput(t *testing.T) {
	if _, err := validateSentinelIgnoreRuleInput(SentinelIgnoreRuleInput{Source: "*"}); err == nil {
		t.Fatal("expected empty wildcard rule to be rejected")
	}
	if _, err := validateSentinelIgnoreRuleInput(SentinelIgnoreRuleInput{Source: "bad_source", SrcIP: "10.0.0.1"}); err == nil {
		t.Fatal("expected invalid source to be rejected")
	}
	if _, err := validateSentinelIgnoreRuleInput(SentinelIgnoreRuleInput{Source: "flow_sense", DstPort: 70000}); err == nil {
		t.Fatal("expected out-of-range port to be rejected")
	}
	got, err := validateSentinelIgnoreRuleInput(SentinelIgnoreRuleInput{
		Source:    "FLOW_SENSE",
		MatchType: "SUSPECTED_P2P",
		SrcIP:     "192.0.2.22",
		Reason:    "descargas propias",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Source != "flow_sense" {
		t.Fatalf("expected normalized source flow_sense, got %q", got.Source)
	}
}

func TestFlowReasonType(t *testing.T) {
	if got := FlowReasonType("SUSPECTED_P2P port 6881"); got != "SUSPECTED_P2P" {
		t.Fatalf("expected SUSPECTED_P2P, got %q", got)
	}
	if got := FlowReasonType("HIGH_CONN_COUNT (99 connections) to non-standard port 5555"); got != "HIGH_CONN_COUNT" {
		t.Fatalf("expected HIGH_CONN_COUNT, got %q", got)
	}
}
