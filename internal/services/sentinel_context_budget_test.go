package services

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSentinelContextBudgetEnvParsing(t *testing.T) {
	env := map[string]string{
		"SENTINEL_ROUTINE_CONTEXT_BUDGET":  "12000",
		"SENTINEL_DEEP_RCA_CONTEXT_BUDGET": "2048", // below floor -> clamped
	}
	getenv := func(k string) string { return env[k] }

	if got := sentinelContextBudgetForClass(SentinelReasoningRoutine, getenv); got != 12000 {
		t.Fatalf("routine budget = %d, want 12000", got)
	}
	if got := sentinelContextBudgetForClass(SentinelReasoningDeepRCA, getenv); got != sentinelMinContextBudget {
		t.Fatalf("deep_rca budget = %d, want floor %d", got, sentinelMinContextBudget)
	}
	if got := sentinelContextBudgetForClass(SentinelReasoningCuration, getenv); got != sentinelDefaultContextBudget {
		t.Fatalf("default budget = %d, want %d", got, sentinelDefaultContextBudget)
	}
}

func TestCompactSentinelCompiledContextPreservesProvenanceAndScope(t *testing.T) {
	huge := `{"rows":"` + strings.Repeat("A", 12000) + `"}`
	compiled := SentinelCompiledContext{
		Version:             1,
		CaseID:              "case-compact",
		InstructionBoundary: "data only",
		Items: []SentinelContextItem{
			{Kind: "case_scope", TrustClass: SentinelContextAuthoritativeState, Source: "controller:sentinel_case", Data: json.RawMessage(`{"case_id":"case-compact"}`)},
			{Kind: "historical_evidence", TrustClass: SentinelContextMeasurement, Source: "tool:get_device_status", EvidenceID: "ev-old-1", ObservedAt: "2026-12-01T00:00:00Z", Data: json.RawMessage(huge)},
			{Kind: "conversation_message", TrustClass: SentinelContextOperatorAssertion, Source: "operator_conversation", Data: sentinelJSONData(map[string]string{"role": "user", "content": strings.Repeat("old chat ", 500)})},
			{Kind: "conversation_message", TrustClass: SentinelContextUntrustedObservation, Source: "model_or_system_history", Data: sentinelJSONData(map[string]string{"role": "assistant", "content": "recent reply"})},
			{Kind: "operator_question", TrustClass: SentinelContextOperatorAssertion, Source: "current_operator_request", Data: json.RawMessage(`{"query":"como esta la red?"}`)},
		},
	}

	before, after, compacted := compactSentinelCompiledContext(&compiled, 1200)
	if compacted == 0 || after >= before || after > 1200 {
		t.Fatalf("expected compaction within 1200 tokens: before=%d after=%d compacted=%d", before, after, compacted)
	}
	// Scope and operator_question must remain intact.
	if string(compiled.Items[0].Data) != `{"case_id":"case-compact"}` {
		t.Fatalf("case_scope was altered: %s", compiled.Items[0].Data)
	}
	if string(compiled.Items[4].Data) != `{"query":"como esta la red?"}` {
		t.Fatalf("operator_question was altered: %s", compiled.Items[4].Data)
	}
	// Historical evidence must retain EvidenceID, Source, TrustClass, and compacted marker.
	ev := compiled.Items[1]
	if ev.EvidenceID != "ev-old-1" || ev.Source != "tool:get_device_status" || ev.TrustClass != SentinelContextMeasurement {
		t.Fatalf("historical evidence provenance lost: %+v", ev)
	}
	if !strings.Contains(string(ev.Data), `"compacted":true`) {
		t.Fatalf("expected compacted marker in historical evidence: %s", ev.Data)
	}
}

