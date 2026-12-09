package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"openwrt-controller/internal/database"
)

func TestSentinelNotificationPolicyRequiresAttention(t *testing.T) {
	if !sentinelNotificationShouldNotify("CRITICAL", "incident_created") {
		t.Fatal("CRITICAL incident should notify")
	}
	if !sentinelNotificationShouldNotify("HIGH", "proposal_pending") {
		t.Fatal("HIGH proposal should notify")
	}
	if sentinelNotificationShouldNotify("WARNING", "incident_created") {
		t.Fatal("WARNING incident should not immediately notify")
	}
	if sentinelNotificationShouldNotify("INFO", "investigation_failed") {
		t.Fatal("INFO investigation failure should not immediately notify")
	}
	if !sentinelNotificationShouldNotify("REGRESSION", "post_change_verification") {
		t.Fatal("post-change REGRESSION should notify")
	}
}

func TestQueueSentinelNotificationDeduplicatesRecentEvent(t *testing.T) {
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

	mock.ExpectQuery(regexp.QuoteMeta("SELECT id::text FROM tenant_demo.sentinel_notifications WHERE dedupe_key = $1 AND created_at > CURRENT_TIMESTAMP - INTERVAL '1 hour' ORDER BY created_at DESC LIMIT 1")).
		WithArgs("incident:uapmesh:NODE_DOWN").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("existing-id"))

	item, created, err := QueueSentinelNotification("tenant_demo", SentinelNotificationInput{
		Event:     "incident_created",
		Severity:  "CRITICAL",
		Priority:  "high",
		Title:     "NODE_DOWN en uapmesh",
		Body:      "Incidente crítico abierto",
		DeviceID:  "78:8a:20:2c:c1:12",
		DedupeKey: "incident:uapmesh:NODE_DOWN",
	})
	if err != nil || created || item.ID != "existing-id" {
		t.Fatalf("expected deduped notification, got item=%+v created=%t err=%v", item, created, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDeliverSentinelNotificationToHomeAssistantWebhook(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode HA payload: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	t.Setenv("SENTINEL_HA_WEBHOOK_URL", server.URL+"/api/webhook/sentinel_alert")
	t.Setenv("HOMEASSISTANT_URL", "")
	t.Setenv("HOMEASSISTANT_TOKEN", "")

	err := deliverSentinelNotificationToHomeAssistant(context.Background(), SentinelNotification{
		ID:        "notif-1",
		Event:     "incident_created",
		Severity:  "CRITICAL",
		Priority:  "high",
		Title:     "NODE_DOWN en uapmesh",
		Body:      "Incidente crítico abierto",
		CaseID:    "case-1",
		DeviceID:  "78:8a:20:2c:c1:12",
	})
	if err != nil {
		t.Fatalf("HA webhook delivery failed: %v", err)
	}
	if gotPath != "/api/webhook/sentinel_alert" {
		t.Fatalf("HA path = %q", gotPath)
	}
	if gotBody["title"] != "NODE_DOWN en uapmesh" || gotBody["severity"] != "CRITICAL" || gotBody["case_id"] != "case-1" {
		t.Fatalf("unexpected HA payload: %#v", gotBody)
	}
	if strings.Contains(gotBody["message"].(string), "<script>") {
		t.Fatalf("HA payload should not contain raw markup: %#v", gotBody)
	}
}
