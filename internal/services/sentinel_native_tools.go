package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"openwrt-controller/internal/database"
)

// sentinelProposeConfigChangeTool is an internal harness-only tool exposed in
// native_tools mode for recording approval-gated configuration drafts. It is
// intentionally NOT registered in SentinelToolRegistry and never exposed via MCP.
const sentinelProposeConfigChangeTool = "propose_config_change"
const sentinelProposeOperationalActionTool = "propose_operational_action"
const sentinelProposeNetworkIntentTool = "propose_network_intent"
const sentinelSaveOperatorNoteTool = "save_operator_note"

type aiChatMessage struct {
	Role             string       `json:"role"`
	Content          string       `json:"content"`
	ReasoningContent string       `json:"reasoning_content,omitempty"`
	ToolCalls        []aiToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string       `json:"tool_call_id,omitempty"`
}

type aiToolCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function aiToolFunction `json:"function"`
}

type aiToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type sentinelNativeConversation struct {
	route           SentinelModelRoute
	messages        []aiChatMessage
	tools           []map[string]any
	callIDs         map[string]bool
	pending         []aiToolCall
	requests        int
	retried         bool
	requireToolOnce bool
	// requireProposalOnly restricts the next turn's catalog to the
	// proposal tools with tool_choice=required, so a follow-through
	// investigation that has gathered enough evidence cannot spend
	// its reserved final call on more read tools.
	requireProposalOnly bool
	allowProposal       bool
	contextBudget       int
	onDelta             func(string)
}

func newSentinelNativeConversation(class SentinelReasoningClass, prompt, langDirective string, routedTools []string, allowProposal bool) *sentinelNativeConversation {
	// routedTools is intentionally NOT used to subset the catalog:
	// the tools slice is part of the immutable prompt-cache prefix
	// (Layer 1) and must be identical across requests. The full
	// catalog costs one cached prefill, then every turn hits it.
	// langDirective is already embedded in prompt by the caller.
	return newSentinelNativeConversationWithMessages(class, []aiChatMessage{{Role: "user", Content: prompt}}, allowProposal)
}

// newSentinelNativeConversationLayered builds a conversation with
// the 3-layer prompt layout: system (Layer 1, fixed) is added by the
// helper, then a static user block (Layer 2: per-case/site stable
// data) and a volatile user block (Layer 3: live evidence, operator
// question). Turns append after these blocks untouched, so the
// rendered prefix stays stable for llama.cpp slot-cache reuse.
func newSentinelNativeConversationLayered(class SentinelReasoningClass, staticBlock, volatileBlock string, allowProposal bool) *sentinelNativeConversation {
	messages := make([]aiChatMessage, 0, 2)
	if strings.TrimSpace(staticBlock) != "" {
		messages = append(messages, aiChatMessage{Role: "user", Content: staticBlock})
	}
	messages = append(messages, aiChatMessage{Role: "user", Content: volatileBlock})
	return newSentinelNativeConversationWithMessages(class, messages, allowProposal)
}

func newSentinelNativeConversationWithMessages(class SentinelReasoningClass, userMessages []aiChatMessage, allowProposal bool) *sentinelNativeConversation {
	settings := database.GetPlatformSettings()
	for _, candidate := range sentinelReasoningRouteChain(class) {
		route, err := resolveSentinelModelRouteWithEnv(candidate, settings, os.Getenv)
		if err != nil {
			continue
		}
		if route.ToolMode != "native_tools" {
			return nil
		}
		sysPrompt := sentinelNativeSystemPrompt(allowProposal)
		return &sentinelNativeConversation{
			route:         route,
			tools:         sentinelNativeCatalogForNames(nil, allowProposal),
			callIDs:       make(map[string]bool),
			allowProposal: allowProposal,
			messages:      append([]aiChatMessage{{Role: "system", Content: sysPrompt}}, userMessages...),
		}
	}
	return nil
}

