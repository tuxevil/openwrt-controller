package services

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"openwrt-controller/internal/database"
)

func TestParseSentinelEnvelopeAcceptsToolCallsAndProposal(t *testing.T) {
	raw := `{"message":"I found a failed gateway login.","tool_calls":[{"name":"search_logs","arguments":{"query":"failed login","limit":20}}],"proposal":{"summary":"Block the source","device_id":"gw-1","config":"firewall","commands":[{"action":"set","config":"firewall","section":"rule_ai","option":"src","value":"192.0.2.10"}],"health_checks":["192.168.1.1"]}}`
	envelope, err := parseSentinelEnvelope(raw)
	if err != nil {
		t.Fatalf("parseSentinelEnvelope returned error: %v", err)
	}
	if len(envelope.ToolCalls) != 1 || envelope.ToolCalls[0].Name != "search_logs" {
		t.Fatalf("unexpected tool calls: %+v", envelope.ToolCalls)
	}
	if envelope.Proposal == nil || envelope.Proposal.Config != "firewall" {
		t.Fatalf("proposal was not parsed: %+v", envelope.Proposal)
	}
}

func TestValidateSentinelToolCallRejectsUnknownAndUnsafeArguments(t *testing.T) {
	unknown := SentinelToolCall{Name: "run_shell", Arguments: json.RawMessage(`{"command":"id"}`)}
	if err := validateSentinelToolCall(unknown); err == nil {
		t.Fatal("unknown tool should be rejected")
	}
	tooMany := SentinelToolCall{Name: "search_logs", Arguments: json.RawMessage(`{"limit":1001}`)}
	if err := validateSentinelToolCall(tooMany); err == nil {
		t.Fatal("tool limit should be bounded")
	}
	badDevice := SentinelToolCall{Name: "get_device_status", Arguments: json.RawMessage(`{"device_id":"gw-1; DROP TABLE devices"}`)}
	if err := validateSentinelToolCall(badDevice); err == nil {
		t.Fatal("device identifiers must reject SQL/shell syntax")
	}
	clients := SentinelToolCall{Name: "get_site_clients", Arguments: json.RawMessage(`{"site_id":"site-123"}`)}
	if err := validateSentinelToolCall(clients); err != nil {
		t.Fatalf("site client tool should be allowed: %v", err)
	}
}

func TestRedactSentinelSecretsRemovesCredentialsFromContext(t *testing.T) {
	input := `{"password":"secret-value","api_key":"key-value","nested":{"wg_privkey":"private-value"},"message":"normal"}`
	redacted := redactSentinelSecrets(input)
	for _, secret := range []string{"secret-value", "key-value", "private-value"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("secret %q leaked in %q", secret, redacted)
		}
	}
	if !strings.Contains(redacted, "[REDACTED]") {
		t.Fatalf("redaction marker missing: %q", redacted)
	}
}

func TestValidateSentinelProposalBlocksNetworkMutation(t *testing.T) {
	proposal := &SentinelProposalDraft{
		Summary:      "Change LAN address",
		DeviceID:     "gw-1",
		Config:       "network",
		Commands:     []UciCommand{{Action: "set", Config: "network", Section: "lan", Option: "ipaddr", Value: "192.168.2.1"}},
		HealthChecks: []string{"192.168.2.1"},
	}
	if err := validateSentinelProposal(proposal); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("network proposal should be blocked, got %v", err)
	}
}

func TestValidateSentinelProposalBlocksCredentialOptions(t *testing.T) {
	proposal := &SentinelProposalDraft{
		Summary:  "Change wireless key",
		DeviceID: "gw-1",
		Config:   "wireless",
		Commands: []UciCommand{{Action: "set", Config: "wireless", Section: "wifi-iface", Option: "key", Value: "super-secret"}},
	}
	if err := validateSentinelProposal(proposal); err == nil || !strings.Contains(err.Error(), "credential") {
		t.Fatalf("credential proposal should be blocked, got %v", err)
	}
}

