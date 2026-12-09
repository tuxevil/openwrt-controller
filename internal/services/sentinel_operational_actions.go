package services

import (
	"context"
	"fmt"
	"strings"

	"openwrt-controller/internal/orchestrator"
)

type sentinelOperationalActionRequest struct {
	Action  string
	MAC     string
	Service string
}

var sentinelOperationalRestartServices = map[string]bool{
	"dnsmasq":   true,
	"usteer":    true,
	"sqm":       true,
	"tailscale": true,
}

func sentinelOperationalCommand(req sentinelOperationalActionRequest) (string, error) {
	switch strings.TrimSpace(req.Action) {
	case "kick_wifi_client":
		mac := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(req.MAC)), ""))
		if !sentinelQueryMACPattern.MatchString(mac) {
			return "", fmt.Errorf("valid client mac is required for kick_wifi_client")
		}
		return fmt.Sprintf("for sock in /var/run/hostapd/*.sock; do [ -e \"$sock\" ] || continue; iface=$(basename \"$sock\" .sock); hostapd_cli -i \"$iface\" deauthenticate %s 2>/dev/null || true; done", mac), nil
	case "restart_service":
		svc := strings.TrimSpace(req.Service)
		if !sentinelOperationalRestartServices[svc] {
			return "", fmt.Errorf("service must be one of: dnsmasq, usteer, sqm, tailscale")
		}
		return "/etc/init.d/" + svc + " restart", nil
	case "vault_backup":
		return "", nil
	default:
		return "", fmt.Errorf("unsupported operational action %q", req.Action)
	}
}

func executeSentinelOperationalAction(ctx context.Context, schema, siteID, deviceID string, operation DeviceOperationPlan) (string, error) {
	req := sentinelOperationalActionRequest{
		Action:  operation.OperationalAction,
		MAC:     operation.ClientMAC,
		Service: operation.Service,
	}
	if req.Action == "vault_backup" {
		if strings.TrimSpace(siteID) != "" {
			if err := CreateBackupForSite(ctx, schema, siteID, deviceID); err != nil {
				return "", err
			}
		} else if err := CreateBackup(ctx, schema, deviceID); err != nil {
			return "", err
		}
		return "backup_created", nil
	}
	cmd, err := sentinelOperationalCommand(req)
	if err != nil {
		return "", err
	}
	out, err := orchestrator.ExecuteCommandWithOutput(schema, deviceID, cmd)
	return strings.TrimSpace(out), err
}
