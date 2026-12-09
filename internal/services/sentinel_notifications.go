package services

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"openwrt-controller/internal/database"
)

const sentinelNotificationMaxAttempts = 5

type SentinelNotification struct {
	ID              string     `json:"id"`
	Event           string     `json:"event"`
	Severity        string     `json:"severity"`
	Priority        string     `json:"priority"`
	Title           string     `json:"title"`
	Body            string     `json:"body"`
	SiteID          string     `json:"site_id,omitempty"`
	DeviceID        string     `json:"device_id,omitempty"`
	CaseID          string     `json:"case_id,omitempty"`
	ProposalID      string     `json:"proposal_id,omitempty"`
	DedupeKey       string     `json:"dedupe_key,omitempty"`
	Status          string     `json:"status"`
	Attempts        int        `json:"attempts"`
	LastError       string     `json:"last_error,omitempty"`
	NextAttemptAt   *time.Time `json:"next_attempt_at,omitempty"`
	HADeliveredAt   *time.Time `json:"ha_delivered_at,omitempty"`
	TelegramSentAt  *time.Time `json:"telegram_delivered_at,omitempty"`
	BrowserAckAt    *time.Time `json:"browser_ack_at,omitempty"`
	AcknowledgedBy  string     `json:"acknowledged_by,omitempty"`
	AcknowledgedAt  *time.Time `json:"acknowledged_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type SentinelNotificationInput struct {
	Event      string
	Severity   string
	Priority   string
	Title      string
	Body       string
	SiteID     string
	DeviceID   string
	CaseID     string
	ProposalID string
	DedupeKey  string
}

func sentinelNotificationShouldNotify(severity, event string) bool {
	sev := strings.ToUpper(strings.TrimSpace(severity))
	ev := strings.ToLower(strings.TrimSpace(event))
	if sev == "CRITICAL" || sev == "REGRESSION" {
		return true
	}
	if sev == "HIGH" {
		switch ev {
		case "incident_created", "proposal_pending", "proposal_blocked", "investigation_failed", "post_change_verification":
			return true
		}
	}
	if ev == "post_change_verification" && sev == "REGRESSION" {
		return true
	}
	return false
}

func QueueSentinelNotification(schema string, input SentinelNotificationInput) (SentinelNotification, bool, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return SentinelNotification{}, false, err
	}
	if strings.TrimSpace(input.Title) == "" {
		return SentinelNotification{}, false, fmt.Errorf("notification title is required")
	}
	if strings.TrimSpace(input.DedupeKey) == "" {
		input.DedupeKey = fmt.Sprintf("%s:%s:%s:%s", input.Event, input.CaseID, input.ProposalID, input.DeviceID)
	}
	if strings.TrimSpace(input.Priority) == "" {
		input.Priority = "normal"
	}
	if strings.TrimSpace(input.Severity) == "" {
		input.Severity = "HIGH"
	}

	var existingID string
	// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
	err = database.DB.QueryRow(fmt.Sprintf(`SELECT id::text FROM %s.sentinel_notifications
		WHERE dedupe_key = $1 AND created_at > CURRENT_TIMESTAMP - INTERVAL '1 hour'
		ORDER BY created_at DESC LIMIT 1`, safeSchema), input.DedupeKey).Scan(&existingID)
	if err == nil && existingID != "" {
		return SentinelNotification{ID: existingID, DedupeKey: input.DedupeKey, Status: "PENDING"}, false, nil
	}
	if err != nil && err != sql.ErrNoRows {
		return SentinelNotification{}, false, err
	}

	var item SentinelNotification
	// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
	err = database.DB.QueryRow(fmt.Sprintf(`INSERT INTO %s.sentinel_notifications
		(event, severity, priority, title, body, site_id, device_id, case_id, proposal_id, dedupe_key, status)
		VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,NULLIF($7,''),$8,$9,$10,'PENDING')
		RETURNING id::text, event, severity, priority, title, body, COALESCE(site_id::text,''), COALESCE(device_id,''),
			COALESCE(case_id::text,''), COALESCE(proposal_id::text,''), dedupe_key, status, attempts, COALESCE(last_error,''),
			next_attempt_at, ha_delivered_at, telegram_delivered_at, browser_ack_at, COALESCE(acknowledged_by,''),
			acknowledged_at, created_at, updated_at`, safeSchema),
		input.Event, input.Severity, input.Priority,
		strings.TrimSpace(redactSentinelSecrets(input.Title)),
		strings.TrimSpace(redactSentinelSecrets(input.Body)),
		input.SiteID, input.DeviceID, nullUUID(input.CaseID), nullUUID(input.ProposalID), input.DedupeKey,
	).Scan(&item.ID, &item.Event, &item.Severity, &item.Priority, &item.Title, &item.Body, &item.SiteID, &item.DeviceID,
		&item.CaseID, &item.ProposalID, &item.DedupeKey, &item.Status, &item.Attempts, &item.LastError,
		&item.NextAttemptAt, &item.HADeliveredAt, &item.TelegramSentAt, &item.BrowserAckAt, &item.AcknowledgedBy,
		&item.AcknowledgedAt, &item.CreatedAt, &item.UpdatedAt)
	return item, err == nil, err
}

func nullUUID(v string) interface{} {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

func ListSentinelNotifications(schema string, unreadOnly bool, limit int) ([]SentinelNotification, error) {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	query := fmt.Sprintf(`SELECT id::text, event, severity, priority, title, body, COALESCE(site_id::text,''), COALESCE(device_id,''),
		COALESCE(case_id::text,''), COALESCE(proposal_id::text,''), dedupe_key, status, attempts, COALESCE(last_error,''),
		next_attempt_at, ha_delivered_at, telegram_delivered_at, browser_ack_at, COALESCE(acknowledged_by,''),
		acknowledged_at, created_at, updated_at FROM %s.sentinel_notifications`, safeSchema)
	if unreadOnly {
		query += " WHERE browser_ack_at IS NULL"
	}
	query += " ORDER BY created_at DESC LIMIT $1"
	rows, err := database.DB.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SentinelNotification{}
	for rows.Next() {
		var item SentinelNotification
		if err := rows.Scan(&item.ID, &item.Event, &item.Severity, &item.Priority, &item.Title, &item.Body, &item.SiteID, &item.DeviceID,
			&item.CaseID, &item.ProposalID, &item.DedupeKey, &item.Status, &item.Attempts, &item.LastError,
			&item.NextAttemptAt, &item.HADeliveredAt, &item.TelegramSentAt, &item.BrowserAckAt, &item.AcknowledgedBy,
			&item.AcknowledgedAt, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func AckSentinelNotification(schema, notificationID, username string) error {
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return err
	}
	// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
	res, err := database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_notifications
		SET browser_ack_at = COALESCE(browser_ack_at, CURRENT_TIMESTAMP), acknowledged_by = $2,
		    acknowledged_at = COALESCE(acknowledged_at, CURRENT_TIMESTAMP), status = 'ACKNOWLEDGED', updated_at = CURRENT_TIMESTAMP
		WHERE id = $1`, safeSchema), notificationID, username)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func sentinelHomeAssistantConfigured() bool {
	return strings.TrimSpace(os.Getenv("SENTINEL_HA_WEBHOOK_URL")) != "" ||
		(strings.TrimSpace(os.Getenv("HOMEASSISTANT_URL")) != "" && strings.TrimSpace(os.Getenv("HOMEASSISTANT_TOKEN")) != "")
}

