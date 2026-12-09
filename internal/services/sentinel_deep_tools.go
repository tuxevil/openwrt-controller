package services

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"openwrt-controller/internal/database"
	"openwrt-controller/internal/orchestrator"
)

var sentinelPacketIPRe = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
var sentinelPacketIfaceRe = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,15}$`)

func parsePacketSummaryOutput(text string) map[string]interface{} {
	lines := strings.Split(text, "\n")
	talkers := map[string]int{}
	packets := 0
	dns := 0
	resets := 0
	for _, line := range lines {
		if !strings.Contains(line, " IP ") && !strings.Contains(line, " IP6 ") {
			continue
		}
		packets++
		ips := sentinelPacketIPRe.FindAllString(line, 2)
		if len(ips) >= 2 {
			talkers[ips[0]+" -> "+ips[1]]++
		} else if len(ips) == 1 {
			talkers[ips[0]]++
		}
		if strings.Contains(line, ".53:") || strings.Contains(line, " port 53") {
			dns++
		}
		if strings.Contains(line, "[R.]") || strings.Contains(line, "Flags [R]") || strings.Contains(line, " reset ") {
			resets++
		}
	}
	type pair struct {
		Key   string `json:"flow"`
		Count int    `json:"packets"`
	}
	top := make([]pair, 0, len(talkers))
	for k, v := range talkers {
		top = append(top, pair{k, v})
	}
	sort.Slice(top, func(i, j int) bool { return top[i].Count > top[j].Count })
	if len(top) > 10 {
		top = top[:10]
	}
	return map[string]interface{}{
		"packet_count": packets, "dns_packets": dns, "tcp_resets": resets, "top_flows": top,
	}
}

func changedBackupPaths(a, b map[string][]byte) []string {
	changed := []string{}
	for path, av := range a {
		bv, ok := b[path]
		ah := sha256.Sum256(av)
		if !ok {
			changed = append(changed, path)
			continue
		}
		bh := sha256.Sum256(bv)
		if ah != bh {
			changed = append(changed, path)
		}
	}
	for path := range b {
		if _, ok := a[path]; !ok {
			changed = append(changed, path)
		}
	}
	sort.Strings(changed)
	return changed
}

func decodeBackupTarGZ(content []byte) (map[string][]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(content))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	files := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, 1<<20))
		if err != nil {
			return nil, err
		}
		files[hdr.Name] = data
	}
	return files, nil
}

type sentinelTelemetrySeriesStats struct {
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
	Avg    float64 `json:"avg"`
	Latest float64 `json:"latest"`
	Count  int     `json:"count"`
}

func summarizeTelemetryAnomalies(series map[string]sentinelTelemetrySeriesStats) []map[string]interface{} {
	out := []map[string]interface{}{}
	for key, st := range series {
		if st.Count < 3 || st.Avg == 0 {
			continue
		}
		kind := ""
		switch {
		case st.Latest > st.Avg*1.5 && st.Latest > st.Max*0.999:
			kind = "spike"
		case st.Latest < st.Avg*0.5:
			kind = "drop"
		}
		if kind == "" {
			continue
		}
		out = append(out, map[string]interface{}{
			"series": key, "kind": kind, "latest": st.Latest, "avg": st.Avg, "min": st.Min, "max": st.Max, "count": st.Count,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["series"].(string) < out[j]["series"].(string) })
	return out
}

func sentinelGetClientTimelineTool(ctx context.Context, invocation sentinelToolInvocation) (interface{}, error) {
	clientRef := strings.TrimSpace(stringField(invocation.Args, "client"))
	if clientRef == "" {
		return nil, fmt.Errorf("client (MAC, IP, or hostname) is required")
	}
	limit := invocation.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	res, err := sentinelSearchLogsTool(ctx, sentinelToolInvocation{
		Schema: invocation.Schema,
		Args:   map[string]interface{}{"query": clientRef, "limit": float64(limit)},
		Limit:  limit,
	})
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"client": clientRef,
		"events": res,
		"note":   "Timeline built from recent device logs matching the client reference; corroborate with get_client_diagnostics.",
	}, nil
}

func sentinelSummarizeTelemetryAnomaliesTool(ctx context.Context, invocation sentinelToolInvocation) (interface{}, error) {
	history, err := sentinelQueryTelemetryHistoryTool(ctx, invocation)
	if err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(history)
	var decoded struct {
		Available   bool                                    `json:"available"`
		Measurement string                                  `json:"measurement"`
		Range       string                                  `json:"range"`
		Series      map[string]sentinelTelemetrySeriesStats `json:"series"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"available":   decoded.Available,
		"measurement": decoded.Measurement,
		"range":       decoded.Range,
		"anomalies":   summarizeTelemetryAnomalies(decoded.Series),
		"series_keys": func() []string {
			keys := make([]string, 0, len(decoded.Series))
			for k := range decoded.Series {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			return keys
		}(),
	}, nil
}

