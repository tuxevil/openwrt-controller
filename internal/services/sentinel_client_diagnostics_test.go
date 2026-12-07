package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"openwrt-controller/internal/database"
)

func TestExtractSentinelMACFromQueryAndToolPlan(t *testing.T) {
	if got := extractSentinelMACFromQuery("por que este cliente no se esta pudiendo conectar? 3C:28:6D:0F:85:DB"); got != "3c:28:6d:0f:85:db" {
		t.Fatalf("extractSentinelMACFromQuery() = %q, want 3c:28:6d:0f:85:db", got)
	}
	if got := extractSentinelMACFromQuery("How many clients are connected?"); got != "" {
		t.Fatalf("expected empty MAC, got %q", got)
	}

	planWithMAC := sentinelContextToolPlan("por que este cliente no se esta pudiendo conectar? 3c:28:6d:0f:85:db", SentinelCase{SiteID: "site-1"})
	if len(planWithMAC) == 0 || planWithMAC[0] != "search_logs" {
		t.Fatalf("planWithMAC = %v, want search_logs first", planWithMAC)
	}
	hasClients := false
	for _, tool := range planWithMAC {
		if tool == "get_site_clients" {
			hasClients = true
		}
	}
	if !hasClients {
		t.Fatalf("planWithMAC = %v, expected get_site_clients", planWithMAC)
	}

	planWithoutMAC := sentinelContextToolPlan("por que este cliente no se puede conectar por dhcp?", SentinelCase{SiteID: "site-1"})
	hasLogs, hasSiteClients := false, false
	for _, tool := range planWithoutMAC {
		if tool == "search_logs" {
			hasLogs = true
		}
		if tool == "get_site_clients" {
			hasSiteClients = true
		}
	}
	if !hasLogs || !hasSiteClients {
		t.Fatalf("planWithoutMAC = %v, want both search_logs and get_site_clients", planWithoutMAC)
	}
}

func TestSentinelClientClassificationDistinguishesActiveWirelessFromCaches(t *testing.T) {
	clients := map[string]map[string]bool{}
	collectSentinelMACList(clients, []interface{}{
		map[string]interface{}{"mac": "aa:bb:cc:dd:ee:01"},
	}, "wireless_station")
	collectSentinelMACList(clients, []interface{}{
		map[string]interface{}{"mac": "3c:28:6d:0f:85:db", "ip": "10.128.128.161"},
		map[string]interface{}{"mac": "aa:bb:cc:dd:ee:01", "ip": "10.128.128.10"},
	}, "arp")
	collectSentinelMACList(clients, []interface{}{
		map[string]interface{}{"mac": "e8:9f:80:14:69:c5", "port": "1", "is_local": "yes"},
		map[string]interface{}{"mac": "bc:24:11:0b:ea:8f", "port": "2", "is_local": "no"},
	}, "bridge")
	collectSentinelMACList(clients, []interface{}{
		map[string]interface{}{"mac": "11:22:33:44:55:66", "ip": "10.128.128.99"},
	}, "dhcp_lease")

	if _, exists := clients["E8:9F:80:14:69:C5"]; exists {
		t.Fatal("local bridge port MAC must be excluded from client list")
	}
	if got := classifySentinelClientConnection(clients["AA:BB:CC:DD:EE:01"]); got != "wireless" {
		t.Fatalf("active wireless station classified as %q, want wireless", got)
	}
	if got := classifySentinelClientConnection(clients["3C:28:6D:0F:85:DB"]); got != "wired_or_cached" {
		t.Fatalf("ARP-only MAC classified as %q, want wired_or_cached", got)
	}
	if got := classifySentinelClientConnection(clients["BC:24:11:0B:EA:8F"]); got != "wired_or_cached" {
		t.Fatalf("bridge-only MAC classified as %q, want wired_or_cached", got)
	}
	if got := classifySentinelClientConnection(clients["11:22:33:44:55:66"]); got != "dhcp_lease_only" {
		t.Fatalf("DHCP-lease-only MAC classified as %q, want dhcp_lease_only", got)
	}
}

