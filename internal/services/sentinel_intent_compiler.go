package services

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var sentinelIntentHostnamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)

func compileSentinelNetworkIntent(deviceID, summary, intentKind string, params map[string]string) (SentinelProposalDraft, string, error) {
	deviceID = strings.TrimSpace(deviceID)
	summary = strings.TrimSpace(redactSentinelSecrets(summary))
	if !sentinelIdentifierPattern.MatchString(deviceID) {
		return SentinelProposalDraft{}, "", fmt.Errorf("invalid device_id")
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(params[k]); v != "" {
				return v
			}
		}
		return ""
	}
	parseBoundedInt := func(raw string, minV, maxV int, field string) (int, error) {
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || n < minV || n > maxV {
			return 0, fmt.Errorf("%s must be an integer between %d and %d", field, minV, maxV)
		}
		return n, nil
	}

	var draft SentinelProposalDraft
	switch strings.TrimSpace(intentKind) {
	case "wifi.channel.set":
		section := get("section", "radio")
		if section == "" {
			return SentinelProposalDraft{}, "", fmt.Errorf("section (radio section, e.g. radio0) is required")
		}
		ch, err := parseBoundedInt(get("value", "channel"), 1, 165, "channel")
		if err != nil {
			return SentinelProposalDraft{}, "", err
		}
		draft = SentinelProposalDraft{
			Summary: summary, DeviceID: deviceID, Config: "wireless", IntentKind: intentKind,
			Commands:     []UciCommand{{Action: "set", Config: "wireless", Section: section, Option: "channel", Value: strconv.Itoa(ch)}},
		}
	case "wifi.tx_power.set":
		section := get("section", "radio")
		if section == "" {
			return SentinelProposalDraft{}, "", fmt.Errorf("section (radio section, e.g. radio0) is required")
		}
		pw, err := parseBoundedInt(get("value", "txpower", "tx_power"), 0, 30, "txpower")
		if err != nil {
			return SentinelProposalDraft{}, "", err
		}
		draft = SentinelProposalDraft{
			Summary: summary, DeviceID: deviceID, Config: "wireless", IntentKind: intentKind,
			Commands:     []UciCommand{{Action: "set", Config: "wireless", Section: section, Option: "txpower", Value: strconv.Itoa(pw)}},
		}
	case "system.hostname.set":
		host := get("value", "hostname")
		if !sentinelIntentHostnamePattern.MatchString(host) {
			return SentinelProposalDraft{}, "", fmt.Errorf("hostname is invalid")
		}
		draft = SentinelProposalDraft{
			Summary: summary, DeviceID: deviceID, Config: "system", IntentKind: intentKind,
			Commands:     []UciCommand{{Action: "set", Config: "system", Section: "@system[0]", Option: "hostname", Value: host}},
		}
	case "sqm.download.set", "sqm.upload.set":
		option := "download"
		if intentKind == "sqm.upload.set" {
			option = "upload"
		}
		kbps, err := parseBoundedInt(get("value", option+"_kbps", "kbps"), 64, 1000000, option)
		if err != nil {
			return SentinelProposalDraft{}, "", err
		}
		draft = SentinelProposalDraft{
			Summary: summary, DeviceID: deviceID, Config: "sqm", IntentKind: intentKind,
			Commands:     []UciCommand{{Action: "set", Config: "sqm", Section: "@sqm[0]", Option: option, Value: strconv.Itoa(kbps)}},
		}
	default:
		return SentinelProposalDraft{}, "", fmt.Errorf("unsupported intent_kind %q", intentKind)
	}
	draft.IntentParams = params
	if err := validateSentinelProposal(&draft); err != nil {
		return SentinelProposalDraft{}, "", err
	}
	preview := strings.Join(PreviewCommands(draft.Commands), "\n")
	return draft, preview, nil
}