func sentinelGetTopologyPathTool(ctx context.Context, invocation sentinelToolInvocation) (interface{}, error) {
	siteID, _ := invocation.Args["site_id"].(string)
	clientRef := strings.TrimSpace(stringField(invocation.Args, "client"))
	devices, lookup, err := loadSentinelSiteDevices(ctx, invocation.Schema, siteID)
	if err != nil {
		return nil, err
	}
	var gateway *sentinelSiteDeviceRow
	for i := range devices {
		if strings.EqualFold(devices[i].DeviceRole, "Gateway") {
			gateway = &devices[i]
			break
		}
	}
	hops := []map[string]interface{}{}
	if clientRef != "" {
		uplink := ""
		if isMACLike(clientRef) {
			if dir, derr := database.LoadNetworkIdentityDirectory(invocation.Schema, siteID); derr == nil {
				if identity, found := database.ResolveNetworkIdentity(dir, database.NormalizeMAC(clientRef)); found {
					uplink = identity.UplinkLabel
				}
			}
		}
		hops = append(hops, map[string]interface{}{"hop": "client", "client": clientRef, "uplink": uplink})
	}
	for _, dev := range devices {
		devName := database.DeviceDisplayName(dev.ID, &dev.Name, dev.State, lookup)
		hops = append(hops, map[string]interface{}{
			"hop": "node", "device_id": dev.ID, "name": devName, "role": dev.DeviceRole, "last_ip": dev.LastIP,
		})
	}
	res := map[string]interface{}{"site_id": siteID, "hops": hops}
	if gateway != nil {
		res["gateway"] = map[string]interface{}{"device_id": gateway.ID, "last_ip": gateway.LastIP}
		res["starlink_live"] = queryStarlinkHealthLive(ctx, siteID)
	}
	return res, nil
}

func isMACLike(s string) bool { return sentinelQueryMACPattern.MatchString(strings.TrimSpace(s)) }

func sentinelSummarizePacketCaptureTool(ctx context.Context, invocation sentinelToolInvocation) (interface{}, error) {
	siteID, _ := invocation.Args["site_id"].(string)
	deviceRef, _ := invocation.Args["device_id"].(string)
	iface := stringField(invocation.Args, "interface")
	if iface == "" {
		iface = "br-lan"
	}
	if !sentinelPacketIfaceRe.MatchString(iface) {
		return nil, fmt.Errorf("invalid interface name")
	}
	dev, err := resolveSentinelManagedDevice(ctx, invocation.Schema, siteID, deviceRef)
	if err != nil {
		return nil, err
	}
	count := 200
	if raw, ok := invocation.Args["packet_count"].(float64); ok && raw >= 1 && raw <= 1000 {
		count = int(raw)
	}
	cmd := fmt.Sprintf("timeout 8 tcpdump -i %s -n -c %d 2>/dev/null || tcpdump -i %s -n -c %d 2>/dev/null || true", iface, count, iface, count)
	out, err := orchestrator.ExecuteCommandWithOutput(invocation.Schema, dev.ID, cmd)
	summary := parsePacketSummaryOutput(out)
	summary["device_id"] = dev.ID
	summary["interface"] = iface
	if err != nil {
		summary["error"] = err.Error()
	}
	return summary, nil
}