func sentinelNativeSystemPrompt(allowProposal bool) string {
	proposalRule := ""
	if allowProposal {
		proposalRule = " If a configuration change is genuinely warranted for a managed device_id returned by get_device_status, call propose_config_change to record an approval-gated draft (it is never executed automatically)."
	}
	return sentinelAgentInstructions + "\nCRITICAL TOOL-CALLING RULE: Whenever the operator asks for an active probe (ping_host, dns_lookup, probe_tcp_port, traceroute_host, run_iperf3_test) or data not already in CASE_CONTEXT_JSON, emit a native function call IMMEDIATELY instead of answering from guesses. NEVER claim you executed a probe unless its tool output is in the evidence. Never emit textual tool_calls JSON in message content." + proposalRule + " Only AFTER you have all needed tool evidence, write your final answer directly in clear, concise Markdown (do NOT wrap it in JSON).\n" + sentinelAgentEvidenceGuidance
}

func sentinelProposeConfigChangeSpec() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        sentinelProposeConfigChangeTool,
			"description": "Record a typed, approval-gated UCI configuration proposal draft for a single managed OpenWrt device. Never executes automatically; requires human approval. Network namespace and credential options are blocked.",
			"parameters": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"summary", "device_id", "config", "commands"},
				"properties": map[string]any{
					"summary": map[string]any{
						"type":        "string",
						"description": "Concise operator-facing explanation of the proposed change",
						"maxLength":   500,
					},
					"device_id": map[string]any{
						"type":        "string",
						"description": "Managed controller device_id returned by get_device_status (never a client MAC or site_id)",
						"maxLength":   128,
					},
					"config": map[string]any{
						"type":        "string",
						"description": "Target OpenWrt UCI config namespace (e.g. wireless, system, dhcp, firewall; network is blocked)",
						"maxLength":   64,
					},
					"commands": map[string]any{
						"type":        "array",
						"description": "Ordered UCI commands to apply upon operator approval",
						"items": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"required":             []string{"action", "config", "section"},
							"properties": map[string]any{
								"action":  map[string]any{"type": "string", "description": "UCI action (set, delete, add_list, del_list)"},
								"config":  map[string]any{"type": "string", "description": "UCI config namespace"},
								"section": map[string]any{"type": "string", "description": "UCI section name or @type[index]"},
								"option":  map[string]any{"type": "string", "description": "UCI option name"},
								"value":   map[string]any{"type": "string", "description": "UCI value"},
							},
						},
					},
					"health_checks": map[string]any{
						"type":        "array",
						"description": "Optional post-change reachability targets: IPv4/IPv6 addresses or DNS hostnames to ping after the change (for example \"10.128.128.1\" or \"one.one.one.one\"). Never put metric names such as load_avg or incident_count here; describe expected metric outcomes in summary instead.",
						"items":       map[string]any{"type": "string", "maxLength": 253},
					},
				},
			},
		},
	}
}

func sentinelQueryAllowsProposalTool(class SentinelReasoningClass, query string) bool {
	if class == SentinelReasoningDeepRCA {
		return true
	}
	normalized := normalizeSentinelQuery(query)
	for _, term := range []string{
		"propon", "proponer", "propuesta", "propose", "proposal",
		"cambia", "cambiar", "change", "configura", "configurar", "configure",
		"arregla", "arreglar", "fix", "remedia", "remediar", "mitiga", "mitigar",
		"ajusta", "ajustar", "optimiza", "optimizar", "bloquea", "bloquear", "block",
		"activa", "activar", "desactiva", "desactivar", "enable", "disable",
	} {
		if sentinelQueryContainsTerm(normalized, term) {
			return true
		}
	}
	return false
}

// sentinelSanitizeHealthChecks keeps only entries that are valid
// post-change reachability targets. health_checks is an optional
// field, so a model that misreads it as "metrics to watch" (observed
// live: ["load_avg","incident_count_24h"]) must not lose the whole
// draft to a validation error. The ignored entries are reported back
// in the tool result so the model can correct itself on later turns.
func sentinelSanitizeHealthChecks(checks []string) (kept, ignored []string) {
	for _, check := range checks {
		trimmed := strings.TrimSpace(check)
		if trimmed == "" {
			continue
		}
		if _, err := ValidateHealthTargets([]string{trimmed}); err != nil {
			ignored = append(ignored, trimmed)
			continue
		}
		kept = append(kept, trimmed)
	}
	return kept, ignored
}

