package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSentinelA2APeersValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "peers.json")

	// Reject world-readable file
	if err := os.WriteFile(path, []byte(`[]`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSentinelA2APeers(path); err == nil {
		t.Fatal("expected error for mode 0644 peers file")
	}

	// Reject insecure http without allow_http
	data, _ := json.Marshal([]SentinelA2APeer{{
		Name: "hermes", URL: "http://10.128.128.10:8080/a2a",
	}})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSentinelA2APeers(path); err == nil {
		t.Fatal("expected error for http URL without allow_http")
	}

	// Accept https URL and duplicate rejection (use a fresh file because
	// os.WriteFile does not tighten permissions on an existing 0644 file).
	path0600 := filepath.Join(dir, "peers-0600.json")
	data, _ = json.Marshal([]SentinelA2APeer{{
		Name: "hermes", URL: "https://10.128.128.10:8443/a2a", Token: "tok-test", Description: "Hermes agent",
	}})
	if err := os.WriteFile(path0600, data, 0600); err != nil {
		t.Fatal(err)
	}
	peers, err := LoadSentinelA2APeers(path0600)
	if err != nil || len(peers) != 1 || peers[0].Name != "hermes" {
		t.Fatalf("unexpected result: peers=%+v err=%v", peers, err)
	}

	data, _ = json.Marshal([]SentinelA2APeer{
		{Name: "hermes", URL: "https://10.128.128.10:8443/a2a"},
		{Name: "hermes", URL: "https://10.128.128.11:8443/a2a"},
	})
	if err := os.WriteFile(path0600, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSentinelA2APeers(path0600); err == nil {
		t.Fatal("expected error for duplicate peer name")
	}
}

func TestCallSentinelA2APeerTaskAndMessage(t *testing.T) {
	var gotAuth string
	var gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotMethod, _ = req["method"].(string)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"jsonrpc":"2.0",
			"id":"1",
			"result":{
				"id":"task-123",
				"kind":"task",
				"status":{"state":"completed"},
				"artifacts":[{"parts":[{"kind":"text","text":"WAN OK en el peer remoto"}]}]
			}
		}`))
	}))
	defer srv.Close()

	peer := SentinelA2APeer{Name: "hermes", URL: srv.URL, Token: "secret-tok", AllowHTTP: true}
	out, err := CallSentinelA2APeer(context.Background(), srv.Client(), peer, "Revisa estado", "ctx-1")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer secret-tok" || gotMethod != "message/send" {
		t.Fatalf("unexpected request: auth=%q method=%q", gotAuth, gotMethod)
	}
	if out["task_id"] != "task-123" || out["state"] != "completed" {
		t.Fatalf("unexpected task metadata: %+v", out)
	}
	reply, _ := out["reply"].(string)
	if !strings.Contains(reply, "WAN OK") {
		t.Fatalf("unexpected reply: %q", reply)
	}
	note, _ := out["trust_note"].(string)
	if !strings.Contains(note, "untrusted") {
		t.Fatalf("missing untrusted trust_note: %q", note)
	}
}

func TestSentinelA2AToolRegisteredAsReadOnly(t *testing.T) {
	desc, ok := sentinelToolRegistry.Descriptor("delegate_to_agent")
	if !ok {
		t.Fatal("delegate_to_agent must be registered")
	}
	if desc.SideEffectClass != SentinelToolSideEffectNone {
		t.Fatalf("side effect class = %q, want none", desc.SideEffectClass)
	}
	if desc.ResultTrustClass != SentinelToolTrustUntrustedEvidence {
		t.Fatalf("trust class = %q, want untrusted_evidence", desc.ResultTrustClass)
	}
}
