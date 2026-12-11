package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Layer 1 (system prompt + tools catalog) must be byte-identical
// across requests: it is the llama.cpp slot-cache prefix.
func TestSentinelCatalogAndSystemPromptDeterministic20x(t *testing.T) {
	referenceCatalog, err := json.Marshal(sentinelNativeCatalogForNames(nil, true))
	if err != nil {
		t.Fatal(err)
	}
	referenceSystem := sentinelNativeSystemPrompt(true)
	referenceSystemNoProposal := sentinelNativeSystemPrompt(false)
	for i := 0; i < 20; i++ {
		got, err := json.Marshal(sentinelNativeCatalogForNames(nil, true))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, referenceCatalog) {
			t.Fatalf("catalog differs on iteration %d", i)
		}
		if sentinelNativeSystemPrompt(true) != referenceSystem {
			t.Fatalf("system prompt (proposal) differs on iteration %d", i)
		}
		if sentinelNativeSystemPrompt(false) != referenceSystemNoProposal {
			t.Fatalf("system prompt (no proposal) differs on iteration %d", i)
		}
	}
	// The full catalog is fixed regardless of per-query routing hints.
	routed := sentinelNativeCatalogForNames([]string{"get_device_status"}, true)
	routedBytes, _ := json.Marshal(routed)
	if bytes.Equal(routedBytes, referenceCatalog) {
		t.Fatal("routed subset unexpectedly equals full catalog")
	}
}

// Layer 2 (static scope) must not change when volatile fields
// (created_at, live telemetry in later items) change.
func TestSentinelStaticLayerIgnoresVolatileFields(t *testing.T) {
	makeCompiled := func(createdAt, telemetry string) SentinelCompiledContext {
		return SentinelCompiledContext{
			Version:             1,
			InstructionBoundary: "data only",
			Items: []SentinelContextItem{
				{Kind: "case_scope", TrustClass: SentinelContextAuthoritativeState, Source: "controller:sentinel_case",
					Data: sentinelJSONData(map[string]interface{}{
						"case_id": "case-1", "source": "incident", "site_id": "site-1", "device_id": "dev-1",
						"severity": "HIGH", "status": "OPEN", "created_at": createdAt,
					})},
				{Kind: "tool_prefetch", TrustClass: SentinelContextMeasurement, Source: "tool:get_device_status",
					Data: sentinelJSONData(map[string]interface{}{"uptime": telemetry})},
			},
		}
	}
	a := makeCompiled("2026-12-10T00:00:00Z", "100d")
	b := makeCompiled("2026-12-11T23:59:59Z", "3d")
	if sentinelStaticLayer(a) == "" {
		t.Fatal("static layer rendered empty")
	}
	if sentinelStaticLayer(a) != sentinelStaticLayer(b) {
		t.Fatalf("static layer changed with volatile fields:\n%s\nvs\n%s", sentinelStaticLayer(a), sentinelStaticLayer(b))
	}
	if sentinelVolatileLayer(a) == sentinelVolatileLayer(b) {
		t.Fatal("volatile layer should differ when telemetry differs")
	}
	if strings.Contains(sentinelVolatileLayer(a), "case_scope") {
		t.Fatal("volatile layer must exclude case_scope (covered by static layer)")
	}
}

// Multi-turn tool loop: history is append-only and reasoning_content
// is re-sent byte-exact on the next request (preserve_thinking).
func TestSentinelNativeAppendOnlyAndReasoningPassthrough(t *testing.T) {
	var bodies [][]byte
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, body)
		requests++
		w.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"content":null,"reasoning_content":"think-123-exact","tool_calls":[{"id":"call_a","type":"function","function":{"name":"get_device_status","arguments":"{}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110,"prompt_tokens_details":{"cached_tokens":80}}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"done"}}],"usage":{"prompt_tokens":130,"completion_tokens":5,"total_tokens":135,"prompt_tokens_details":{"cached_tokens":120}}}`)
	}))
	defer server.Close()

	conversation := sentinelNativeConversation{
		route:    SentinelModelRoute{BaseURL: server.URL, Model: "test", ToolMode: "native_tools"},
		messages: []aiChatMessage{{Role: "user", Content: "Check status"}},
		callIDs:  make(map[string]bool),
	}
	turn, _, _, err := conversation.next(context.Background(), 2)
	if err != nil || len(turn.ToolCalls) != 1 {
		t.Fatalf("first turn %+v, %v", turn, err)
	}
	conversation.addResult(0, "get_device_status", "{}", true)
	if _, _, _, err := conversation.next(context.Background(), 0); err != nil {
		t.Fatalf("second turn: %v", err)
	}
	if len(bodies) != 2 {
		t.Fatalf("requests = %d, want 2", len(bodies))
	}
	if !strings.Contains(string(bodies[1]), `"reasoning_content":"think-123-exact"`) {
		t.Fatalf("second request did not preserve reasoning_content verbatim:\n%s", bodies[1])
	}
	if !strings.Contains(string(bodies[0]), `"cache_prompt":true`) {
		t.Fatalf("investigation requests must send cache_prompt=true:\n%s", bodies[0])
	}
	extract := func(body []byte) []json.RawMessage {
		var req struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		return req.Messages
	}
	first, second := extract(bodies[0]), extract(bodies[1])
	if len(second) <= len(first) {
		t.Fatalf("history did not grow: %d -> %d messages", len(first), len(second))
	}
	for i := range first {
		if !bytes.Equal(first[i], second[i]) {
			t.Fatalf("message %d changed between turns (append-only violated):\n%s\nvs\n%s", i, first[i], second[i])
		}
	}
}

// One-shot requests can opt out of the prompt cache, and cached
// token accounting is parsed from usage details.
func TestSentinelCachePromptOptOutAndCachedTokensParsing(t *testing.T) {
	var captured []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"model":"test","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"prompt_tokens_details":{"cached_tokens":777}}}`)
	}))
	defer server.Close()

	reply, err := requestAICompletion(context.Background(), server.URL, "", map[string]interface{}{
		"model":        "test",
		"cache_prompt": false,
		"messages": []aiChatMessage{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "usr"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(captured), `"cache_prompt":false`) {
		t.Fatalf("cache_prompt=false not sent:\n%s", captured)
	}
	if reply.Usage.CachedTokens != 777 {
		t.Fatalf("cached tokens = %d, want 777 (body: %s)", reply.Usage.CachedTokens, captured)
	}
	if reply.Usage.PromptTokens != 100 {
		t.Fatalf("prompt tokens = %d, want 100", reply.Usage.PromptTokens)
	}
}