func handleSentinelProposalToolCall(schema string, compiled SentinelCompiledContext, rawArgs json.RawMessage) (*SentinelProposalDraft, string, bool) {
	var draft SentinelProposalDraft
	dec := json.NewDecoder(bytes.NewReader(rawArgs))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&draft); err != nil {
		resp, _ := json.Marshal(map[string]any{
			"status":   "invalid_arguments",
			"error":    err.Error(),
			"executed": false,
		})
		return nil, string(resp), false
	}
	kept, ignored := sentinelSanitizeHealthChecks(draft.HealthChecks)
	draft.HealthChecks = kept
	draft.BlockedReason = ""
	if err := validateSentinelProposal(&draft); err != nil {
		draft.BlockedReason = err.Error()
	} else if err := sentinelCaseAllowsProposal(schema, compiled, &draft); err != nil {
		draft.BlockedReason = err.Error()
	}
	note := map[string]any{}
	if len(ignored) > 0 {
		note["ignored_health_checks"] = ignored
		note["ignored_health_checks_hint"] = "health_checks must be reachability targets (IP address or hostname). The listed entries were not reachability targets and were ignored."
	}
	if draft.BlockedReason != "" {
		note["status"] = "blocked"
		note["blocked_reason"] = draft.BlockedReason
		note["executed"] = false
		resp, _ := json.Marshal(note)
		return &draft, string(resp), false
	}
	note["status"] = "draft_recorded_pending_approval"
	note["device_id"] = draft.DeviceID
	note["config"] = draft.Config
	note["executed"] = false
	resp, _ := json.Marshal(note)
	return &draft, string(resp), true
}

func sentinelNativeCatalog() []map[string]any {
	return sentinelNativeCatalogForNames(nil, false)
}

func sentinelNativeCatalogForNames(allowed []string, includeProposal bool) []map[string]any {
	var filter map[string]bool
	if len(allowed) > 0 {
		filter = make(map[string]bool, len(allowed))
		for _, name := range allowed {
			filter[name] = true
		}
	}
	var tools []map[string]any
	for _, descriptor := range SentinelToolDescriptors() {
		if descriptor.SideEffectClass != SentinelToolSideEffectNone {
			continue
		}
		if filter != nil && !filter[descriptor.Name] {
			continue
		}
		properties := make(map[string]any, len(descriptor.InputSchema.Properties))
		// Deterministic key order: the serialized tool schemas are
		// part of the prompt-cache prefix and must be byte-identical
		// across requests (Go maps already marshal sorted, but build
		// in sorted order explicitly so any map-based consumer sees
		// the same sequence).
		for _, name := range slices.Sorted(maps.Keys(descriptor.InputSchema.Properties)) {
			property := descriptor.InputSchema.Properties[name]
			schema := map[string]any{"type": property.Type, "description": property.Description}
			if property.MaxLength > 0 {
				schema["maxLength"] = property.MaxLength
			}
			if property.Minimum != nil {
				schema["minimum"] = *property.Minimum
			}
			if property.Maximum != nil {
				schema["maximum"] = *property.Maximum
			}
			properties[name] = schema
		}
		parameters := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
		if len(descriptor.InputSchema.Required) > 0 {
			parameters["required"] = descriptor.InputSchema.Required
		}
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": descriptor.Name, "description": descriptor.Description, "parameters": parameters,
		}})
	}
	if includeProposal {
		tools = append(tools, sentinelProposeConfigChangeSpec())
		tools = append(tools, sentinelProposeOperationalActionSpec())
		tools = append(tools, sentinelProposeNetworkIntentSpec())
		tools = append(tools, sentinelSaveOperatorNoteSpec())
	}
	return tools
}

func sentinelProposeOperationalActionSpec() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        sentinelProposeOperationalActionTool,
			"description": "Record an approval-gated R2 operational maintenance action (kick_wifi_client, restart_service, or vault_backup) for a managed OpenWrt device. Never executes automatically; requires human approval.",
			"parameters": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"action", "device_id", "summary"},
				"properties": map[string]any{
					"action":    map[string]any{"type": "string", "description": "One of: kick_wifi_client, restart_service, vault_backup", "maxLength": 32},
					"device_id": map[string]any{"type": "string", "description": "Managed controller device_id", "maxLength": 128},
					"summary":   map[string]any{"type": "string", "description": "Concise explanation of why this action is needed", "maxLength": 500},
					"mac":       map[string]any{"type": "string", "description": "Client MAC address (required for kick_wifi_client)", "maxLength": 32},
					"service":   map[string]any{"type": "string", "description": "Allowlisted service (dnsmasq, usteer, sqm, tailscale) for restart_service", "maxLength": 32},
				},
			},
		},
	}
}

