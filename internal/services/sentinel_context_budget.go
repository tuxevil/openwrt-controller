package services

import (
	"encoding/json"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	sentinelDefaultContextBudget        = 16384
	sentinelMinContextBudget            = 4096
	sentinelOutputTokenReserve          = 2048
	sentinelDefaultCompiledContextCap   = 16384
	sentinelDefaultInvestigationTimeout = 180 * time.Second
	sentinelMinInvestigationTimeout     = 30 * time.Second
	sentinelMaxInvestigationTimeout     = 900 * time.Second
)

func sentinelInvestigationTimeout(getenv func(string) string) time.Duration {
	if getenv == nil {
		getenv = os.Getenv
	}
	raw := strings.TrimSpace(getenv("SENTINEL_INVESTIGATION_TIMEOUT_SECONDS"))
	if raw == "" {
		return sentinelDefaultInvestigationTimeout
	}
	secs, err := strconv.Atoi(raw)
	if err != nil || secs <= 0 {
		return sentinelDefaultInvestigationTimeout
	}
	d := time.Duration(secs) * time.Second
	if d < sentinelMinInvestigationTimeout {
		return sentinelMinInvestigationTimeout
	}
	if d > sentinelMaxInvestigationTimeout {
		return sentinelMaxInvestigationTimeout
	}
	return d
}

func sentinelCompiledContextBudget(contextBudget int, catalog []map[string]any, systemPrompt string) int {
	maxCompiled := contextBudget - sentinelOutputTokenReserve - estimateSentinelCatalogTokens(catalog) - estimateSentinelTokens(systemPrompt) - 512
	if maxCompiled > sentinelDefaultCompiledContextCap {
		maxCompiled = sentinelDefaultCompiledContextCap
	}
	if maxCompiled < 1024 {
		maxCompiled = 1024
	}
	return maxCompiled
}

func sentinelContextBudgetForClass(class SentinelReasoningClass, getenv func(string) string) int {
	if getenv == nil {
		getenv = os.Getenv
	}
	prefix, err := sentinelReasoningEnvPrefix(class)
	if err != nil {
		return sentinelDefaultContextBudget
	}
	raw := strings.TrimSpace(getenv(prefix + "_CONTEXT_BUDGET"))
	if raw == "" {
		return sentinelDefaultContextBudget
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return sentinelDefaultContextBudget
	}
	if parsed < sentinelMinContextBudget {
		return sentinelMinContextBudget
	}
	return parsed
}

func estimateSentinelTokens(s string) int {
	if len(s) == 0 {
		return 0
	}
	return (len(s) + 3) / 4
}

func estimateSentinelCatalogTokens(tools []map[string]any) int {
	if len(tools) == 0 {
		return 0
	}
	encoded, err := json.Marshal(tools)
	if err != nil {
		return 0
	}
	return estimateSentinelTokens(string(encoded))
}

func estimateSentinelMessagesTokens(messages []aiChatMessage) int {
	total := 0
	for _, msg := range messages {
		total += 8 + estimateSentinelTokens(msg.Content)
		for _, tc := range msg.ToolCalls {
			total += 12 + estimateSentinelTokens(tc.Function.Name) + estimateSentinelTokens(tc.Function.Arguments)
		}
	}
	return total
}