func sentinelNotificationPublicURL(n SentinelNotification) string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("SENTINEL_PUBLIC_URL")), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(os.Getenv("SURVEY_PUBLIC_URL")), "/")
	}
	if base == "" {
		return ""
	}
	if n.CaseID != "" {
		return base + "/global/sentinel?case_id=" + n.CaseID
	}
	return base + "/global/sentinel"
}

func deliverSentinelNotificationToHomeAssistant(ctx context.Context, n SentinelNotification) error {
	webhookURL := strings.TrimSpace(os.Getenv("SENTINEL_HA_WEBHOOK_URL"))
	haURL := strings.TrimRight(strings.TrimSpace(os.Getenv("HOMEASSISTANT_URL")), "/")
	haToken := strings.TrimSpace(os.Getenv("HOMEASSISTANT_TOKEN"))
	payload := map[string]any{
		"title":           n.Title,
		"message":         n.Body,
		"severity":        n.Severity,
		"priority":        n.Priority,
		"event":           n.Event,
		"notification_id": n.ID,
		"case_id":         n.CaseID,
		"proposal_id":     n.ProposalID,
		"site_id":         n.SiteID,
		"device_id":       n.DeviceID,
		"url":             sentinelNotificationPublicURL(n),
	}
	var endpoint string
	var body map[string]any
	customSvc := strings.TrimSpace(os.Getenv("SENTINEL_HA_NOTIFY_SERVICE"))
	switch {
	case webhookURL != "":
		endpoint = webhookURL
		body = payload
	case haURL != "" && haToken != "" && customSvc != "" && strings.Contains(customSvc, "."):
		parts := strings.SplitN(customSvc, ".", 2)
		endpoint = haURL + "/api/services/" + parts[0] + "/" + parts[1]
		body = map[string]any{"title": n.Title, "message": n.Body, "data": map[string]any{"url": payload["url"], "notification_id": n.ID}}
	case haURL != "" && haToken != "":
		endpoint = haURL + "/api/services/persistent_notification/create"
		body = map[string]any{"title": n.Title, "message": n.Body}
	default:
		return fmt.Errorf("home assistant notification channel is not configured")
	}

	encoded, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if webhookURL == "" && haToken != "" {
		req.Header.Set("Authorization", "Bearer "+haToken)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("home assistant returned status %d", resp.StatusCode)
	}
	return nil
}