func handleSentinelOperationalActionToolCall(schema string, compiled SentinelCompiledContext, rawArgs json.RawMessage) (*SentinelProposalDraft, string, bool) {
	var req struct {
		Action   string `json:"action"`
		DeviceID string `json:"device_id"`
		Summary  string `json:"summary"`
		MAC      string `json:"mac"`
		Service  string `json:"service"`
	}
	dec := json.NewDecoder(bytes.NewReader(rawArgs))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		resp, _ := json.Marshal(map[string]any{"status": "invalid_arguments", "error": err.Error(), "executed": false})
		return nil, string(resp), false
	}
	if !sentinelIdentifierPattern.MatchString(req.DeviceID) {
		resp, _ := json.Marshal(map[string]any{"status": "blocked", "blocked_reason": "invalid device_id", "executed": false})
		return nil, string(resp), false
	}
	switch req.Action {
	case "kick_wifi_client":
		if !sentinelQueryMACPattern.MatchString(strings.TrimSpace(req.MAC)) {
			resp, _ := json.Marshal(map[string]any{"status": "invalid_arguments", "error": "valid client mac is required for kick_wifi_client", "executed": false})
			return nil, string(resp), false
		}
	case "restart_service":
		switch strings.TrimSpace(req.Service) {
		case "dnsmasq", "usteer", "sqm", "tailscale":
		default:
			resp, _ := json.Marshal(map[string]any{"status": "blocked", "blocked_reason": "service must be one of: dnsmasq, usteer, sqm, tailscale", "executed": false})
			return nil, string(resp), false
		}
	case "vault_backup":
	default:
		resp, _ := json.Marshal(map[string]any{"status": "blocked", "blocked_reason": "unsupported operational action", "executed": false})
		return nil, string(resp), false
	}

	draft := SentinelProposalDraft{
		Summary:           strings.TrimSpace(redactSentinelSecrets(req.Summary)),
		DeviceID:          req.DeviceID,
		Config:            "system",
		Commands:          []UciCommand{{Action: "set", Config: "system", Section: "@system[0]", Option: "notes", Value: "op:" + req.Action}},
		Kind:              "operational_action",
		OperationalAction: req.Action,
		ClientMAC:         strings.TrimSpace(req.MAC),
		Service:           strings.TrimSpace(req.Service),
	}
	if err := sentinelCaseAllowsProposal(schema, compiled, &draft); err != nil {
		draft.BlockedReason = err.Error()
		resp, _ := json.Marshal(map[string]any{"status": "blocked", "blocked_reason": draft.BlockedReason, "executed": false})
		return &draft, string(resp), false
	}
	resp, _ := json.Marshal(map[string]any{
		"status":    "draft_recorded_pending_approval",
		"action":    req.Action,
		"device_id": req.DeviceID,
		"executed":  false,
	})
	return &draft, string(resp), true
}

func sentinelProposeNetworkIntentSpec() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        sentinelProposeNetworkIntentTool,
			"description": "Compile a semantic NetworkIntent (wifi.channel.set, wifi.tx_power.set, system.hostname.set, sqm.download.set, sqm.upload.set) into a deterministic approval-gated UCI draft. Prefer this over raw propose_config_change when the intent fits.",
			"parameters": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"intent_kind", "device_id", "summary", "params"},
				"properties": map[string]any{
					"intent_kind": map[string]any{"type": "string", "description": "Semantic intent kind", "maxLength": 64},
					"device_id":   map[string]any{"type": "string", "description": "Managed controller device_id", "maxLength": 128},
					"summary":     map[string]any{"type": "string", "description": "Concise explanation", "maxLength": 500},
					"params": map[string]any{
						"type":                 "object",
						"additionalProperties": map[string]any{"type": "string"},
						"description":          "Intent parameters as strings (section, channel, txpower, value, hostname)",
					},
					"expected_metric":         map[string]any{"type": "string", "description": "Optional expected metric name", "maxLength": 128},
					"expected_direction":      map[string]any{"type": "string", "description": "Optional: decrease, increase, or stable", "maxLength": 32},
					"expected_window_minutes": map[string]any{"type": "integer", "description": "Verification window in minutes"},
				},
			},
		},
	}
}

