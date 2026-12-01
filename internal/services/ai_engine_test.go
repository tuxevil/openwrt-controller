package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseAICompletionAcceptsJSONAndCodeFence(t *testing.T) {
	for _, content := range []string{
		`{"intent":"GET_DEVICE_STATUS","summary":"Checking devices"}`,
		"```json\n{\"intent\":\"GET_DEVICE_STATUS\",\"summary\":\"Checking devices\"}\n```",
	} {
		if _, err := ParseAICompletion(content); err != nil {
			t.Fatalf("ParseAICompletion rejected valid provider output: %v", err)
		}
	}
}

func TestParseAICompletionRejectsNonJSON(t *testing.T) {
	if _, err := ParseAICompletion("not JSON"); err == nil {
		t.Fatal("expected invalid provider output to be rejected")
	}
}

func TestSentinelGlobalPromptExplainsTrustedOperatorContext(t *testing.T) {
	prompt := sentinelGlobalAnalysisPrompt("base prompt")
	for _, expected := range []string{"TRUSTED", "operator", "failed authentication", "MAC"} {
		if !strings.Contains(strings.ToLower(prompt), strings.ToLower(expected)) {
			t.Fatalf("trusted identity guidance missing %q: %s", expected, prompt)
		}
	}
}

func TestRequestAICompletionViaOpenAISDKRoundTrip(t *testing.T) {
	t.Setenv("SENTINEL_OFFGRID", "false")
	t.Setenv("OPENAI_API_KEY", "should-not-leak-to-keyless-local")

	var gotPath, gotAuth, gotCacheControl string
	var gotBody map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotCacheControl = r.Header.Get("Cache-Control")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"id":"chatcmpl-test",
			"object":"chat.completion",
			"created":1733000000,
			"model":"gemma4:e4b",
			"choices":[{
				"index":0,
				"finish_reason":"stop",
				"message":{
					"role":"assistant",
					"content":"Respuesta final limpia.",
					"reasoning_content":"pensamiento interno separado"
				}
			}],
			"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}
		}`)
	}))
	defer server.Close()

	reply, err := requestAICompletion(context.Background(), server.URL+"/v1", "", map[string]any{
		"model": "gemma4:e4b",
		"messages": []aiChatMessage{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "hola"},
		},
		"enable_thinking": true,
		"caching":         false,
	})
	if err != nil {
		t.Fatalf("requestAICompletion failed: %v", err)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("path = %q, want /v1/chat/completions", gotPath)
	}
	if gotAuth != "" {
		t.Fatalf("keyless local request leaked Authorization header: %q", gotAuth)
	}
	if !strings.Contains(gotCacheControl, "no-cache") {
		t.Fatalf("expected Cache-Control no-cache when enable_thinking set, got %q", gotCacheControl)
	}
	if gotBody["enable_thinking"] != true || gotBody["caching"] != false {
		t.Fatalf("extra fields not forwarded: %+v", gotBody)
	}
	if len(reply.Choices) != 1 || reply.Choices[0].Message.Content != "Respuesta final limpia." {
		t.Fatalf("unexpected reply content: %+v", reply)
	}
	if reply.Choices[0].Message.ReasoningContent != "pensamiento interno separado" {
		t.Fatalf("expected isolated reasoning_content, got %q", reply.Choices[0].Message.ReasoningContent)
	}
	if reply.Usage.TotalTokens != 120 || reply.Usage.PromptTokens != 100 || reply.Usage.CompletionTokens != 20 {
		t.Fatalf("unexpected usage: %+v", reply.Usage)
	}
}

func TestRequestAICompletionRetriesTransient503Once(t *testing.T) {
	t.Setenv("SENTINEL_OFFGRID", "false")
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":{"message":"backend warming up"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"ok","object":"chat.completion","created":1733000000,"model":"gemma4:e4b","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer server.Close()

	reply, err := requestAICompletion(context.Background(), server.URL+"/v1", "test-key", map[string]any{
		"model":    "gemma4:e4b",
		"messages": []aiChatMessage{{Role: "user", Content: "ping"}},
	})
	if err != nil {
		t.Fatalf("expected retry recovery after 503, got error: %v", err)
	}
	if attempts.Load() != 2 || reply.Choices[0].Message.Content != "ok" {
		t.Fatalf("expected 2 attempts and ok reply: attempts=%d reply=%+v", attempts.Load(), reply)
	}
}

func TestRequestAICompletionOffgridRejectsPublicIP(t *testing.T) {
	t.Setenv("SENTINEL_OFFGRID", "true")
	_, err := requestAICompletion(context.Background(), "https://1.1.1.1/v1", "k", map[string]any{
		"model":    "gemma4:e4b",
		"messages": []aiChatMessage{{Role: "user", Content: "test"}},
	})
	if err == nil {
		t.Fatal("expected off-grid mode to reject public IP endpoint")
	}
}
