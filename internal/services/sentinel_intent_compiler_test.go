package services

import (
	"strings"
	"testing"
)

func TestCompileSentinelNetworkIntentWiFiChannel(t *testing.T) {
	draft, preview, err := compileSentinelNetworkIntent("ap-lab", "Change channel", "wifi.channel.set", map[string]string{
		"section": "radio0", "channel": "44",
	})
	if err != nil {
		t.Fatal(err)
	}
	if draft.Config != "wireless" || len(draft.Commands) != 1 || draft.Commands[0].Option != "channel" || draft.Commands[0].Value != "44" {
		t.Fatalf("unexpected draft: %+v", draft)
	}
	if !strings.Contains(preview, "channel") || !strings.Contains(preview, "44") {
		t.Fatalf("unexpected preview: %q", preview)
	}
}

func TestCompileSentinelNetworkIntentRejectsInvalidValues(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		params map[string]string
	}{
		{"wifi.channel.set", map[string]string{"section": "radio0", "channel": "999"}},
		{"wifi.tx_power.set", map[string]string{"section": "radio0", "txpower": "-1"}},
		{"system.hostname.set", map[string]string{"value": "bad host;"}},
		{"sqm.download.set", map[string]string{"value": "10"}},
		{"network.ip.set", map[string]string{"value": "192.168.99.1"}},
	} {
		if _, _, err := compileSentinelNetworkIntent("ap-lab", "x", tc.kind, tc.params); err == nil {
			t.Fatalf("expected rejection for %s %v", tc.kind, tc.params)
		}
	}
}
