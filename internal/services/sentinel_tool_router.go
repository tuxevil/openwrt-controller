package services

import "strings"

const sentinelMaxRoutedTools = 10

func isSentinelGeneralReportQuery(normalized string) bool {
	for _, phrase := range []string{
		"estado de la red", "estado general", "como esta todo", "como esta la red",
		"reporte de red", "reporte de la red", "resumen de la red", "resumen de red",
		"salud de la red", "diagnostico general", "chequeo general",
		"network status", "network report", "health report", "health summary",
		"overall status", "how is everything", "how is the network", "status report",
	} {
		if strings.Contains(normalized, phrase) {
			return true
		}
	}
	return false
}

func sentinelNormalizedContainsAnyTerm(normalized string, terms []string) bool {
	for _, term := range terms {
		if sentinelQueryContainsTerm(normalized, term) {
			return true
		}
	}
	return false
}

func sentinelNormalizedContainsAnyPhrase(normalized string, phrases []string) bool {
	for _, phrase := range phrases {
		if strings.Contains(normalized, phrase) {
			return true
		}
	}
	return false
}

// selectSentinelNativeTools routes a bounded, domain-focused subset of read-only
// Sentinel tools for native function calling so small local models (4B-12B) do
// not have to attend over all 23 schemas on every turn.
func selectSentinelNativeTools(query string, item SentinelCase, trustedSkillTools []string) []string {
	normalized := normalizeSentinelQuery(strings.Join([]string{query, item.Source, item.Title}, " "))
	targetRef := extractSentinelClientRefFromQuery(query)

	selected := make([]string, 0, sentinelMaxRoutedTools)
	seen := make(map[string]bool, sentinelMaxRoutedTools)
	add := func(names ...string) {
		for _, name := range names {
			if len(selected) >= sentinelMaxRoutedTools {
				return
			}
			if seen[name] {
				continue
			}
			desc, ok := sentinelToolRegistry.Descriptor(name)
			if !ok || desc.SideEffectClass != SentinelToolSideEffectNone {
				continue
			}
			seen[name] = true
			selected = append(selected, name)
		}
	}

	// Core baseline always available for device inventory and active incidents.
	add("get_device_status", "get_incidents", "recall_similar_cases")

	// Trusted skills bound to this Case get priority before domain defaults.
	for _, name := range trustedSkillTools {
		add(name)
	}

	matchedDomain := false

	// 1. Active probes (ping, traceroute, DNS lookup, TCP port, iperf3, OUI).
	if isSentinelActiveProbeQuery(normalized) {
		matchedDomain = true
		add("run_iperf3_test", "ping_host", "dns_lookup", "probe_tcp_port", "traceroute_host", "lookup_mac_vendor", "summarize_packet_capture")
	}

	// 2. Client / LAN / DHCP troubleshooting.
	if targetRef != "" || sentinelNormalizedContainsAnyTerm(normalized, []string{
		"client", "clients", "cliente", "clientes", "station", "stations", "endpoint", "endpoints",
		"mac", "dhcp", "lease", "leases", "vendor", "fabricante", "oui", "desconocido", "unknown",
		"conectar", "conectarse", "connect", "connecting", "desconecta", "desconectado", "disconnect", "disconnected",
		"handshake", "eapol", "asociar", "associate",
	}) {
		matchedDomain = true
		add("get_client_diagnostics", "get_client_timeline", "get_site_clients", "search_logs", "lookup_mac_vendor", "get_dhcp_leases")
	}

	// 3. Wi-Fi / RF / Roaming.
	if isSentinelWiFiConfigQuery(normalized) || sentinelRoamingQuery(normalized) || sentinelNormalizedContainsAnyPhrase(normalized, []string{"wi fi"}) || sentinelNormalizedContainsAnyTerm(normalized, []string{
		"wifi", "wireless", "inalambric", "inalambrica", "inalambrico", "radio", "radios",
		"canal", "canales", "channel", "channels", "snr", "ruido", "noise", "espectro", "spectrum",
		"senal", "signal", "signal_critical", "usteer", "hostapd", "ap", "aps", "802", "ssid",
	}) {
		matchedDomain = true
		add("get_rf_spectrum", "get_wifi_config_summary", "get_wifi_survey_summary", "search_logs", "get_site_clients")
	}

	// 4. WAN / Starlink / WireGuard / Connectivity.
	if sentinelNormalizedContainsAnyTerm(normalized, []string{
		"wan", "starlink", "wireguard", "tailscale", "sqm", "cake", "vpn", "mwan3", "tunel", "tunnel", "vps",
		"internet", "gateway", "latencia", "latency", "packet", "loss", "perdida",
		"corte", "cortes", "caido", "offline", "online", "conectividad", "conexion", "connectivity",
	}) {
		matchedDomain = true
		add("get_wan_health", "query_telemetry_history", "summarize_telemetry_anomalies", "ping_host", "traceroute_host", "dns_lookup")
	}

	// 5. DNS / AdGuardHome.
	if sentinelNormalizedContainsAnyTerm(normalized, []string{
		"adguard", "adguardhome", "dns", "querylog", "dominio", "dominios", "domain", "domains",
		"bloqueo", "bloqueos", "bloqueado", "bloqueados", "bloqueando", "blocked", "filtro", "filtros", "sinkhole",
	}) {
		matchedDomain = true
		add("dns_lookup")
		if isSentinelAdGuardConfigured() {
			add("get_adguard_stats", "get_adguard_querylog")
		}
	}

	// 6. Security / Firewall / Flows / Brute force.
	if sentinelNormalizedContainsAnyTerm(normalized, []string{
		"firewall", "puerto", "puertos", "port", "ports", "expuesto", "expuestos", "nat", "portforward", "forward", "redir",
		"threat", "shield", "seguridad", "security", "brute", "brute_force", "force", "auth", "authentication",
		"login", "ataque", "attack", "intrusion", "sospechoso", "sospechosos", "suspicious", "flow", "flows", "flujo", "flujos", "conntrack",
	}) {
		matchedDomain = true
		add("get_firewall_summary", "get_flow_summary", "search_logs", "probe_tcp_port")
	}

	// 7. Bandwidth / Throughput / Speed / Performance.
	if sentinelNormalizedContainsAnyTerm(normalized, []string{
		"bandwidth", "consumo", "throughput", "talker", "talkers", "sniper", "shaping", "limitacion",
		"velocidad", "speed", "speedtest", "lento", "lenta", "slow", "rendimiento", "performance", "iperf", "iperf3",
	}) || sentinelNormalizedContainsAnyPhrase(normalized, []string{"ancho de banda"}) {
		matchedDomain = true
		add("get_bandwidth_stats", "get_flow_summary", "run_iperf3_test", "ping_host")
	}

	// 8. General network status / health summary.
	if isSentinelGeneralReportQuery(normalized) {
		matchedDomain = true
		add("get_wan_health", "get_site_clients", "get_bandwidth_stats", "get_rf_spectrum", "get_firewall_summary")
		if isSentinelAdGuardConfigured() {
			add("get_adguard_stats")
		}
	}

	// 9. Topology / Hardware / Recent changes / Notes.
	if isSentinelHardwareQuery(normalized) || sentinelNormalizedContainsAnyTerm(normalized, []string{
		"topology", "topologia", "nodo", "nodos", "node", "nodes",
		"change", "changes", "cambio", "cambios", "rollout", "rollouts", "drift",
		"generation", "generations", "generacion", "generaciones", "despliegue", "despliegues",
		"nota", "notas", "note", "notes", "cpu_overload", "overload", "historia", "historico", "history", "ayer", "anoche",
	}) {
		matchedDomain = true
		add("get_topology", "get_topology_path", "get_recent_changes", "get_device_drift", "get_config_backup_diff", "query_telemetry_history", "get_notes", "search_logs")
	}

	// 10. External A2A agent delegation (only when operator configured peers).
	if isSentinelA2AClientConfigured() && sentinelNormalizedContainsAnyTerm(normalized, []string{
		"a2a", "agente", "agentes", "agent", "agents", "openclaw", "hermes", "delegar", "delega", "delegate", "consulta", "preguntale", "ask",
	}) {
		matchedDomain = true
		add("delegate_to_agent")
	}

	// Balanced fallback when no specialized domain matched.
	if !matchedDomain {
		add("get_site_clients", "get_wan_health", "get_bandwidth_stats", "get_rf_spectrum", "get_firewall_summary", "search_logs", "get_topology")
	}

	return selected
}