func TestCreateSentinelProposalRejectsUnknownManagedDevice(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	previous := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = previous
		_ = db.Close()
	})

	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM tenant_demo.devices WHERE id = $1)")).
		WithArgs("3c:28:6d:0f:85:db").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))

	draft := &SentinelProposalDraft{
		DeviceID:      "3c:28:6d:0f:85:db",
		Config:        "system",
		Summary:       "Bogus client proposal",
		BlockedReason: "proposal targets a device outside the Case site scope",
	}
	_, err = CreateSentinelProposal("tenant_demo", "", "", "tuxevil", draft)
	if !errors.Is(err, ErrSentinelProposalUnknownDevice) {
		t.Fatalf("CreateSentinelProposal() err = %v, want ErrSentinelProposalUnknownDevice", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSentinelPromptGuidesClientLogTroubleshootingAndLanguage(t *testing.T) {
	for _, needle := range []string{
		"Answer in the same language as the operator's question",
		"inspect search_logs",
		"DHCPDISCOVER/DHCPOFFER/DHCPREQUEST/DHCPACK",
		"never put a client MAC",
		"ALWAYS include the owning router/AP node hostname",
		"never repeat an earlier answer about a different client",
	} {
		if !strings.Contains(sentinelAgentSystemPrompt, needle) {
			t.Fatalf("sentinelAgentSystemPrompt missing guidance %q", needle)
		}
	}

	if got := extractSentinelClientRefFromQuery("me gustaria identificar este cliente 10.128.128.219, que me puedes decir sobre el?"); got != "10.128.128.219" {
		t.Fatalf("extractSentinelClientRefFromQuery(ip) = %q, want 10.128.128.219", got)
	}
	planWithIP := sentinelContextToolPlan("me gustaria identificar este cliente 10.128.128.219", SentinelCase{SiteID: "site-1"})
	if len(planWithIP) == 0 || planWithIP[0] != "search_logs" {
		t.Fatalf("planWithIP = %v, want search_logs first", planWithIP)
	}

	if got := sentinelResponseLanguageInstruction("por que este cliente no se esta pudiendo conectar? 3c:28:6d:0f:85:db"); !strings.Contains(got, "ESPAÑOL") {
		t.Fatalf("expected Spanish language directive, got %q", got)
	}
	if got := sentinelResponseLanguageInstruction("ayudame a identificar el cliente 10.128.128.219"); !strings.Contains(got, "ESPAÑOL") {
		t.Fatalf("expected Spanish language directive for 'ayudame a identificar el cliente', got %q", got)
	}
	if got := sentinelResponseLanguageInstruction("¿Cuál es el estado de la red?"); !strings.Contains(got, "ESPAÑOL") {
		t.Fatalf("expected Spanish language directive for accented query, got %q", got)
	}
	if got := sentinelResponseLanguageInstruction("Why is client 3c:28:6d:0f:85:db failing DHCP?"); strings.Contains(got, "ESPAÑOL") {
		t.Fatalf("English query should not force Spanish, got %q", got)
	}
	t.Setenv("SENTINEL_DEFAULT_LANGUAGE", "es")
	if got := sentinelResponseLanguageInstruction("10.128.128.219"); !strings.Contains(got, "ESPAÑOL") {
		t.Fatalf("expected Spanish fallback with SENTINEL_DEFAULT_LANGUAGE=es, got %q", got)
	}
	if got := sentinelResponseLanguageInstruction("Why is client 3c:28:6d:0f:85:db failing DHCP?"); strings.Contains(got, "ESPAÑOL") {
		t.Fatalf("explicit English query should still stay English even with SENTINEL_DEFAULT_LANGUAGE=es, got %q", got)
	}
}

func TestSentinelSiteClientsContextPrioritizesWirelessAndAvoidsTruncation(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	previous := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = previous
		_ = db.Close()
	})

	arpEntries := make([]map[string]any, 0, 75)
	for i := 0; i < 75; i++ {
		// Locally administered MACs (second hex digit 2/6/A/E) mixed with regular MACs.
		arpEntries = append(arpEntries, map[string]any{
			"mac": fmt.Sprintf("02:00:00:00:%02x:%02x", i/256, i%256),
			"ip":  fmt.Sprintf("10.128.128.%d", 100+(i%150)),
		})
	}
	wirelessStations := map[string]any{
		"phy2-ap0": []map[string]any{
			{"mac": "ff:ee:dd:cc:bb:01"},
			{"mac": "ff:ee:dd:cc:bb:02"},
		},
	}
	stateBytes, _ := json.Marshal(map[string]any{
		"arp_table":         arpEntries,
		"wireless_stations": wirelessStations,
	})

	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, state_json FROM tenant_demo.devices")).
		WithArgs("site-1", 1000).
		WillReturnRows(sqlmock.NewRows([]string{"id", "state_json"}).AddRow("e8:9f:80:14:69:c5", stateBytes))
	// LoadNetworkIdentityDirectory queries devices, client_hostnames, and client_trust_rules; return empty/no-error gracefully.
	mock.ExpectQuery("FROM tenant_demo\\.devices").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "state_json"}))

	res, err := getSentinelSiteClientsContext(context.Background(), "tenant_demo", "site-1", 50)
	if err != nil {
		t.Fatalf("getSentinelSiteClientsContext failed: %v", err)
	}
	encoded := encodeSentinelToolResult(res)
	if strings.Contains(encoded, `"truncated_result"`) {
		t.Fatalf("get_site_clients output exceeded sentinelMaxResultLen (%d bytes) and was truncated: %d bytes", sentinelMaxResultLen, len(encoded))
	}
	if strings.Contains(encoded, `"vendor_note"`) {
		t.Fatalf("bulk get_site_clients must not repeat verbose vendor_note strings: %s", encoded)
	}
	if res["wireless_clients"] != 2 {
		t.Fatalf("wireless_clients = %v, want 2", res["wireless_clients"])
	}
	identities, ok := res["client_identities"].([]map[string]interface{})
	if !ok || len(identities) < 2 {
		t.Fatalf("unexpected client_identities: %#v", res["client_identities"])
	}
	if identities[0]["active_wireless"] != true || identities[1]["active_wireless"] != true {
		t.Fatalf("expected active_wireless clients prioritized first, got %#v and %#v", identities[0], identities[1])
	}
}

