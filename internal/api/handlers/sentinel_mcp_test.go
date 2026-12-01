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
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"openwrt-controller/internal/database"
)

func TestSentinelMCPRevocationAndCaseScope(t *testing.T) {
	const token = "generated-test-value-not-for-production"
	const site = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	const caseID = "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb"
	path := filepath.Join(t.TempDir(), "identities.json")
	data, err := json.Marshal([]sentinelMCPIdentity{{
		Name: "hermes", TokenSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(token))),
		TenantSchema: "tenant_lab", SiteID: site,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	handler := NewSentinelMCPHandler(path)
	call := func(method, params, credential string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)
		req := httptest.NewRequestWithContext(context.Background(), "POST", "https://localhost/api/sentinel/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	if r := call("tools/list", "{}", ""); r.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous response: %d %s", r.Code, r.Body)
	}
	if r := call("tools/list", "{}", token); r.Code != 200 ||
		!strings.Contains(r.Body.String(), "get_site_health") ||
		!strings.Contains(r.Body.String(), "get_case") ||
		!strings.Contains(r.Body.String(), "list_cases") ||
		!strings.Contains(r.Body.String(), "ask_sentinel") ||
		!strings.Contains(r.Body.String(), "get_wan_health") ||
		!strings.Contains(r.Body.String(), "get_firewall_summary") ||
		!strings.Contains(r.Body.String(), "get_adguard_stats") ||
		!strings.Contains(r.Body.String(), "lookup_mac_vendor") ||
		!strings.Contains(r.Body.String(), "ping_host") ||
		strings.Contains(r.Body.String(), "propose_config_change") {
		t.Fatalf("list response missing expected tools or leaked write tool: %d %s", r.Code, r.Body)
	}

	// Verify bridged read-only Sentinel tool works directly over MCP (even without DB)
	if r := call("tools/call", `{"name":"lookup_mac_vendor","arguments":{"mac":"3c:28:6d:0f:85:db"}}`, token); r.Code != 200 || !strings.Contains(r.Body.String(), "Google, Inc.") {
		t.Fatalf("lookup_mac_vendor MCP call failed: %d %s", r.Code, r.Body)
	}
	if r := call("tools/call", `{"name":"lookup_mac_vendor","arguments":{"mac":"3e:fb:ef:76:06:79"}}`, token); r.Code != 200 || !strings.Contains(r.Body.String(), `"locally_administered":true`) {
		t.Fatalf("lookup_mac_vendor randomized MAC MCP call failed: %d %s", r.Code, r.Body)
	}

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	previous := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previous; _ = db.Close() })
	mock.ExpectQuery(`WHERE site_id = \$1 AND id = \$2`).WithArgs(site, caseID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "site_id", "severity", "status", "title", "summary", "updated_at"}))
	params := fmt.Sprintf(`{"name":"get_case","arguments":{"case_id":%q}}`, caseID)
	if r := call("tools/call", params, token); r.Code != 200 || !strings.Contains(r.Body.String(), "case unavailable") {
		t.Fatalf("case response: %d %s", r.Code, r.Body)
	}
	mock.ExpectQuery(`SELECT count\(d.id\).*FROM "tenant_lab".incidents WHERE site_id = \$1.*s.id = \$1`).WithArgs(site).
		WillReturnRows(sqlmock.NewRows([]string{"devices", "fresh", "now", "open", "opened", "resolved"}).
			AddRow(3, 2, time.Now(), 1, 2, 1))
	if r := call("tools/call", `{"name":"get_site_health","arguments":{}}`, token); r.Code != 200 ||
		!strings.Contains(r.Body.String(), `"open_incidents":1`) {
		t.Fatalf("health response: %d %s", r.Code, r.Body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := call("tools/list", "{}", token); r.Code != http.StatusUnauthorized {
		t.Fatalf("revoked response: %d %s", r.Code, r.Body)
	}
}

func TestSentinelMCPTrustProxyTLSHeader(t *testing.T) {
	const token = "generated-test-value-not-for-production"
	const site = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	path := filepath.Join(t.TempDir(), "identities.json")
	data, _ := json.Marshal([]sentinelMCPIdentity{{
		Name: "openclaw", TokenSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(token))),
		TenantSchema: "tenant_lab", SiteID: site,
	}})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	handler := NewSentinelMCPHandler(path)

	doProxyReq := func(xfp string) *httptest.ResponseRecorder {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
		req := httptest.NewRequestWithContext(context.Background(), "POST", "http://127.0.0.1:3000/api/sentinel/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		req.Header.Set("Authorization", "Bearer "+token)
		if xfp != "" {
			req.Header.Set("X-Forwarded-Proto", xfp)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}

	// Default (trust disabled): HTTP + X-Forwarded-Proto must return 404.
	t.Setenv("SENTINEL_MCP_TRUST_PROXY_TLS", "false")
	if r := doProxyReq("https"); r.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when proxy TLS trust disabled, got %d", r.Code)
	}

	// Enabled: X-Forwarded-Proto=https accepted, plain http still rejected.
	t.Setenv("SENTINEL_MCP_TRUST_PROXY_TLS", "true")
	if r := doProxyReq("http"); r.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for X-Forwarded-Proto=http, got %d", r.Code)
	}
	if r := doProxyReq("https"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "ask_sentinel") {
		t.Fatalf("expected 200 with X-Forwarded-Proto=https, got %d %s", r.Code, r.Body)
	}
}

func TestRequestClientIPRespectsTrustedPrivateProxy(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3000/api/telemetry", nil)
	req.RemoteAddr = "192.168.144.2:54321"
	req.Header.Set("X-Real-IP", "10.128.128.3")
	req.Header.Set("X-Forwarded-For", "10.128.128.3, 192.168.144.2")

	// Disabled by default: ignores proxy headers.
	t.Setenv("TRUST_PROXY_HEADERS", "false")
	if got := requestClientIP(req); got != "192.168.144.2" {
		t.Fatalf("expected RemoteAddr when TRUST_PROXY_HEADERS=false, got %q", got)
	}

	// Enabled + private proxy peer: extracts real device IP.
	t.Setenv("TRUST_PROXY_HEADERS", "true")
	if got := requestClientIP(req); got != "10.128.128.3" {
		t.Fatalf("expected 10.128.128.3 behind private proxy, got %q", got)
	}

	// Public RemoteAddr must NEVER trust spoofed X-Forwarded-For/X-Real-IP.
	pubReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3000/api/telemetry", nil)
	pubReq.RemoteAddr = "203.0.113.10:1234"
	pubReq.Header.Set("X-Real-IP", "10.128.128.1")
	if got := requestClientIP(pubReq); got != "203.0.113.10" {
		t.Fatalf("public peer must not spoof client IP, got %q", got)
	}
}
