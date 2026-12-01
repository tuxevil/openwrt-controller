package services

import (
	"encoding/json"
	"testing"
)

func TestSelectSentinelNativeToolsByDomain(t *testing.T) {
	cases := []struct {
		name         string
		query        string
		caseItem     SentinelCase
		trusted      []string
		wantIncluded []string
		wantExcluded []string
		maxTools     int
	}{
		{
			name:         "wifi signal critical incident",
			query:        "Investigate SIGNAL_CRITICAL on uapmesh",
			caseItem:     SentinelCase{Source: "incident", Title: "SIGNAL_CRITICAL on 78:8a:20:2c:c1:12"},
			wantIncluded: []string{"get_device_status", "get_incidents", "get_rf_spectrum", "get_wifi_config_summary", "search_logs"},
			wantExcluded: []string{"get_adguard_querylog", "probe_tcp_port", "get_dhcp_leases"},
			maxTools:     10,
		},
		{
			name:         "spanish speed test probe",
			query:        "mide la velocidad al nodo uapmesh",
			caseItem:     SentinelCase{Source: "operator_chat", Title: "Operator session"},
			wantIncluded: []string{"get_device_status", "run_iperf3_test", "ping_host"},
			wantExcluded: []string{"get_adguard_querylog", "get_firewall_summary", "get_wifi_config_summary"},
			maxTools:     10,
		},
		{
			name:         "client troubleshooting by mac",
			query:        "por que se desconecta el cliente aa:bb:cc:dd:ee:ff",
			caseItem:     SentinelCase{Source: "operator_chat", Title: "Operator session"},
			wantIncluded: []string{"get_client_diagnostics", "get_site_clients", "search_logs", "lookup_mac_vendor"},
			wantExcluded: []string{"run_iperf3_test", "get_firewall_summary"},
			maxTools:     10,
		},
		{
			name:         "wan and starlink diagnostics",
			query:        "como esta el enlace de starlink y wireguard?",
			caseItem:     SentinelCase{Source: "operator_chat", Title: "Operator session"},
			wantIncluded: []string{"get_wan_health", "ping_host", "traceroute_host", "dns_lookup"},
			wantExcluded: []string{"get_wifi_config_summary", "get_dhcp_leases"},
			maxTools:     10,
		},
		{
			name:         "general network status report",
			query:        "dame un reporte del estado de la red",
			caseItem:     SentinelCase{Source: "operator_chat", Title: "Operator session"},
			wantIncluded: []string{"get_device_status", "get_incidents", "get_wan_health", "get_site_clients"},
			wantExcluded: []string{"run_iperf3_test", "traceroute_host"},
			maxTools:     10,
		},
		{
			name:         "trusted skill tool preserved",
			query:        "revisa estado de hardware",
			caseItem:     SentinelCase{Source: "operator_chat", Title: "Operator session"},
			trusted:      []string{"get_dhcp_leases"},
			wantIncluded: []string{"get_device_status", "get_dhcp_leases"},
			maxTools:     10,
		},
		{
			name:         "open fallback stays bounded",
			query:        "hola",
			caseItem:     SentinelCase{Source: "operator_chat", Title: "Operator session"},
			wantIncluded: []string{"get_device_status", "get_incidents", "get_site_clients", "get_wan_health"},
			maxTools:     10,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			selected := selectSentinelNativeTools(tc.query, tc.caseItem, tc.trusted)
			if len(selected) == 0 || len(selected) > tc.maxTools {
				t.Fatalf("selected count=%d (max %d): %v", len(selected), tc.maxTools, selected)
			}
			set := make(map[string]bool, len(selected))
			for _, name := range selected {
				if set[name] {
					t.Fatalf("duplicate routed tool %q in %v", name, selected)
				}
				set[name] = true
			}
			for _, want := range tc.wantIncluded {
				if !set[want] {
					t.Errorf("expected tool %q to be included in %v", want, selected)
				}
			}
			for _, avoid := range tc.wantExcluded {
				if set[avoid] {
					t.Errorf("expected tool %q to be excluded from %v", avoid, selected)
				}
			}
		})
	}
}

func TestSentinelToolRouterReducesCatalogPayloadByAtLeastHalf(t *testing.T) {
	fullBytes, err := json.Marshal(sentinelNativeCatalog())
	if err != nil {
		t.Fatal(err)
	}
	routed := selectSentinelNativeTools(
		"Investigate SIGNAL_CRITICAL on uapmesh",
		SentinelCase{Source: "incident", Title: "SIGNAL_CRITICAL on 78:8a:20:2c:c1:12"},
		nil,
	)
	routedBytes, err := json.Marshal(sentinelNativeCatalogForNames(routed, false))
	if err != nil {
		t.Fatal(err)
	}
	if len(routedBytes)*2 > len(fullBytes) {
		t.Fatalf("expected >=50%% reduction in tool schema payload: full=%d bytes routed=%d bytes (%v)", len(fullBytes), len(routedBytes), routed)
	}
}
