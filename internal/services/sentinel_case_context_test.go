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

func TestSentinelContextToolPlanIsDomainBounded(t *testing.T) {
	tests := []struct {
		name  string
		query string
		item  SentinelCase
		want  []string
	}{
		{
			name:  "hardware",
			query: "What hardware and firmware does this router have?",
			item:  SentinelCase{},
			want:  []string{"get_device_status"},
		},
		{
			name:  "clients",
			query: "How many clients are connected?",
			item:  SentinelCase{},
			want:  []string{"get_site_clients"},
		},
		{
			name:  "connectivity",
			query: "Why is WAN connectivity offline?",
			item:  SentinelCase{},
			want:  []string{"get_device_status", "get_incidents", "get_recent_changes"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sentinelContextToolPlan(tt.query, tt.item)
			if len(got) != len(tt.want) {
				t.Fatalf("tool plan = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("tool plan = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestSentinelCaseScopeInjectionOverridesModelScope(t *testing.T) {
	call := SentinelToolCall{
		Name:      "get_device_status",
		Arguments: json.RawMessage(`{"site_id":"site-other","device_id":"device-other","limit":5}`),
	}
	compiled := SentinelCompiledContext{SiteID: "site-case", DeviceID: "device-case"}
	args := sentinelToolArgumentsForCaseCall(call, "tenant_demo", compiled)
	var decoded map[string]interface{}
	if err := json.Unmarshal(args, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["schema"] != "tenant_demo" || decoded["site_id"] != "site-case" || decoded["device_id"] != "device-case" {
		t.Fatalf("Case scope was not enforced: %#v", decoded)
	}
}

func TestSentinelCaseProposalCannotEscapeDeviceScope(t *testing.T) {
	compiled := SentinelCompiledContext{DeviceID: "gw-1"}
	proposal := &SentinelProposalDraft{DeviceID: "ap-2"}
	if err := sentinelCaseAllowsProposal("tenant_demo", compiled, proposal); err == nil {
		t.Fatal("proposal outside Case device scope should be rejected")
	}
}

func TestDecodeSentinelCaseEvidenceLedgerPreservesLegacyEvidence(t *testing.T) {
	legacy := json.RawMessage(`{"source_ip":"192.0.2.4","message":"bad password"}`)
	ledger := decodeSentinelCaseEvidenceLedger(legacy)
	if ledger.Version != sentinelCaseEvidenceLedgerVersion || len(ledger.Runs) != 0 {
		t.Fatalf("unexpected ledger: %#v", ledger)
	}
	if string(ledger.Origin) != string(legacy) {
		t.Fatalf("legacy origin = %s, want %s", ledger.Origin, legacy)
	}
}

func TestCompileSentinelCaseContextLabelsDynamicData(t *testing.T) {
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

	now := time.Now()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id::text, fingerprint, source, COALESCE(site_id::text,''),
        COALESCE(device_id,''), severity, status, title, summary, evidence, created_at, updated_at, resolved_at
        FROM tenant_demo.sentinel_cases WHERE id = $1`)).
		WithArgs("case-1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "fingerprint", "source", "site_id", "device_id", "severity", "status", "title", "summary", "evidence", "created_at", "updated_at", "resolved_at",
		}).AddRow("case-1", "operator_chat:conv-1", "operator_chat", "site-1", "", "INFO", "OPEN", "General review", "previous model summary", []byte(`{"version":1,"runs":[]}`), now, now, nil))

	compiled, prefetched, err := CompileSentinelCaseContext(t.Context(), "tenant_demo", "case-1", []SentinelStoredMessage{
		{Role: "user", Content: "the WAN seems slow"},
		{Role: "assistant", Content: "maybe DNS is failing"},
	}, "summarize this case", NewSentinelToolBudget())
	if err != nil {
		t.Fatal(err)
	}
	if len(prefetched) != 0 {
		t.Fatalf("unexpected prefetch for generic summary: %#v", prefetched)
	}

	seenScope, seenOperator, seenAssistant, seenDescription := false, false, false, false
	for _, item := range compiled.Items {
		switch item.Kind {
		case "case_scope":
			seenScope = item.TrustClass == SentinelContextAuthoritativeState
		case "case_description":
			seenDescription = item.TrustClass == SentinelContextUntrustedObservation
		case "conversation_message":
			var payload map[string]string
			_ = json.Unmarshal(item.Data, &payload)
			if payload["role"] == "user" {
				seenOperator = item.TrustClass == SentinelContextOperatorAssertion
			}
			if payload["role"] == "assistant" {
				seenAssistant = item.TrustClass == SentinelContextUntrustedObservation
			}
		}
	}
	if !seenScope || !seenDescription || !seenOperator || !seenAssistant {
		t.Fatalf("trust labels incomplete: scope=%v description=%v operator=%v assistant=%v", seenScope, seenDescription, seenOperator, seenAssistant)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPersistSentinelCaseEvidenceAppendsStableReferences(t *testing.T) {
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

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT evidence FROM tenant_demo.sentinel_cases WHERE id = $1 FOR UPDATE")).
		WithArgs("case-1").
		WillReturnRows(sqlmock.NewRows([]string{"evidence"}).AddRow([]byte(`{"version":1,"runs":[]}`)))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE tenant_demo.sentinel_cases SET evidence = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2")).
		WithArgs(sqlmock.AnyArg(), "case-1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	refs, err := PersistSentinelCaseEvidence("tenant_demo", "case-1", "run-1", "operator_chat", []SentinelEvidence{
		{Tool: "get_device_status", Args: json.RawMessage(`{"device_id":"gw-1"}`), Result: json.RawMessage(`[{"id":"gw-1"}]`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID == "" || refs[0].TrustClass != SentinelContextMeasurement {
		t.Fatalf("unexpected evidence refs: %#v", refs)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSentinelRunViewSurfacesCaseAttachment(t *testing.T) {
	run := SentinelRun{ID: "run-1", Evidence: json.RawMessage(`{"case_id":"case-1","evidence_refs":[]}`)}
	view := SentinelRunViewFor(run)
	if view.ID != "run-1" || view.CaseID != "case-1" {
		t.Fatalf("run view = %#v", view)
	}
}

func TestIsSentinelActiveProbeQueryNaturalLanguage(t *testing.T) {
	yes := []string{
		"mide la velocidad al nodo uapmesh",
		"haz una prueba de velocidad hacia mr8300",
		"corre speedtest contra wndr3800",
		"haz un benchmark de velocidad a uapmesh",
		"probar puerto 443 en 10.128.128.1",
		"verifica si el puerto 4000 en 10.128.128.1 esta abierto",
		"is port 443 open on 10.128.128.1",
		"resolver dns de cloudflare.com",
		"ping a 1.1.1.1",
		"traceroute a 8.8.8.8",
	}
	for _, q := range yes {
		if !isSentinelActiveProbeQuery(normalizeSentinelQuery(q)) {
			t.Errorf("expected active probe trigger for %q", q)
		}
	}
	no := []string{
		"como esta el wifi hoy?",
		"cual es el cliente con mayor consumo?",
		"dame un reporte del estado de la red",
		"cual es la velocidad contratada del plan?",
		"que puertos tenemos expuestos o redirigidos en el firewall?",
	}
	for _, q := range no {
		if isSentinelActiveProbeQuery(normalizeSentinelQuery(q)) {
			t.Errorf("did not expect active probe trigger for %q", q)
		}
	}
}

func TestSentinelContextToolPlanGeneralReportPrefetch(t *testing.T) {
	for _, q := range []string{"dame un reporte del estado de la red", "como esta todo?", "network health report"} {
		plan := sentinelContextToolPlan(q, SentinelCase{Source: "operator_chat", Title: "Operator session"})
		if len(plan) != 4 {
			t.Fatalf("query %q: expected 4 prefetched tools, got %v", q, plan)
		}
		got := map[string]bool{}
		for _, tool := range plan {
			got[tool] = true
		}
		for _, want := range []string{"get_device_status", "get_site_clients", "get_wan_health", "get_incidents"} {
			if !got[want] {
				t.Errorf("query %q: expected %q in prefetch plan %v", q, want, plan)
			}
		}
	}
}

func TestSentinelShouldNudgeForEvidence(t *testing.T) {
	if ok, _ := sentinelShouldNudgeForEvidence("mide la velocidad al nodo uapmesh", 1, 0, false, "La velocidad estimada es alta."); !ok {
		t.Fatal("expected active probe nudge when model called 0 tools")
	}
	if ok, _ := sentinelShouldNudgeForEvidence("mide la velocidad al nodo uapmesh", 1, 0, false, "No puedo ejecutar esa acción."); ok {
		t.Fatal("must not nudge on explicit refusal")
	}
	if ok, _ := sentinelShouldNudgeForEvidence("revisa el estado de la red", 0, 0, false, "Todo está bien verificado."); !ok {
		t.Fatal("expected diagnostic nudge when evidenceCount==0 and modelToolCalls==0")
	}
	if ok, _ := sentinelShouldNudgeForEvidence("hola", 0, 0, false, "Hola, ¿en qué te ayudo?"); ok {
		t.Fatal("must not nudge on casual greeting")
	}
}

func TestSentinelResponseLanguageInstructionAutomatedCaseRespectsDefaultSpanish(t *testing.T) {
	t.Setenv("SENTINEL_DEFAULT_LANGUAGE", "es")
	autoCase := SentinelCase{Source: "incident", Title: "SIGNAL_CRITICAL on 78:8a:20:2c:c1:12"}
	gotAuto := sentinelResponseLanguageInstructionForCase(autoCase, "Investigate CRITICAL incident SIGNAL_CRITICAL on device 78:8a:20:2c:c1:12. What is the root cause?")
	if gotAuto != sentinelSpanishDirective {
		t.Fatalf("expected Spanish directive for automated case when SENTINEL_DEFAULT_LANGUAGE=es, got %q", gotAuto)
	}

	chatCase := SentinelCase{Source: "operator_chat", Title: "Operator session"}
	gotChatEN := sentinelResponseLanguageInstructionForCase(chatCase, "Why are wireless clients disconnecting from the network?")
	if gotChatEN == sentinelSpanishDirective {
		t.Fatalf("expected English operator chat to follow operator language, got Spanish directive")
	}
}

func TestRecoverStaleSentinelRunsMarksOldRunsFailed(t *testing.T) {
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

	mock.ExpectExec(`UPDATE tenant_demo\.sentinel_runs\s+SET status = 'FAILED'`).
		WillReturnResult(sqlmock.NewResult(0, 4))

	n, err := RecoverStaleSentinelRuns("tenant_demo")
	if err != nil || n != 4 {
		t.Fatalf("RecoverStaleSentinelRuns = %d, %v", n, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSentinelWiFiConfigQueryHandlesHyphenatedWiFiAnd80211(t *testing.T) {
	q := "revisa la configuracion Wi-Fi (canales, 802.11r/k/v) y si hay algun radio con mal SNR o muchos retries"
	if !isSentinelWiFiConfigQuery(normalizeSentinelQuery(q)) {
		t.Fatalf("expected hyphenated Wi-Fi query to match isSentinelWiFiConfigQuery")
	}
	plan := sentinelContextToolPlan(q, SentinelCase{Source: "operator_chat", Title: "Operator session"})
	hasWiFi, hasRF := false, false
	for _, tool := range plan {
		if tool == "get_wifi_config_summary" {
			hasWiFi = true
		}
		if tool == "get_rf_spectrum" {
			hasRF = true
		}
	}
	if !hasWiFi || !hasRF {
		t.Fatalf("expected both get_wifi_config_summary and get_rf_spectrum in plan %v", plan)
	}
}

func TestSentinelDeviceMatchClauseSupportsHostnameMACAndIP(t *testing.T) {
	clause := sentinelDeviceMatchClause("d", "l.device_id", 2)
	for _, want := range []string{"LOWER(l.device_id) = LOWER($2)", "LOWER(COALESCE(d.name, '')) = LOWER($2)", "d.state_json->'board'->>'hostname'", "d.last_ip = $2"} {
		if !strings.Contains(clause, want) {
			t.Fatalf("device match clause missing %q: %s", want, clause)
		}
	}
}

func TestSentinelShouldNudgeForProposal(t *testing.T) {
	if ok, _ := sentinelShouldNudgeForProposal("propon un cambio de configuracion usando propose_config_change", true, false, false, "Se ha registrado un borrador."); !ok {
		t.Fatal("expected proposal nudge when operator asked for proposal and model narrated without calling propose_config_change")
	}
	if ok, _ := sentinelShouldNudgeForProposal("propon un cambio en network", true, false, false, "No puedo proponer cambios en el namespace network."); ok {
		t.Fatal("must not nudge when model explicitly refused a blocked change")
	}
	if ok, _ := sentinelShouldNudgeForProposal("propon un cambio", true, true, false, "Borrador registrado."); ok {
		t.Fatal("must not nudge when proposal was already recorded")
	}
}

func TestSentinelContextToolPlanRolloutsPluralAndSpanish(t *testing.T) {
	plan := sentinelContextToolPlan("muestrame la topologia del sitio y el estado de los ultimos rollouts o generaciones de cada nodo", SentinelCase{Source: "operator_chat", Title: "Operator session"})
	hasTopo, hasChanges := false, false
	for _, tool := range plan {
		if tool == "get_topology" {
			hasTopo = true
		}
		if tool == "get_recent_changes" {
			hasChanges = true
		}
	}
	if !hasTopo || !hasChanges {
		t.Fatalf("expected both get_topology and get_recent_changes in plan %v", plan)
	}
}