func processSentinelNotificationsForSchema(parent context.Context, schema string) {
	if database.DB == nil {
		return
	}
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return
	}
	// #nosec G201 -- safeSchema is validated by sentinelSchema.
	rows, err := database.DB.Query(fmt.Sprintf(`SELECT id::text, event, severity, priority, title, body, COALESCE(site_id::text,''), COALESCE(device_id,''),
		COALESCE(case_id::text,''), COALESCE(proposal_id::text,''), dedupe_key, status, attempts, COALESCE(last_error,''),
		next_attempt_at, ha_delivered_at, telegram_delivered_at, browser_ack_at, COALESCE(acknowledged_by,''),
		acknowledged_at, created_at, updated_at FROM %s.sentinel_notifications
		WHERE status = 'PENDING' AND attempts < $1 AND (next_attempt_at IS NULL OR next_attempt_at <= CURRENT_TIMESTAMP)
		ORDER BY created_at ASC LIMIT 20`, safeSchema), sentinelNotificationMaxAttempts)
	if err != nil {
		return
	}
	var items []SentinelNotification
	for rows.Next() {
		var item SentinelNotification
		if err := rows.Scan(&item.ID, &item.Event, &item.Severity, &item.Priority, &item.Title, &item.Body, &item.SiteID, &item.DeviceID,
			&item.CaseID, &item.ProposalID, &item.DedupeKey, &item.Status, &item.Attempts, &item.LastError,
			&item.NextAttemptAt, &item.HADeliveredAt, &item.TelegramSentAt, &item.BrowserAckAt, &item.AcknowledgedBy,
			&item.AcknowledgedAt, &item.CreatedAt, &item.UpdatedAt); err == nil {
			items = append(items, item)
		}
	}
	rows.Close()

	haConfigured := sentinelHomeAssistantConfigured()
	tgEnabled := sentinelBoolEnv(os.Getenv, "SENTINEL_NOTIFICATION_TELEGRAM_ENABLED", false)
	if !haConfigured && !tgEnabled {
		return
	}

	for _, item := range items {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		attemptErrs := []string{}
		now := time.Now().UTC()
		if haConfigured && item.HADeliveredAt == nil {
			if err := deliverSentinelNotificationToHomeAssistant(ctx, item); err != nil {
				attemptErrs = append(attemptErrs, "homeassistant: "+err.Error())
			} else {
				item.HADeliveredAt = &now
			}
		}
		if tgEnabled && item.TelegramSentAt == nil {
			if err := notifyTelegramWithError(item.Title + "\n" + item.Body); err != nil {
				attemptErrs = append(attemptErrs, "telegram: "+err.Error())
			} else {
				item.TelegramSentAt = &now
			}
		}
		cancel()

		allDelivered := true
		if haConfigured && item.HADeliveredAt == nil {
			allDelivered = false
		}
		if tgEnabled && item.TelegramSentAt == nil {
			allDelivered = false
		}
		attempts := item.Attempts + 1
		status := "PENDING"
		nextAttempt := now.Add(sentinelOptionalTaskRetryDelay(attempts))
		lastError := strings.Join(attemptErrs, "; ")
		if allDelivered {
			status = "DELIVERED"
			lastError = ""
			nextAttempt = now
		} else if attempts >= sentinelNotificationMaxAttempts {
			status = "FAILED"
		}
		// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
		_, _ = database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_notifications
			SET attempts = $2, status = $3, last_error = $4, next_attempt_at = $5,
			    ha_delivered_at = COALESCE(ha_delivered_at, $6), telegram_delivered_at = COALESCE(telegram_delivered_at, $7),
			    updated_at = CURRENT_TIMESTAMP WHERE id = $1`, safeSchema),
			item.ID, attempts, status, lastError, nextAttempt, item.HADeliveredAt, item.TelegramSentAt)
	}
}

func StartSentinelNotificationWorker(stopCh <-chan struct{}) {
	go func() {
		ctx := context.Background()
		run := func() {
			if database.DB == nil {
				return
			}
			tenants, err := ListTenants()
			if err != nil {
				log.Printf("[SENTINEL_NOTIFICATIONS] list tenants failed: %v", err)
				return
			}
			for _, tenant := range tenants {
				schema, err := database.SafeTenantSchema(tenant.SchemaAlias)
				if err != nil {
					continue
				}
				processSentinelNotificationsForSchema(ctx, schema)
			}
		}
		run()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}
