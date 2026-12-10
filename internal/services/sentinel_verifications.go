package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"openwrt-controller/internal/database"
)

type SentinelVerification struct {
	ID          string          `json:"id"`
	ProposalID  string          `json:"proposal_id"`
	CaseID      string          `json:"case_id,omitempty"`
	DeviceID    string          `json:"device_id"`
	SiteID      string          `json:"site_id,omitempty"`
	TargetGen   int64           `json:"target_generation"`
	Baseline    json.RawMessage `json:"baseline,omitempty"`
	Expected    json.RawMessage `json:"expected,omitempty"`
	Status      string          `json:"status"`
	Outcome     string          `json:"outcome,omitempty"`
	Checks      json.RawMessage `json:"checks,omitempty"`
	DueAt       time.Time       `json:"due_at"`
	EvaluatedAt *time.Time      `json:"evaluated_at,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

func sentinelVerificationOutcome(status string, openCrit int, observedGen, targetGen int64, queryErr error) string {
	if queryErr != nil || openCrit > 0 || status != "Adopted" {
		return "REGRESSION"
	}
	if targetGen > 0 && observedGen >= targetGen {
		return "SUCCESS"
	}
	if targetGen == 0 {
		return "SUCCESS"
	}
	return "NEUTRAL"
}

func scheduleSentinelPostChangeVerification(schema, proposalID, deviceID string, operation DeviceOperationPlan) {
	if database.DB == nil {
		return
	}
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return
	}
	baseline := map[string]any{"captured_at": time.Now().UTC().Format(time.RFC3339)}
	var siteID, caseID string
	// #nosec G201 -- safeSchema is validated by sentinelSchema.
	var baseStatus string
	var baseObserved int64
	_ = database.DB.QueryRow(fmt.Sprintf(`SELECT COALESCE(d.site_id::text,''), COALESCE(p.case_id::text,''), COALESCE(d.status,''), d.observed_generation
		FROM %[1]s.devices d LEFT JOIN %[1]s.sentinel_proposals p ON p.id = $2 WHERE d.id = $1`, safeSchema), deviceID, proposalID).
		Scan(&siteID, &caseID, &baseStatus, &baseObserved)
	baseline["device_status"] = baseStatus
	baseline["observed_generation"] = baseObserved
	expected, _ := json.Marshal(map[string]any{
		"metric": operation.ExpectedMetric, "direction": operation.ExpectedDirection, "window_minutes": operation.ExpectedWindowMin,
	})
	baselineJSON, _ := json.Marshal(baseline)
	due := time.Now().UTC().Add(2 * time.Minute)
	if operation.ExpectedWindowMin > 2 {
		due = time.Now().UTC().Add(time.Duration(operation.ExpectedWindowMin) * time.Minute)
	}
	// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
	_, err = database.DB.Exec(fmt.Sprintf(`INSERT INTO %s.sentinel_verifications
		(proposal_id, case_id, device_id, site_id, target_generation, baseline, expected, status, due_at)
		VALUES ($1, NULLIF($2,'')::uuid, $3, NULLIF($4,'')::uuid, $5, $6, $7, 'PENDING', $8)`, safeSchema),
		proposalID, caseID, deviceID, siteID, operation.Generation, baselineJSON, expected, due)
	if err != nil {
		log.Printf("[SENTINEL_VERIFIER] queue verification for proposal %s failed: %v", proposalID, err)
	}
}

func processDueSentinelVerifications(parent context.Context, schema string) {
	if database.DB == nil {
		return
	}
	safeSchema, err := sentinelSchema(schema)
	if err != nil {
		return
	}
	// #nosec G201 -- safeSchema is validated by sentinelSchema.
	rows, err := database.DB.Query(fmt.Sprintf(`SELECT id::text, proposal_id::text, COALESCE(case_id::text,''), device_id,
		COALESCE(site_id::text,''), target_generation, COALESCE(baseline,'{}'::jsonb), COALESCE(expected,'{}'::jsonb),
		status, COALESCE(outcome,''), COALESCE(checks,'{}'::jsonb), due_at, evaluated_at, created_at
		FROM %s.sentinel_verifications WHERE status = 'PENDING' AND due_at <= CURRENT_TIMESTAMP ORDER BY due_at ASC LIMIT 20`, safeSchema))
	if err != nil {
		return
	}
	defer rows.Close()
	var items []SentinelVerification
	for rows.Next() {
		var v SentinelVerification
		if err := rows.Scan(&v.ID, &v.ProposalID, &v.CaseID, &v.DeviceID, &v.SiteID, &v.TargetGen, &v.Baseline, &v.Expected,
			&v.Status, &v.Outcome, &v.Checks, &v.DueAt, &v.EvaluatedAt, &v.CreatedAt); err == nil {
			items = append(items, v)
		}
	}
	rows.Close()

	for _, v := range items {
		var status string
		var observedGen int64
		var openCrit int
		// #nosec G201 -- safeSchema is validated by sentinelSchema.
		qerr := database.DB.QueryRow(fmt.Sprintf(`SELECT COALESCE(status,''), observed_generation,
			(SELECT count(*) FROM %[1]s.incidents WHERE device_id = $1 AND status = 'OPEN' AND severity IN ('HIGH','CRITICAL'))
			FROM %[1]s.devices WHERE id = $1`, safeSchema), v.DeviceID).Scan(&status, &observedGen, &openCrit)
		outcome := sentinelVerificationOutcome(status, openCrit, observedGen, v.TargetGen, qerr)
		checks, _ := json.Marshal(map[string]any{
			"device_status": status, "observed_generation": observedGen, "target_generation": v.TargetGen,
			"open_high_critical_incidents": openCrit, "evaluated_at": time.Now().UTC().Format(time.RFC3339),
		})
		// #nosec G201 -- safeSchema is validated by sentinelSchema; values are parameterized.
		_, _ = database.DB.Exec(fmt.Sprintf(`UPDATE %s.sentinel_verifications
			SET status = $2, outcome = $3, checks = $4, evaluated_at = CURRENT_TIMESTAMP WHERE id = $1`, safeSchema),
			v.ID, outcome, outcome, checks)
		log.Printf("[SENTINEL_VERIFIER] proposal=%s device=%s outcome=%s status=%s observed_gen=%d target_gen=%d open_crit=%d",
			v.ProposalID, v.DeviceID, outcome, status, observedGen, v.TargetGen, openCrit)
		if outcome == "REGRESSION" {
			// Proactive follow-through: do not just report the
			// regression — open a bounded follow-up case that must
			// return with a correction/rollback draft.
			v.Outcome = outcome
			queueSentinelVerificationFollowThrough(schema, v, string(checks))
		}
		if outcome == "REGRESSION" && sentinelNotificationShouldNotify("REGRESSION", "post_change_verification") {
			if _, _, nErr := QueueSentinelNotification(schema, SentinelNotificationInput{
				Event:      "post_change_verification",
				Severity:   "REGRESSION",
				Priority:   "high",
				Title:      "Regresión detectada tras cambio aprobado",
				Body:       fmt.Sprintf("Dispositivo %s · %s · incidentes críticos abiertos: %d", v.DeviceID, status, openCrit),
				SiteID:     v.SiteID,
				DeviceID:   v.DeviceID,
				CaseID:     v.CaseID,
				ProposalID: v.ProposalID,
				DedupeKey:  "verification_regression:" + v.ProposalID,
			}); nErr != nil {
				log.Printf("[SENTINEL_VERIFIER] queue regression notification failed: %v", nErr)
			}
		}
	}
}

func StartSentinelVerificationWorker(stopCh <-chan struct{}) {
	go func() {
		ctx := context.Background()
		run := func() {
			if database.DB == nil {
				return
			}
			tenants, err := ListTenants()
			if err != nil {
				return
			}
			for _, tenant := range tenants {
				schema, err := database.SafeTenantSchema(tenant.SchemaAlias)
				if err != nil {
					continue
				}
				processDueSentinelVerifications(ctx, schema)
			}
		}
		run()
		ticker := time.NewTicker(30 * time.Second)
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