func TestSentinelIncidentsPrefetchLimitAndOpenFirstOrdering(t *testing.T) {
	rawArgs := sentinelContextToolArguments("get_incidents", SentinelCase{SiteID: "site-1"})
	var args map[string]any
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		t.Fatal(err)
	}
	if lim, ok := args["limit"].(float64); !ok || lim > 20 {
		t.Fatalf("get_incidents prefetch limit = %v, want <= 20 to keep turn-1 prompt lean", args["limit"])
	}

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	previous := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = previous
		_ = db.Close()
	})

	now := time.Now().UTC()
	mock.ExpectQuery(`ORDER BY CASE WHEN i\.status = 'OPEN' THEN 0 ELSE 1 END, i\.created_at DESC LIMIT \$2`).
		WithArgs("site-1", 15).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "site_id", "device_id", "incident_type", "severity", "status", "created_at", "resolved_at", "device_name",
		}).AddRow("inc-1", "site-1", "78:8a:20:2c:c1:12", "SIGNAL_CRITICAL", "CRITICAL", "OPEN", now, nil, "uapmesh"))

	out, err := sentinelGetIncidentsTool(context.Background(), sentinelToolInvocation{
		Schema: "tenant_demo",
		Args:   map[string]interface{}{"site_id": "site-1"},
		Limit:  15,
	})
	if err != nil {
		t.Fatalf("sentinelGetIncidentsTool failed: %v", err)
	}
	rows, ok := out.([]map[string]interface{})
	if !ok || len(rows) != 1 {
		t.Fatalf("unexpected incidents output: %#v", out)
	}
	if _, hasSiteID := rows[0]["site_id"]; hasSiteID {
		t.Fatalf("redundant per-row site_id should be omitted when scoped by site_id: %#v", rows[0])
	}
	if _, hasResolved := rows[0]["resolved_at"]; hasResolved {
		t.Fatalf("nil resolved_at should be omitted for OPEN incidents: %#v", rows[0])
	}
}