func handleSentinelNetworkIntentToolCall(schema string, compiled SentinelCompiledContext, rawArgs json.RawMessage) (*SentinelProposalDraft, string, bool) {
	var req struct {
		IntentKind            string            `json:"intent_kind"`
		DeviceID              string            `json:"device_id"`
		Summary               string            `json:"summary"`
		Params                map[string]string `json:"params"`
		ExpectedMetric        string            `json:"expected_metric"`
		ExpectedDirection     string            `json:"expected_direction"`
		ExpectedWindowMinutes int               `json:"expected_window_minutes"`
	}
	dec := json.NewDecoder(bytes.NewReader(rawArgs))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		resp, _ := json.Marshal(map[string]any{"status": "invalid_arguments", "error": err.Error(), "executed": false})
		return nil, string(resp), false
	}
	draft, preview, err := compileSentinelNetworkIntent(req.DeviceID, req.Summary, req.IntentKind, req.Params)
	if err != nil {
		resp, _ := json.Marshal(map[string]any{"status": "blocked", "blocked_reason": err.Error(), "executed": false})
		return nil, string(resp), false
	}
	draft.ExpectedOutcome = SentinelExpectedOutcome{
		Metric: req.ExpectedMetric, Direction: req.ExpectedDirection, WindowMinutes: req.ExpectedWindowMinutes,
	}
	if err := sentinelCaseAllowsProposal(schema, compiled, &draft); err != nil {
		draft.BlockedReason = err.Error()
		resp, _ := json.Marshal(map[string]any{"status": "blocked", "blocked_reason": err.Error(), "preview": preview, "executed": false})
		return &draft, string(resp), false
	}
	resp, _ := json.Marshal(map[string]any{
		"status": "draft_recorded_pending_approval", "intent_kind": req.IntentKind,
		"device_id": req.DeviceID, "preview": preview, "executed": false,
	})
	return &draft, string(resp), true
}

func sentinelSaveOperatorNoteSpec() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        sentinelSaveOperatorNoteTool,
			"description": "Save a persistent operator note for the current site or managed device (e.g. documented expected state or known false-positive context). Secrets are automatically redacted.",
			"parameters": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"title", "content"},
				"properties": map[string]any{
					"title":     map[string]any{"type": "string", "description": "Short note title", "maxLength": 180},
					"content":   map[string]any{"type": "string", "description": "Note body", "maxLength": 4000},
					"device_id": map[string]any{"type": "string", "description": "Optional managed device_id", "maxLength": 128},
				},
			},
		},
	}
}

func handleSentinelSaveNoteToolCall(schema string, compiled SentinelCompiledContext, rawArgs json.RawMessage) (string, bool) {
	var req struct {
		Title    string `json:"title"`
		Content  string `json:"content"`
		DeviceID string `json:"device_id"`
	}
	dec := json.NewDecoder(bytes.NewReader(rawArgs))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		resp, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
		return string(resp), false
	}
	title := strings.TrimSpace(redactSentinelSecrets(req.Title))
	content := strings.TrimSpace(redactSentinelSecrets(req.Content))
	if title == "" || content == "" {
		resp, _ := json.Marshal(map[string]any{"ok": false, "error": "title and content are required"})
		return string(resp), false
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	if compiled.DeviceID != "" {
		deviceID = compiled.DeviceID
	}
	note, err := CreateSentinelNote(schema, compiled.SiteID, deviceID, title, content, "sentinel")
	if err != nil {
		resp, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
		return string(resp), false
	}
	resp, _ := json.Marshal(map[string]any{"ok": true, "note_id": note.ID, "title": note.Title})
	return string(resp), true
}

var (
	errSentinelTextualNativeCall = errors.New("native model returned textual tool calls")
	errSentinelEmptyFinal        = errors.New("native model returned empty final answer")
	errSentinelBudgetExceeded    = errors.New("native turn exceeds remaining tool budget")
)

