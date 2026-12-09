package services

import (
	"testing"
	"time"
)

func TestSentinelToolCacheTTLPolicy(t *testing.T) {
	if got := sentinelToolCacheTTL("get_device_status"); got != 20*time.Second {
		t.Fatalf("get_device_status TTL = %s, want 20s", got)
	}
	if got := sentinelToolCacheTTL("get_wifi_config_summary"); got != 60*time.Second {
		t.Fatalf("get_wifi_config_summary TTL = %s, want 60s", got)
	}
	for _, never := range []string{"ping_host", "dns_lookup", "probe_tcp_port", "traceroute_host", "run_iperf3_test", "summarize_packet_capture"} {
		if got := sentinelToolCacheTTL(never); got != 0 {
			t.Fatalf("%s TTL = %s, want 0 (never cache active probes)", never, got)
		}
	}
}

func TestSentinelToolCacheKeyIsOrderIndependent(t *testing.T) {
	a := sentinelToolCacheKey("tenant_demo", "get_incidents", map[string]interface{}{"site_id": "s1", "limit": float64(15)})
	b := sentinelToolCacheKey("tenant_demo", "get_incidents", map[string]any{"limit": float64(15), "site_id": "s1"})
	if a == "" || a != b {
		t.Fatalf("cache keys differ: %q vs %q", a, b)
	}
}

func TestSentinelToolCacheStoreExpiresEntries(t *testing.T) {
	key := sentinelToolCacheKey("tenant_demo", "get_topology", map[string]interface{}{"site_id": "s1"})
	sentinelToolCacheSet(key, "value", time.Millisecond)
	if v, ok := sentinelToolCacheGet(key); !ok || v != "value" {
		t.Fatalf("expected fresh cache hit, got %v ok=%t", v, ok)
	}
	time.Sleep(5 * time.Millisecond)
	if _, ok := sentinelToolCacheGet(key); ok {
		t.Fatal("expected expired cache entry to miss")
	}
}