func compactSentinelCompiledContext(compiled *SentinelCompiledContext, maxContextTokens int) (int, int, int) {
	if compiled == nil || maxContextTokens <= 0 {
		return 0, 0, 0
	}
	before := estimateSentinelTokens(renderSentinelCompiledContext(*compiled))
	if before <= maxContextTokens {
		return before, before, 0
	}

	compacted := 0
	current := before

	// Pass 1: compact oldest historical_evidence items while preserving metadata/provenance.
	for i := range compiled.Items {
		if current <= maxContextTokens {
			break
		}
		if compiled.Items[i].Kind != "historical_evidence" {
			continue
		}
		origLen := len(compiled.Items[i].Data)
		if origLen <= 180 {
			continue
		}
		stub, _ := json.Marshal(map[string]any{
			"compacted":      true,
			"original_bytes": origLen,
			"note":           "historical evidence compacted to fit context budget; provenance preserved",
		})
		compiled.Items[i].Data = stub
		compacted++
		current = estimateSentinelTokens(renderSentinelCompiledContext(*compiled))
	}

	// Pass 2: compact older conversation_message items (keep the latest turn intact).
	convIndices := make([]int, 0)
	for i := range compiled.Items {
		if compiled.Items[i].Kind == "conversation_message" {
			convIndices = append(convIndices, i)
		}
	}
	compactLimit := len(convIndices) - 1
	for k := 0; k < compactLimit && current > maxContextTokens; k++ {
		idx := convIndices[k]
		origLen := len(compiled.Items[idx].Data)
		if origLen <= 220 {
			continue
		}
		var payload map[string]string
		role := "context"
		preview := ""
		if json.Unmarshal(compiled.Items[idx].Data, &payload) == nil {
			if payload["role"] != "" {
				role = payload["role"]
			}
			preview = payload["content"]
			if len(preview) > 160 {
				preview = preview[:160] + "..."
			}
		}
		stub, _ := json.Marshal(map[string]any{
			"role":           role,
			"compacted":      true,
			"original_bytes": origLen,
			"preview":        preview,
		})
		compiled.Items[idx].Data = stub
		compacted++
		current = estimateSentinelTokens(renderSentinelCompiledContext(*compiled))
	}

	// Pass 3: if still over budget, trim the largest oversized live_observation
	// payloads first so small, high-signal tool outputs (e.g. get_adguard_stats)
	// are preserved while giant snapshots (e.g. get_device_status) yield space.
	for current > maxContextTokens {
		largestIdx := -1
		largestLen := 1500
		for i := range compiled.Items {
			if compiled.Items[i].Kind != "live_observation" {
				continue
			}
			if strings.Contains(string(compiled.Items[i].Data), `"compacted":true`) {
				continue
			}
			if len(compiled.Items[i].Data) > largestLen {
				largestLen = len(compiled.Items[i].Data)
				largestIdx = i
			}
		}
		if largestIdx < 0 {
			break
		}
		origLen := len(compiled.Items[largestIdx].Data)
		preview := string(compiled.Items[largestIdx].Data)
		if len(preview) > 1200 {
			preview = preview[:1200] + "..."
		}
		stub, _ := json.Marshal(map[string]any{
			"compacted":      true,
			"original_bytes": origLen,
			"preview":        preview,
		})
		compiled.Items[largestIdx].Data = stub
		compacted++
		current = estimateSentinelTokens(renderSentinelCompiledContext(*compiled))
	}

	if compacted > 0 {
		compiled.Warnings = append(compiled.Warnings, "context compacted to stay within model token budget")
		slog.Info("Sentinel context compacted",
			"stage", "compiled_context",
			"case", compiled.CaseID,
			"before_tokens", before,
			"after_tokens", current,
			"compacted_items", compacted,
		)
	}
	return before, current, compacted
}

// compactSentinelNativeMessages is the single deliberate exception
// to the append-only history rule: it rewrites earlier tool results
// ONLY when the conversation exceeds its token budget (hard limit;
// the server context would overflow otherwise). In normal loops it
// never fires, preserving the byte-stable prefix llama.cpp's slot
// cache depends on.
func compactSentinelNativeMessages(route SentinelModelRoute, messages []aiChatMessage, catalog []map[string]any, budgetTokens int) (int, int, int) {
	if budgetTokens <= 0 || len(messages) <= 3 {
		return 0, 0, 0
	}
	catalogTokens := estimateSentinelCatalogTokens(catalog)
	available := budgetTokens - sentinelOutputTokenReserve - catalogTokens
	if available < 1024 {
		available = 1024
	}
	before := estimateSentinelMessagesTokens(messages)
	if before <= available {
		return before, before, 0
	}

	// Find the start of the most recent assistant tool-calling round so we NEVER
	// compact the latest round's tool outputs.
	lastRoundStart := len(messages)
	for i := len(messages) - 1; i >= 2; i-- {
		if messages[i].Role == "assistant" {
			lastRoundStart = i
			break
		}
	}

	compacted := 0
	current := before
	for i := 2; i < lastRoundStart && current > available; i++ {
		if messages[i].Role != "tool" {
			continue
		}
		origLen := len(messages[i].Content)
		if origLen <= 260 {
			continue
		}
		var env map[string]any
		toolName := "unknown"
		okVal := true
		if json.Unmarshal([]byte(messages[i].Content), &env) == nil {
			if c, exists := env["compacted"].(bool); exists && c {
				continue
			}
			if name, ok := env["tool"].(string); ok && name != "" {
				toolName = name
			}
			if okField, ok := env["ok"].(bool); ok {
				okVal = okField
			}
		}
		stub, _ := json.Marshal(map[string]any{
			"tool":           toolName,
			"data_only":      true,
			"trust_class":    "untrusted_evidence",
			"ok":             okVal,
			"compacted":      true,
			"original_bytes": origLen,
			"note":           "earlier-round tool output compacted to fit model context budget",
		})
		messages[i].Content = string(stub)
		compacted++
		current = estimateSentinelMessagesTokens(messages)
	}

	if compacted > 0 {
		slog.Info("Sentinel context compacted",
			"stage", "native_messages",
			"route", route.Class,
			"model", route.Model,
			"before_tokens", before,
			"after_tokens", current,
			"compacted_messages", compacted,
		)
	}
	return before, current, compacted
}