func sentinelGetConfigBackupDiffTool(ctx context.Context, invocation sentinelToolInvocation) (interface{}, error) {
	siteID, _ := invocation.Args["site_id"].(string)
	deviceRef, _ := invocation.Args["device_id"].(string)
	dev, err := resolveSentinelManagedDevice(ctx, invocation.Schema, siteID, deviceRef)
	if err != nil {
		return nil, err
	}
	idA := strings.TrimSpace(stringField(invocation.Args, "backup_a_id"))
	idB := strings.TrimSpace(stringField(invocation.Args, "backup_b_id"))

	loadOne := func(id string) ([]byte, string, string, error) {
		var content []byte
		var checksum string
		var created string
		// #nosec G201 -- invocation.Schema is validated by SafeSchemaIdent in Execute.
		err := database.DB.QueryRowContext(ctx, fmt.Sprintf(`SELECT content, checksum, created_at::text FROM %s.backups WHERE id = $1 AND device_id = $2`, invocation.Schema), id, dev.ID).
			Scan(&content, &checksum, &created)
		return content, checksum, created, err
	}
	if idA == "" || idB == "" {
		// #nosec G201 -- invocation.Schema is validated by SafeSchemaIdent in Execute.
		rows, err := database.DB.QueryContext(ctx, fmt.Sprintf(`SELECT id::text FROM %s.backups WHERE device_id = $1 ORDER BY created_at DESC LIMIT 2`, invocation.Schema), dev.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		ids := []string{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err == nil {
				ids = append(ids, id)
			}
		}
		if len(ids) < 2 {
			return map[string]interface{}{"device_id": dev.ID, "available": false, "reason": "fewer than two backups exist for this device"}, nil
		}
		if idB == "" {
			idB = ids[0]
		}
		if idA == "" {
			idA = ids[1]
		}
	}
	contentA, sumA, createdA, err := loadOne(idA)
	if err != nil {
		return nil, err
	}
	contentB, sumB, createdB, err := loadOne(idB)
	if err != nil {
		return nil, err
	}
	filesA, err := decodeBackupTarGZ(contentA)
	if err != nil {
		return nil, fmt.Errorf("backup A is not a tar.gz sysupgrade archive: %w", err)
	}
	filesB, err := decodeBackupTarGZ(contentB)
	if err != nil {
		return nil, fmt.Errorf("backup B is not a tar.gz sysupgrade archive: %w", err)
	}
	changed := changedBackupPaths(filesA, filesB)
	return map[string]interface{}{
		"device_id":     dev.ID,
		"backup_a":      map[string]any{"id": idA, "checksum": sumA, "created_at": createdA, "files": len(filesA)},
		"backup_b":      map[string]any{"id": idB, "checksum": sumB, "created_at": createdB, "files": len(filesB)},
		"changed_paths": changed,
		"changed_count": len(changed),
	}, nil
}

func sentinelRecallSimilarCasesTool(ctx context.Context, invocation sentinelToolInvocation) (interface{}, error) {
	siteID, _ := invocation.Args["site_id"].(string)
	keywords := strings.TrimSpace(redactSentinelSecrets(stringField(invocation.Args, "query")))
	if keywords == "" {
		return nil, fmt.Errorf("query (keywords) is required")
	}
	limit := invocation.Limit
	if limit <= 0 || limit > 10 {
		limit = 5
	}
	like := "%" + keywords + "%"
	// #nosec G201 -- invocation.Schema is validated by SafeSchemaIdent in Execute.
	rows, err := database.DB.QueryContext(ctx, fmt.Sprintf(`SELECT id::text, fingerprint, source, severity, status, title,
		left(summary, 600), updated_at FROM %s.sentinel_cases
		WHERE site_id = $1 AND status = 'RESOLVED'
		  AND (title ILIKE $2 OR summary ILIKE $2 OR fingerprint ILIKE $2)
		ORDER BY updated_at DESC LIMIT $3`, invocation.Schema), siteID, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cases := []map[string]interface{}{}
	for rows.Next() {
		var id, fingerprint, source, severity, status, title, summary string
		var updated time.Time
		if err := rows.Scan(&id, &fingerprint, &source, &severity, &status, &title, &summary, &updated); err != nil {
			continue
		}
		cases = append(cases, map[string]interface{}{
			"id": id, "fingerprint": fingerprint, "source": source, "severity": severity, "status": status,
			"title": title, "summary": summary, "updated_at": updated.UTC().Format(time.RFC3339),
		})
	}
	return map[string]interface{}{"site_id": siteID, "query": keywords, "count": len(cases), "cases": cases}, rows.Err()
}