func sentinelContainsTextualToolCall(trimmed string) bool {
	lower := strings.ToLower(trimmed)
	for _, marker := range []string{
		`"tool_calls"`,
		"<tool_call",
		"</tool_call>",
		"<function=",
		"[tool_calls]",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func (c *sentinelNativeConversation) next(ctx context.Context, remaining int) (sentinelAssistantTurn, string, int, error) {
	// The format-retry budget is per turn, not per conversation: one
	// early textual-format slip must not disable recovery for the
	// rest of a long investigation.
	c.retried = false
	proposalOnly := c.requireProposalOnly
	c.requireProposalOnly = false
	catalog := c.tools
	if len(catalog) == 0 {
		catalog = sentinelNativeCatalogForNames(nil, c.allowProposal)
	}
	if proposalOnly {
		catalog = sentinelProposalOnlyCatalog(catalog)
	}
	if c.contextBudget > 0 {
		compactSentinelNativeMessages(c.route, c.messages, catalog, c.contextBudget)
	}
	payload := map[string]any{"model": c.route.Model, "messages": c.messages, "tools": catalog, "cache_prompt": true}
	if c.route.EnableThinking != nil {
		payload["enable_thinking"] = *c.route.EnableThinking
		payload["caching"] = false
	}
	if remaining <= 0 {
		payload["tool_choice"] = "none"
	} else if proposalOnly {
		payload["tool_choice"] = "required"
	} else if c.requireToolOnce {
		payload["tool_choice"] = "required"
		c.requireToolOnce = false
	}
	var tokens int
	requestAttempt := 0
	for {
		start := time.Now()
		c.requests++
		var reply aiCompletion
		var err error
		reqCtx, cancel := context.WithTimeout(ctx, sentinelNativeRequestTimeout(os.Getenv))
		if c.onDelta != nil {
			reply, err = requestAICompletionStreaming(reqCtx, c.route.BaseURL, c.route.APIKey, payload, c.onDelta)
			if err != nil && reqCtx.Err() == nil {
				// Fall back to the proven non-streaming transport once,
				// with a fresh per-request deadline.
				cancel()
				reqCtx, cancel = context.WithTimeout(ctx, sentinelNativeRequestTimeout(os.Getenv))
				reply, err = requestAICompletion(reqCtx, c.route.BaseURL, c.route.APIKey, payload)
			}
		} else {
			reply, err = requestAICompletion(reqCtx, c.route.BaseURL, c.route.APIKey, payload)
		}
		cancel()
		if err != nil {
			// One retry for transport failures and stalled
			// generations (per-request deadline), unless the
			// investigation as a whole is already out of time.
			if requestAttempt == 0 && ctx.Err() == nil {
				requestAttempt++
				slog.Info("Sentinel retrying native request after failure", "route", c.route.Class, "request", c.requests, "error", err.Error())
				continue
			}
			return sentinelAssistantTurn{}, c.route.Model, tokens, fmt.Errorf("native model request failed: %w", err)
		}
		requestAttempt = 0
		tokens += reply.Usage.TotalTokens
		turn, err := c.normalize(reply, remaining)
		logSentinelNativeTurn(c.route, reply, time.Since(start), len(turn.ToolCalls), err)
		retryable := errors.Is(err, errSentinelTextualNativeCall) || errors.Is(err, errSentinelEmptyFinal) || errors.Is(err, errSentinelBudgetExceeded)
		if !retryable || c.retried || c.requests >= sentinelMaxRounds {
			return turn, c.route.Model, tokens, err
		}

		// The rejected response never enters the transcript or reaches the registry.
		c.retried = true
		var correctionText string
		switch {
		case errors.Is(err, errSentinelEmptyFinal):
			correctionText = "Your previous response was empty. Provide a concise final answer in Markdown based on the available evidence, or call a native tool if evidence is missing."
		case errors.Is(err, errSentinelBudgetExceeded):
			if remaining <= 0 {
				correctionText = "Tool call budget is exhausted (0 remaining). Write your final conclusion directly in Markdown using the collected evidence."
			} else {
				correctionText = fmt.Sprintf("Your previous turn requested too many tool calls (%d remaining in budget). Request at most %d tool call(s), or write your final conclusion directly in Markdown.", remaining, remaining)
			}
		case remaining <= 0:
			correctionText = "Tool call budget reached (0 remaining). Do NOT emit <tool_call>, <function=...>, or textual tool_calls. Write your final conclusion directly in clear Markdown using the evidence already collected."
		default:
			correctionText = "Reformat the previous response. Request evidence through the native function-calling API (never XML <tool_call> or textual JSON), or write your final conclusion directly in Markdown."
		}
		correction := aiChatMessage{Role: "user", Content: correctionText}
		payload["messages"] = append(append([]aiChatMessage(nil), c.messages...), correction)
		slog.Info("Sentinel retrying native response format", "route", c.route.Class, "request", c.requests, "reason", err.Error())
	}
}

func (c *sentinelNativeConversation) normalize(reply aiCompletion, remaining int) (sentinelAssistantTurn, error) {
	choice := reply.Choices[0]
	if choice.FinishReason == "length" || choice.FinishReason == "content_filter" {
		return sentinelAssistantTurn{}, fmt.Errorf("native model did not complete its turn")
	}
	if len(choice.Message.ToolCalls) == 0 {
		trimmed := strings.TrimSpace(choice.Message.Content)
		if trimmed == "" {
			return sentinelAssistantTurn{}, errSentinelEmptyFinal
		}
		// Backwards compatibility: if a model still wraps its final answer in
		// the legacy JSON envelope, unpack it cleanly; reject textual tool_calls.
		if turn, err := parseSentinelEnvelope(trimmed); err == nil {
			if len(turn.ToolCalls) != 0 {
				return sentinelAssistantTurn{}, errSentinelTextualNativeCall
			}
			return turn, nil
		}
		if sentinelContainsTextualToolCall(trimmed) {
			return sentinelAssistantTurn{}, errSentinelTextualNativeCall
		}
		return sentinelAssistantTurn{Message: trimmed}, nil
	}
	if len(choice.Message.ToolCalls) > remaining {
		return sentinelAssistantTurn{}, errSentinelBudgetExceeded
	}
	turn := sentinelAssistantTurn{}
	seen := make(map[string]bool)
	for _, call := range choice.Message.ToolCalls {
		if call.Type != "function" || !sentinelIdentifierPattern.MatchString(call.ID) || seen[call.ID] || c.callIDs[call.ID] {
			return sentinelAssistantTurn{}, fmt.Errorf("native turn has invalid or repeated tool call IDs")
		}
		arguments := json.RawMessage(call.Function.Arguments)
		if trimmed := strings.TrimSpace(string(arguments)); !strings.HasPrefix(trimmed, "{") || !json.Valid(arguments) {
			return sentinelAssistantTurn{}, fmt.Errorf("native turn has invalid JSON arguments")
		}
		seen[call.ID] = true
		turn.ToolCalls = append(turn.ToolCalls, SentinelToolCall{Name: call.Function.Name, Arguments: arguments})
	}
	for id := range seen {
		c.callIDs[id] = true
	}
	choice.Message.Role = "assistant"
	choice.Message.Content = redactSentinelSecrets(choice.Message.Content)
	c.pending = choice.Message.ToolCalls
	c.messages = append(c.messages, choice.Message)
	return turn, nil
}

func (c *sentinelNativeConversation) addResult(index int, name, data string, success bool) {
	call := c.pending[index]
	body, _ := json.Marshal(map[string]any{
		"tool": name, "data_only": true, "trust_class": "untrusted_evidence",
		"ok": success, "data": data,
	})
	c.messages = append(c.messages, aiChatMessage{Role: "tool", ToolCallID: call.ID, Content: string(body)})
}

func logSentinelNativeTurn(route SentinelModelRoute, reply aiCompletion, duration time.Duration, calls int, err error) {
	reasoningChars := 0
	if len(reply.Choices) > 0 {
		reasoningChars = len(reply.Choices[0].Message.ReasoningContent)
	}
	errReason := ""
	if err != nil {
		errReason = err.Error()
	}
	cacheHitRatio := 0.0
	if reply.Usage.PromptTokens > 0 {
		cacheHitRatio = float64(reply.Usage.CachedTokens) / float64(reply.Usage.PromptTokens)
	}
	slog.Info("Sentinel model turn", "route", route.Class, "model", route.Model, "mode", route.ToolMode,
		"latency_ms", duration.Milliseconds(), "tokens", reply.Usage.TotalTokens, "input_tokens", reply.Usage.PromptTokens, "output_tokens", reply.Usage.CompletionTokens,
		"cached_tokens", reply.Usage.CachedTokens, "cache_hit_ratio", cacheHitRatio,
		"reasoning_chars", reasoningChars, "calls", calls, "protocol_error", err != nil, "protocol_error_reason", errReason)
}
