package services

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"strings"
)

func sentinelAutonomyMode(getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv("SENTINEL_AUTONOMY_MODE"))) {
	case "observe":
		return "observe"
	case "guarded":
		return "guarded"
	default:
		return "assist"
	}
}

func sentinelGuardedAutoApproveEligible(mode string, proposal SentinelProposal) bool {
	if mode != "guarded" || proposal.Status != "PENDING" || strings.TrimSpace(proposal.BlockedReason) != "" {
		return false
	}
	var plan DeviceOperationPlan
	if err := json.Unmarshal(proposal.Plan, &plan); err != nil {
		return false
	}
	if plan.Kind != "operational_action" {
		return false
	}
	switch plan.OperationalAction {
	case "vault_backup":
		return true
	case "restart_service":
		return plan.Service == "usteer"
	default:
		return false
	}
}

func maybeAutoApproveGuardedProposal(schema string, proposal *SentinelProposal) bool {
	if proposal == nil {
		return false
	}
	if !sentinelGuardedAutoApproveEligible(sentinelAutonomyMode(os.Getenv), *proposal) {
		return false
	}
	if _, err := ApproveSentinelProposal(context.Background(), schema, proposal.ID, "sentinel-guarded"); err != nil {
		log.Printf("[SENTINEL_AUTONOMY] guarded auto-approve for proposal %s failed: %v", proposal.ID, err)
		return false
	}
	proposal.Status = "APPROVED"
	return true
}
