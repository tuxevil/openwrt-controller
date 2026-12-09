package services

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func TestParsePacketSummaryOutput(t *testing.T) {
	out := `10:00:00.000000 IP 10.128.128.144.52322 > 1.1.1.1.53: Flags [S], length 0
10:00:00.100000 IP 10.128.128.144.52322 > 1.1.1.1.53: Flags [R.], length 0
10:00:00.200000 IP 10.128.128.1.443 > 10.128.128.144.52322: Flags [P.], length 10`
	summary := parsePacketSummaryOutput(out)
	if summary["packet_count"] != 3 {
		t.Fatalf("packet_count = %v, want 3", summary["packet_count"])
	}
	if summary["dns_packets"] != 2 {
		t.Fatalf("dns_packets = %v, want 2", summary["dns_packets"])
	}
	if summary["tcp_resets"] != 1 {
		t.Fatalf("tcp_resets = %v, want 1", summary["tcp_resets"])
	}
}

func TestSummarizeTelemetryAnomaliesDetectsSpikeAndDrop(t *testing.T) {
	out := summarizeTelemetryAnomalies(map[string]sentinelTelemetrySeriesStats{
		"dev:cpu_load": {Avg: 1, Latest: 4, Min: 0.5, Max: 4, Count: 10},
		"dev:rx_mbps":  {Avg: 100, Latest: 10, Min: 10, Max: 150, Count: 10},
		"dev:ram_free": {Avg: 50, Latest: 51, Min: 40, Max: 60, Count: 10},
	})
	if len(out) != 2 {
		t.Fatalf("anomalies = %#v, want 2", out)
	}
}

func makeTestTarGZ(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestChangedBackupPathsAndDecode(t *testing.T) {
	a, err := decodeBackupTarGZ(makeTestTarGZ(t, map[string]string{"etc/config/system": "hostname=a", "etc/config/dhcp": "same"}))
	if err != nil {
		t.Fatal(err)
	}
	b, err := decodeBackupTarGZ(makeTestTarGZ(t, map[string]string{"etc/config/system": "hostname=b", "etc/config/dhcp": "same", "etc/new": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	changed := changedBackupPaths(a, b)
	if len(changed) != 2 || changed[0] != "etc/config/system" || changed[1] != "etc/new" {
		t.Fatalf("changed = %v", changed)
	}
}
