package services

import (
	"fmt"
	"strings"
	"time"

	"openwrt-controller/internal/database"
)

// SentinelIgnoreRule describes a tenant-scoped suppression rule evaluated
// deterministically before opening Sentinel cases or flagging flows in the UI.
type SentinelIgnoreRule struct {
	ID        string     `json:"id"`
	SiteID    string     `json:"site_id,omitempty"`
	DeviceID  string     `json:"device_id,omitempty"`
	Source    string     `json:"source"`
	MatchType string     `json:"match_type,omitempty"`
	SrcIP     string     `json:"src_ip,omitempty"`
	DstIP     string     `json:"dst_ip,omitempty"`
	DstPort   int        `json:"dst_port,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	Enabled   bool       `json:"enabled"`
	CreatedBy string     `json:"created_by,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// SentinelIgnoreRuleInput is the validated payload used to create a rule.
type SentinelIgnoreRuleInput struct {
	SiteID       string `json:"site_id"`
	DeviceID     string `json:"device_id"`
	Source       string `json:"source"`
	MatchType    string `json:"match_type"`
	SrcIP        string `json:"src_ip"`
	DstIP        string `json:"dst_ip"`
	DstPort      int    `json:"dst_port"`
	Reason       string `json:"reason"`
	ExpiresHours int    `json:"expires_hours"`
}

// SentinelIgnoreMatch describes a candidate event checked against ignore rules.
type SentinelIgnoreMatch struct {
	Source    string
	SiteID    string
	DeviceID  string
	MatchType string
	SrcIP     string
	DstIP     string
	DstPort   int
}

var allowedIgnoreSources = map[string]bool{
	"*":           true,
	"flow_sense":  true,
	"incident":    true,
	"log_anomaly": true,
	"brute_force": true,
}

func normalizeIgnoreSource(source string) string {
	s := strings.ToLower(strings.TrimSpace(source))
	if s == "" {
		return "*"
	}
	return s
}

func validateSentinelIgnoreRuleInput(input SentinelIgnoreRuleInput) (SentinelIgnoreRuleInput, error) {
	input.SiteID = strings.TrimSpace(input.SiteID)
	input.DeviceID = strings.TrimSpace(input.DeviceID)
	input.Source = normalizeIgnoreSource(input.Source)
	input.MatchType = strings.TrimSpace(input.MatchType)
	input.SrcIP = strings.TrimSpace(input.SrcIP)
	input.DstIP = strings.TrimSpace(input.DstIP)
	input.Reason = strings.TrimSpace(input.Reason)

	if !allowedIgnoreSources[input.Source] {
		return input, fmt.Errorf("invalid source %q (use *, flow_sense, incident, log_anomaly, or brute_force)", input.Source)
	}
	if input.DstPort < 0 || input.DstPort > 65535 {
		return input, fmt.Errorf("dst_port must be between 0 and 65535")
	}
	if input.ExpiresHours < 0 || input.ExpiresHours > 24*365 {
		return input, fmt.Errorf("expires_hours must be between 0 and 8760")
	}
	if len(input.Reason) > 500 {
		return input, fmt.Errorf("reason must be at most 500 characters")
	}
	// Require at least one narrowing criterion so a single click cannot silence everything.
	if input.Source == "*" && input.MatchType == "" && input.SrcIP == "" && input.DstIP == "" && input.DstPort == 0 && input.DeviceID == "" {
		return input, fmt.Errorf("at least one filter (source, match_type, src_ip, dst_ip, dst_port, or device_id) is required")
	}
	return input, nil
}

// FlowReasonType extracts the leading classification token from a flow reason
// string (e.g. "SUSPECTED_P2P port 6881" -> "SUSPECTED_P2P").
func FlowReasonType(reason string) string {
	fields := strings.Fields(strings.TrimSpace(reason))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// MatchesSentinelIgnoreRule evaluates whether a single rule suppresses event m.
func MatchesSentinelIgnoreRule(rule SentinelIgnoreRule, m SentinelIgnoreMatch, now time.Time) bool {
	if !rule.Enabled {
		return false
	}
	if rule.ExpiresAt != nil && !rule.ExpiresAt.After(now) {
		return false
	}
	ruleSource := normalizeIgnoreSource(rule.Source)
	if ruleSource != "*" && !strings.EqualFold(ruleSource, strings.TrimSpace(m.Source)) {
		return false
	}
	if rule.SiteID != "" && !strings.EqualFold(rule.SiteID, strings.TrimSpace(m.SiteID)) {
		return false
	}
	if rule.DeviceID != "" && !strings.EqualFold(rule.DeviceID, strings.TrimSpace(m.DeviceID)) {
		return false
	}
	if rule.MatchType != "" {
		mt := strings.ToUpper(strings.TrimSpace(m.MatchType))
		rt := strings.ToUpper(strings.TrimSpace(rule.MatchType))
		if mt == "" || (mt != rt && !strings.HasPrefix(mt, rt)) {
			return false
		}
	}
	if rule.SrcIP != "" && strings.TrimSpace(rule.SrcIP) != strings.TrimSpace(m.SrcIP) {
		return false
	}
	if rule.DstIP != "" && strings.TrimSpace(rule.DstIP) != strings.TrimSpace(m.DstIP) {
		return false
	}
	if rule.DstPort > 0 && rule.DstPort != m.DstPort {
		return false
	}
	return true
}

// CreateSentinelIgnoreRule inserts a new tenant-scoped ignore rule.
func CreateSentinelIgnoreRule(schema string, input SentinelIgnoreRuleInput, createdBy string) (SentinelIgnoreRule, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelIgnoreRule{}, err
	}
	input, err = validateSentinelIgnoreRuleInput(input)
	if err != nil {
		return SentinelIgnoreRule{}, err
	}
	var expiresAt interface{}
	if input.ExpiresHours > 0 {
		t := time.Now().UTC().Add(time.Duration(input.ExpiresHours) * time.Hour)
		expiresAt = t
	}
	var rule SentinelIgnoreRule
	// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
	err = database.DB.QueryRow(fmt.Sprintf(`
		INSERT INTO %s.sentinel_ignore_rules
			(site_id, device_id, source, match_type, src_ip, dst_ip, dst_port, reason, enabled, created_by, expires_at)
		VALUES
			(NULLIF($1, '')::uuid, NULLIF($2, ''), $3, $4, $5, $6, $7, $8, TRUE, $9, $10)
		RETURNING id::text, COALESCE(site_id::text,''), COALESCE(device_id,''), source, match_type,
		          src_ip, dst_ip, dst_port, reason, enabled, created_by, expires_at, created_at, updated_at
	`, safeSchema),
		input.SiteID, input.DeviceID, input.Source, input.MatchType,
		input.SrcIP, input.DstIP, input.DstPort, input.Reason,
		strings.TrimSpace(createdBy), expiresAt,
	).Scan(
		&rule.ID, &rule.SiteID, &rule.DeviceID, &rule.Source, &rule.MatchType,
		&rule.SrcIP, &rule.DstIP, &rule.DstPort, &rule.Reason, &rule.Enabled,
		&rule.CreatedBy, &rule.ExpiresAt, &rule.CreatedAt, &rule.UpdatedAt,
	)
	return rule, err
}

// ListSentinelIgnoreRules returns ignore rules for a tenant schema.
func ListSentinelIgnoreRules(schema, source string, activeOnly bool) ([]SentinelIgnoreRule, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return nil, err
	}
	if database.DB == nil {
		return []SentinelIgnoreRule{}, nil
	}
	query := fmt.Sprintf(`
		SELECT id::text, COALESCE(site_id::text,''), COALESCE(device_id,''), source, match_type,
		       src_ip, dst_ip, dst_port, reason, enabled, created_by, expires_at, created_at, updated_at
		FROM %s.sentinel_ignore_rules
		WHERE 1=1`, safeSchema)
	args := []interface{}{}
	if activeOnly {
		query += " AND enabled = TRUE AND (expires_at IS NULL OR expires_at > CURRENT_TIMESTAMP)"
	}
	if src := strings.TrimSpace(source); src != "" {
		args = append(args, strings.ToLower(src))
		query += fmt.Sprintf(" AND (source = '*' OR LOWER(source) = $%d)", len(args))
	}
	query += " ORDER BY created_at DESC LIMIT 200"
	rows, err := database.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []SentinelIgnoreRule{}
	for rows.Next() {
		var r SentinelIgnoreRule
		if err := rows.Scan(
			&r.ID, &r.SiteID, &r.DeviceID, &r.Source, &r.MatchType,
			&r.SrcIP, &r.DstIP, &r.DstPort, &r.Reason, &r.Enabled,
			&r.CreatedBy, &r.ExpiresAt, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetSentinelIgnoreRuleEnabled enables or disables an existing rule.
func SetSentinelIgnoreRuleEnabled(schema, ruleID string, enabled bool) (SentinelIgnoreRule, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelIgnoreRule{}, err
	}
	var r SentinelIgnoreRule
	// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
	err = database.DB.QueryRow(fmt.Sprintf(`
		UPDATE %s.sentinel_ignore_rules
		SET enabled = $1, updated_at = CURRENT_TIMESTAMP
		WHERE id = $2
		RETURNING id::text, COALESCE(site_id::text,''), COALESCE(device_id,''), source, match_type,
		          src_ip, dst_ip, dst_port, reason, enabled, created_by, expires_at, created_at, updated_at
	`, safeSchema), enabled, ruleID).Scan(
		&r.ID, &r.SiteID, &r.DeviceID, &r.Source, &r.MatchType,
		&r.SrcIP, &r.DstIP, &r.DstPort, &r.Reason, &r.Enabled,
		&r.CreatedBy, &r.ExpiresAt, &r.CreatedAt, &r.UpdatedAt,
	)
	return r, err
}

// DeleteSentinelIgnoreRule removes a rule permanently.
func DeleteSentinelIgnoreRule(schema, ruleID string) error {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return err
	}
	// #nosec G201 -- safeSchema is validated by sentinelSchema; ruleID is parameterized.
	_, err = database.DB.Exec(fmt.Sprintf("DELETE FROM %s.sentinel_ignore_rules WHERE id = $1", safeSchema), ruleID)
	return err
}

// IsSentinelEventIgnored returns true if any active rule matches m.
// Safe to call when DB is nil (e.g. unit tests) or schema is empty.
func IsSentinelEventIgnored(schema string, m SentinelIgnoreMatch) bool {
	if database.DB == nil || strings.TrimSpace(schema) == "" {
		return false
	}
	rules, err := ListSentinelIgnoreRules(schema, m.Source, true)
	if err != nil || len(rules) == 0 {
		return false
	}
	now := time.Now().UTC()
	for _, r := range rules {
		if MatchesSentinelIgnoreRule(r, m, now) {
			return true
		}
	}
	return false
}