func TestSentinelToolArgumentsWithSiteDefaultsSiteScope(t *testing.T) {
	args := SentinelToolArgumentsWithSite(json.RawMessage(`{"limit":25}`), "tenant_acme", "site-123")
	var decoded map[string]interface{}
	if err := json.Unmarshal(args, &decoded); err != nil {
		t.Fatalf("decode tool arguments: %v", err)
	}
	if decoded["schema"] != "tenant_acme" || decoded["site_id"] != "site-123" {
		t.Fatalf("site context was not injected: %#v", decoded)
	}
}

func TestSentinelToolArgumentsWithSitePreservesExplicitScope(t *testing.T) {
	args := SentinelToolArgumentsWithSite(json.RawMessage(`{"site_id":"site-other"}`), "tenant_acme", "site-current")
	var decoded map[string]interface{}
	if err := json.Unmarshal(args, &decoded); err != nil {
		t.Fatalf("decode tool arguments: %v", err)
	}
	if decoded["site_id"] != "site-other" {
		t.Fatalf("explicit site scope was overwritten: %#v", decoded)
	}
}

func TestBuildSentinelInvestigationPromptIncludesCurrentSite(t *testing.T) {
	prompt := buildSentinelInvestigationPromptForSite(nil, "How many clients are connected?", "site-123")
	if !strings.Contains(prompt, "CURRENT SITE CONTEXT") || !strings.Contains(prompt, "site-123") {
		t.Fatalf("site context missing from prompt: %s", prompt)
	}
}

func TestSentinelPromptRoutesHardwareQuestionsToDeviceStatus(t *testing.T) {
	prompt := buildSentinelInvestigationPromptForSite(nil, "What hardware do the nodes have?", "site-123")
	for _, expected := range []string{"hardware", "get_device_status", "state.board", "capabilities"} {
		if !strings.Contains(strings.ToLower(prompt+sentinelAgentSystemPrompt), strings.ToLower(expected)) {
			t.Fatalf("hardware routing guidance missing %q", expected)
		}
	}
}

func TestNormalizeSentinelHardwareSummarizesBoardAndCapabilities(t *testing.T) {
	state := json.RawMessage(`{
		"board":{"model":"Netgear WNDR3800CH","system":"Atheros AR7161 rev 2","hostname":"wndr3800ch","release":{"version":"25.12.5","description":"OpenWrt 25.12.5 r33051"}},
		"system":{"memory":{"total":123633664,"free":63516672}},
		"capabilities":{"architecture":"mips_24kc","kernel":"6.6.110","ram_mb":128,"flash_mb":16,"radios":["radio0"]}
	}`)
	hardware := normalizeSentinelHardware("Netgear WNDR3800CH", state, nil)
	encoded, err := json.Marshal(hardware)
	if err != nil {
		t.Fatalf("marshal hardware summary: %v", err)
	}
	text := string(encoded)
	for _, expected := range []string{"Netgear WNDR3800CH", "Atheros AR7161 rev 2", "OpenWrt 25.12.5 r33051", "mips_24kc", "128"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("hardware summary missing %q: %s", expected, text)
		}
	}
}

func TestEncodeSentinelToolResultAcceptsNullableJSON(t *testing.T) {
	result := map[string]interface{}{
		"state":        json.RawMessage(""),
		"capabilities": json.RawMessage(""),
	}

	encoded := encodeSentinelToolResult(result)
	if !json.Valid([]byte(encoded)) {
		t.Fatalf("nullable JSON fields produced invalid tool result: %q", encoded)
	}
}