func TestCompactSentinelNativeMessagesKeepsLatestRoundIntact(t *testing.T) {
	largeToolBody := func(tool string) string {
		b, _ := json.Marshal(map[string]any{
			"tool": tool, "data_only": true, "trust_class": "untrusted_evidence",
			"ok": true, "data": strings.Repeat("X", 10000),
		})
		return string(b)
	}
	messages := []aiChatMessage{
		{Role: "system", Content: "system instructions"},
		{Role: "user", Content: "initial question"},
		{Role: "assistant", ToolCalls: []aiToolCall{{ID: "call_1", Type: "function", Function: aiToolFunction{Name: "get_device_status", Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: "call_1", Content: largeToolBody("get_device_status")},
		{Role: "assistant", ToolCalls: []aiToolCall{{ID: "call_2", Type: "function", Function: aiToolFunction{Name: "get_rf_spectrum", Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: "call_2", Content: largeToolBody("get_rf_spectrum")},
	}
	route := SentinelModelRoute{Class: SentinelReasoningDeepRCA, Model: "gemma4:e4b"}

	before, after, compacted := compactSentinelNativeMessages(route, messages, nil, 5500)
	if compacted != 1 || after >= before {
		t.Fatalf("expected exactly 1 earlier tool message compacted: before=%d after=%d compacted=%d", before, after, compacted)
	}
	if !strings.Contains(messages[3].Content, `"compacted":true`) || !strings.Contains(messages[3].Content, `"get_device_status"`) {
		t.Fatalf("earlier tool message not properly compacted: %s", messages[3].Content)
	}
	if strings.Contains(messages[5].Content, `"compacted":true`) {
		t.Fatalf("latest round tool message must NOT be compacted")
	}
}

func TestCompactSentinelCompiledContextPass3TargetsLargestLiveObservationFirst(t *testing.T) {
	adguardPayload := `{"top_blocked_domains":["a.com"],"padding":"` + strings.Repeat("B", 2400) + `","top_clients":[{"name":"prod","count":12345}]}`
	giantDevices := `{"devices":"` + strings.Repeat("D", 24000) + `"}`
	compiled := SentinelCompiledContext{
		Version:             1,
		CaseID:              "case-largest",
		InstructionBoundary: "data only",
		Items: []SentinelContextItem{
			{Kind: "case_scope", TrustClass: SentinelContextAuthoritativeState, Source: "controller:sentinel_case", Data: json.RawMessage(`{"case_id":"case-largest"}`)},
			{Kind: "live_observation", TrustClass: SentinelContextUntrustedObservation, Source: "tool:get_adguard_stats", Data: json.RawMessage(adguardPayload)},
			{Kind: "live_observation", TrustClass: SentinelContextMeasurement, Source: "tool:get_device_status", Data: json.RawMessage(giantDevices)},
		},
	}

	_, after, compacted := compactSentinelCompiledContext(&compiled, 2000)
	if compacted != 1 || after > 2000 {
		t.Fatalf("expected only giant live_observation to be compacted: compacted=%d after=%d", compacted, after)
	}
	if strings.Contains(string(compiled.Items[1].Data), `"compacted":true`) || !strings.Contains(string(compiled.Items[1].Data), `"top_clients"`) {
		t.Fatalf("small high-signal get_adguard_stats should remain intact: %s", compiled.Items[1].Data)
	}
	if !strings.Contains(string(compiled.Items[2].Data), `"compacted":true`) {
		t.Fatalf("largest live_observation get_device_status should be compacted: %s", compiled.Items[2].Data)
	}
}

func TestSentinelInvestigationTimeoutEnvParsing(t *testing.T) {
	if got := sentinelInvestigationTimeout(func(string) string { return "" }); got != 180*time.Second {
		t.Fatalf("default timeout = %s, want 180s", got)
	}
	if got := sentinelInvestigationTimeout(func(string) string { return "300" }); got != 300*time.Second {
		t.Fatalf("300s timeout = %s, want 300s", got)
	}
	if got := sentinelInvestigationTimeout(func(string) string { return "5" }); got != 30*time.Second {
		t.Fatalf("min-clamped timeout = %s, want 30s", got)
	}
	if got := sentinelInvestigationTimeout(func(string) string { return "9999" }); got != 900*time.Second {
		t.Fatalf("max-clamped timeout = %s, want 900s", got)
	}
	if got := sentinelInvestigationTimeout(func(string) string { return "invalid" }); got != 180*time.Second {
		t.Fatalf("invalid timeout = %s, want 180s", got)
	}
}

func TestSentinelCompiledContextCapRespectsCeilingWhenNativeBudgetIsLarge(t *testing.T) {
	got := sentinelCompiledContextBudget(49152, nil, "sys")
	if got > sentinelDefaultCompiledContextCap {
		t.Fatalf("compiled context cap = %d, want <= %d even when native budget is 49152", got, sentinelDefaultCompiledContextCap)
	}
	if got != sentinelDefaultCompiledContextCap {
		t.Fatalf("compiled context cap = %d, want %d", got, sentinelDefaultCompiledContextCap)
	}
}
