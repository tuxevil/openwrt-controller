package services

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSentinelOperationalCommandAllowlist(t *testing.T) {
	kick, err := sentinelOperationalCommand(sentinelOperationalActionRequest{Action: "kick_wifi_client", MAC: "aa:bb:cc:dd:ee:ff"})
	if err != nil || !strings.Contains(kick, "hostapd_cli") || !strings.Contains(kick, "deauthenticate aa:bb:cc:dd:ee:ff") {
		t.Fatalf("kick command = %q, err=%v", kick, err)
	}
	restart, err := sentinelOperationalCommand(sentinelOperationalActionRequest{Action: "restart_service", Service: "usteer"})
	if err != nil || restart != "/etc/init.d/usteer restart" {
		t.Fatalf("restart command = %q, err=%v", restart, err)
	}
	if _, err := sentinelOperationalCommand(sentinelOperationalActionRequest{Action: "restart_service", Service: "network"}); err == nil {
		t.Fatal("restart_service must reject non-allowlisted services")
	}
	if _, err := sentinelOperationalCommand(sentinelOperationalActionRequest{Action: "kick_wifi_client", MAC: "not-a-mac; rm -rf /"}); err == nil {
		t.Fatal("kick_wifi_client must reject malformed MAC")
	}
	if _, err := sentinelOperationalCommand(sentinelOperationalActionRequest{Action: "shell", MAC: "aa:bb:cc:dd:ee:ff"}); err == nil {
		t.Fatal("unknown operational actions must be rejected")
	}
}

func TestHandleSentinelOperationalActionToolCallRecordsTypedKind(t *testing.T) {
	compiled := SentinelCompiledContext{CaseID: "case-1", DeviceID: "ap-lab"}
	draft, resp, ok := handleSentinelOperationalActionToolCall("tenant_lab", compiled, json.RawMessage(`{
		"action": "restart_service",
		"device_id": "ap-lab",
		"summary": "Restart usteer for roaming",
		"service": "usteer"
	}`))
	if !ok || draft == nil || draft.Kind != "operational_action" || draft.OperationalAction != "restart_service" || draft.Service != "usteer" {
		t.Fatalf("unexpected operational draft: ok=%t draft=%+v resp=%s", ok, draft, resp)
	}
}