func TestExecuteSentinelToolNormalizesMissingCapabilities(t *testing.T) {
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

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id, name, model, status, last_seen_at, last_ip,
            state_json, capabilities, desired_generation, observed_generation,
            last_successful_generation FROM tenant_demo.devices WHERE site_id = $1 AND ` + sentinelDeviceMatchClause("", "id", 2))).
		WithArgs("site-123", "gw-1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "model", "status", "last_seen_at", "last_ip", "state_json", "capabilities",
			"desired_generation", "observed_generation", "last_successful_generation",
		}).AddRow("gw-1", "Gateway", "Model", "Adopted", time.Now(), "10.0.0.1", []byte(`{}`), nil, int64(1), int64(1), int64(1)))

	result, err := executeSentinelTool(SentinelToolCall{
		Name:      "get_device_status",
		Arguments: json.RawMessage(`{"schema":"tenant_demo","site_id":"site-123","device_id":"gw-1"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if encoded := encodeSentinelToolResult(result); !json.Valid([]byte(encoded)) {
		t.Fatalf("missing capabilities produced invalid evidence: %q", encoded)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestIsSentinelHardwareQueryRecognizesInventoryQuestions(t *testing.T) {
	for _, query := range []string{
		"¿Qué hardware tienen los nodos?",
		"que modelo son los AP",
		"Which CPU and firmware do the routers have?",
		"muéstrame la memoria y las radios",
	} {
		if !isSentinelHardwareQuery(query) {
			t.Errorf("hardware query was not recognized: %q", query)
		}
	}
	for _, query := range []string{
		"¿Cuántos clientes tenemos conectados?",
		"¿Qué incidentes están abiertos?",
		"¿Qué cambios recientes hubo?",
	} {
		if isSentinelHardwareQuery(query) {
			t.Errorf("non-hardware query was misclassified: %q", query)
		}
	}
}

func TestApproveSentinelProposalReturnsQueuedOperationIdentity(t *testing.T) {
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

	planHash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	plan := `{"operation_id":"operation-1","plan_hash":"` + planHash + `","config":"system","commands":[{"action":"set","config":"system","section":"@system[0]","option":"hostname","value":"lab-router"}],"auto_confirm":false}`
	boundPlan := `{"operation_id":"operation-1","plan_hash":"` + planHash + `","generation":42,"config":"system","commands":[{"action":"set","config":"system","section":"@system[0]","option":"hostname","value":"lab-router"}],"auto_confirm":false}`

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("UPDATE tenant_demo.sentinel_proposals AS proposal SET status = 'APPROVING'")).
		WithArgs("proposal-1").
		WillReturnRows(sqlmock.NewRows([]string{"device_id", "plan"}).AddRow("device-1", []byte(plan)))
	mock.ExpectQuery(regexp.QuoteMeta("UPDATE tenant_demo.devices")).
		WithArgs(sqlmock.AnyArg(), "device-1", "operation-1", int64(0)).
		WillReturnRows(sqlmock.NewRows([]string{"desired_generation", "pending_operation"}).AddRow(int64(42), []byte(boundPlan)))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE tenant_demo.sentinel_proposals SET status = 'APPROVED'")).
		WithArgs("operator", "proposal-1").
		WillReturnResult(sqlmock.NewResult(1, 1))

	mock.ExpectCommit()
	operation, err := ApproveSentinelProposal(t.Context(), "tenant_demo", "proposal-1", "operator")
	if err != nil {
		t.Fatal(err)
	}
	if operation.OperationID != "operation-1" || operation.PlanHash != planHash || operation.Generation != 42 {
		t.Fatalf("queued operation = %#v", operation)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSentinelEnvelopeRejectsMalformedTurns(t *testing.T) {
	for _, raw := range []string{
		"null", "{}", "[]", "texto libre",
		"prefijo {\"message\":\"aparentemente válido\"}",
		"{\"message\":\"ok\"}{\"message\":\"otro\"}",
		"{\"tool_calls\":[{\"name\":\"get_device_status\",\"arguments\":{}}]} texto",
		"{\"message\":\"sin cierre\"",
	} {
		if _, err := parseSentinelEnvelope(raw); err == nil {
			t.Errorf("accepted malformed turn %q", raw)
		}
	}
}

func TestSentinelEnvelopeAcceptsFencedFinalAnswer(t *testing.T) {
	turn, err := parseSentinelEnvelope("\n```json\n{\"message\":\"Telemetry is current.\"}\n```\n")
	if err != nil || turn.Message != "Telemetry is current." || len(turn.ToolCalls) != 0 {
		t.Fatalf("got %+v, %v", turn, err)
	}
}
