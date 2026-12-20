package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSentinelA2AAgentCard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identities.json")
	if err := os.WriteFile(path, []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	handler := NewSentinelA2AAgentCardHandler(path)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "https://nerve.local/.well-known/agent-card.json", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{`"Sentinel AI"`, `"protocolVersion":"0.3.0"`, `"preferredTransport":"JSONRPC"`, `"approval_gated_proposals"`, `"network_diagnostics"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("agent card missing %s: %s", want, body)
		}
	}
}

func TestSentinelA2AAuthScopeSendGetAndRevocation(t *testing.T) {
	const tokHermes = "hermes-a2a-test-token-0123456789abcdef"
	const tokOther = "openclaw-a2a-test-token-0123456789abcd"
	const siteA = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	const siteB = "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb"

	path := filepath.Join(t.TempDir(), "identities.json")
	data, _ := json.Marshal([]sentinelMCPIdentity{
		{
			Name: "hermes", TokenSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(tokHermes))),
			TenantSchema: "tenant_a", SiteID: siteA,
		},
		{
			Name: "openclaw", TokenSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(tokOther))),
			TenantSchema: "tenant_b", SiteID: siteB,
		},
	})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	stub := func(_ context.Context, id sentinelMCPIdentity, query, ctxID string) (*sentinelA2ATaskRecord, error) {
		return &sentinelA2ATaskRecord{
			ContextID:      ctxID,
			TenantSchema:   id.TenantSchema,
			SiteID:         id.SiteID,
			ClientName:     id.Name,
			ConversationID: "conv-1",
			CaseID:         "case-1",
			State:          "completed",
			Message:        "OK: " + query,
			Artifacts: []map[string]any{
				{"artifactId": "a1", "name": "sentinel_answer", "parts": []sentinelA2AMessagePart{{Kind: "text", Text: "OK: " + query}}},
			},
			Proposal: &sentinelA2AProposalRef{
				ID:     "prop-1",
				Status: "PENDING",
				Note:   "Approval-gated draft stored as PENDING in Nerve Center; requires human approval and was NOT executed.",
			},
		}, nil
	}

	handler := NewSentinelA2AHandler(path, stub)
	rpc := func(body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "https://nerve.local/api/sentinel/a2a", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}

	// Unauthenticated request rejected
	if r := rpc(`{"jsonrpc":"2.0","id":1,"method":"tasks/get","params":{"id":"x"}}`, ""); r.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for anonymous call, got %d %s", r.Code, r.Body.String())
	}

	// Send task as hermes
	sendBody := `{"jsonrpc":"2.0","id":2,"method":"message/send","params":{"message":{"role":"user","parts":[{"kind":"text","text":"Revisa WAN"}]}}}`
	r := rpc(sendBody, tokHermes)
	if r.Code != http.StatusOK {
		t.Fatalf("message/send status = %d body = %s", r.Code, r.Body.String())
	}
	var sendResp struct {
		Result struct {
			ID     string `json:"id"`
			Status struct {
				State string `json:"state"`
			} `json:"status"`
			Metadata struct {
				SiteID   string                  `json:"site_id"`
				Proposal *sentinelA2AProposalRef `json:"proposal"`
			} `json:"metadata"`
		} `json:"result"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &sendResp); err != nil {
		t.Fatal(err)
	}
	if sendResp.Result.ID == "" || sendResp.Result.Status.State != "completed" || sendResp.Result.Metadata.SiteID != siteA {
		t.Fatalf("unexpected send response: %s", r.Body.String())
	}
	if sendResp.Result.Metadata.Proposal == nil || sendResp.Result.Metadata.Proposal.Status != "PENDING" {
		t.Fatalf("expected PENDING proposal ref in metadata: %s", r.Body.String())
	}

	// Same owner can read task
	getBody := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"tasks/get","params":{"id":%q}}`, sendResp.Result.ID)
	if gr := rpc(getBody, tokHermes); gr.Code != http.StatusOK || !strings.Contains(gr.Body.String(), "Revisa WAN") {
		t.Fatalf("owner tasks/get failed: %d %s", gr.Code, gr.Body.String())
	}

	// Cross-tenant/client cannot read task
	if gr := rpc(getBody, tokOther); gr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant tasks/get, got %d %s", gr.Code, gr.Body.String())
	}

	// Streaming message/stream emits working + artifact + final status
	streamBody := `{"jsonrpc":"2.0","id":4,"method":"message/stream","params":{"message":{"role":"user","parts":[{"kind":"text","text":"Estado wifi"}]}}}`
	sr := rpc(streamBody, tokHermes)
	if sr.Code != http.StatusOK || !strings.Contains(sr.Body.String(), `"kind":"artifact-update"`) || !strings.Contains(sr.Body.String(), `"final":true`) {
		t.Fatalf("message/stream failed: %d %s", sr.Code, sr.Body.String())
	}

	// Revoking token immediately blocks access
	if err := os.WriteFile(path, []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	if rr := rpc(getBody, tokHermes); rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revocation, got %d %s", rr.Code, rr.Body.String())
	}
}
