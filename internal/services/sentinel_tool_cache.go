package services

import (
	"encoding/json"
	"sync"
	"time"
)

type sentinelToolCacheEntry struct {
	result  interface{}
	expires time.Time
}

type sentinelToolInflightCall struct {
	done   chan struct{}
	result interface{}
	err    error
}

var (
	sentinelToolCacheMu       sync.Mutex
	sentinelToolCache         = map[string]sentinelToolCacheEntry{}
	sentinelToolInflightMu    sync.Mutex
	sentinelToolInflightCalls = map[string]*sentinelToolInflightCall{}
)

func sentinelToolCacheTTL(toolName string) time.Duration {
	switch toolName {
	case "get_device_status", "get_rf_spectrum":
		return 20 * time.Second
	case "get_incidents", "get_recent_changes", "get_site_clients", "get_dhcp_leases":
		return 15 * time.Second
	case "get_wifi_config_summary", "get_topology", "get_topology_path":
		return 60 * time.Second
	case "get_wan_health", "get_adguard_stats":
		return 10 * time.Second
	case "get_notes", "get_wifi_survey_summary", "recall_similar_cases":
		return 30 * time.Second
	default:
		return 0
	}
}

func sentinelToolCacheKey(schema, toolName string, args map[string]interface{}) string {
	encoded, _ := json.Marshal(args)
	return schema + "|" + toolName + "|" + string(encoded)
}

func sentinelToolCacheGet(key string) (interface{}, bool) {
	sentinelToolCacheMu.Lock()
	defer sentinelToolCacheMu.Unlock()
	entry, ok := sentinelToolCache[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(entry.expires) {
		delete(sentinelToolCache, key)
		return nil, false
	}
	return entry.result, true
}

func sentinelToolCacheSet(key string, result interface{}, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	sentinelToolCacheMu.Lock()
	defer sentinelToolCacheMu.Unlock()
	sentinelToolCache[key] = sentinelToolCacheEntry{result: result, expires: time.Now().Add(ttl)}
}

func sentinelExecuteCached(key string, ttl time.Duration, fn func() (interface{}, error)) (interface{}, error) {
	if ttl <= 0 || key == "" {
		return fn()
	}
	if v, ok := sentinelToolCacheGet(key); ok {
		return v, nil
	}
	sentinelToolInflightMu.Lock()
	if existing, ok := sentinelToolInflightCalls[key]; ok {
		sentinelToolInflightMu.Unlock()
		<-existing.done
		return existing.result, existing.err
	}
	call := &sentinelToolInflightCall{done: make(chan struct{})}
	sentinelToolInflightCalls[key] = call
	sentinelToolInflightMu.Unlock()

	result, err := fn()
	call.result = result
	call.err = err
	if err == nil {
		sentinelToolCacheSet(key, result, ttl)
	}
	sentinelToolInflightMu.Lock()
	delete(sentinelToolInflightCalls, key)
	sentinelToolInflightMu.Unlock()
	close(call.done)
	return result, err
}
