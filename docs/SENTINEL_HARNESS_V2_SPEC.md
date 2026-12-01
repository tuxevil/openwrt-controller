# Spec: Sentinel Harness v2 (SLM-first)

## Objective

Hardening the embedded Go harness of Sentinel for local small language models (`gemma4:e4b` and similar 4B–12B models) to eliminate the failure modes observed in production:

1. **100% final-turn format retries in `deep_rca`** (`native model returned non-JSON final answer`), wasting 6–18s and 8k–14k tokens per investigation.
2. **Oversized base prompts (~4,830+ input tokens before any tool result)** caused by sending all 23 read-only tool schemas on every turn.
3. **Unbacked / evasive answers in `routine` chat** (e.g., generic fabricated status reports with 0 tool calls, or false refusals to run `run_iperf3_test` when asked in natural Spanish like *"mide la velocidad al nodo uapmesh"*).
4. **Unbounded context growth across multi-turn investigations**, mixed English/Spanish outputs on automated incidents despite `SENTINEL_DEFAULT_LANGUAGE=es`, stale `RUNNING` rows in `sentinel_runs`, and a hand-rolled HTTP completion client.

## Tech Stack

- **Language:** Go 1.26 (`openwrt-controller` single binary, offline-first)
- **LLM transport:** Official `github.com/openai/openai-go/v3` with custom `option.WithHTTPClient(offgridAIClient)` for off-grid private-IP / no-redirect / no-proxy enforcement, plus extra fields (`enable_thinking`, `caching: false`)
- **MCP surface:** `github.com/modelcontextprotocol/go-sdk` (read-only surface preserved intact)
- **Persistence:** PostgreSQL (`tenant_*.sentinel_*` tables, **no schema migrations required**)

## Commands

```bash
go vet ./...
go test -race ./internal/services/... -run 'TestSentinel|TestAI'
go test -race ./internal/api/handlers/... -run TestSentinel
go test -race ./...
go build -o /tmp/opencode/openwrt-controller-check ./cmd/openwrt-controller
```

## Project Structure

- `docs/SENTINEL_HARNESS_V2_SPEC.md` — Living specification and implementation plan
- `docs/SENTINEL_MODEL_ROUTING.md` — Updated operator documentation (budget env vars, native tool contract, `propose_config_change`)
- `internal/services/sentinel_native_tools.go` — Native tool-calling driver, clean Markdown final-turn contract, `propose_config_change` internal draft tool
- `internal/services/sentinel_tool_router.go` — Deterministic domain-based tool router (4–10 tools per turn)
- `internal/services/sentinel_context_budget.go` — Per-route context token estimator and deterministic compaction preserving provenance
- `internal/services/sentinel_case_context.go` — Natural-language active probe triggers, general health report prefetch, context budget integration
- `internal/services/sentinel_case_investigation.go` — Proposal tool handling, zero-evidence diagnostic nudge, automated-case language enforcement
- `internal/services/sentinel_store.go` — Startup recovery of stale `RUNNING`/`QUEUED` `sentinel_runs` (>15 min)
- `internal/services/ai_engine.go` — Official `openai-go/v3` transport with off-grid `http.Client`, retries, and isolated `reasoning_content` telemetry
- `internal/services/sentinel_*_test.go` — Table-driven unit & integration tests (with `httptest.NewServer`)

## Architecture Decisions

1. **Clean final-turn contract in `native_tools`:**
   - When the model returns no `tool_calls`, clean text/Markdown is accepted directly as the final answer (0 retries).
   - Legacy JSON envelopes (`{"message":"...","proposal":...}`) remain unpacked transparently for backwards compatibility.
   - Retry once only if `content` is empty or contains textual `"tool_calls"` trying to bypass native function calling.
2. **Proposals as an internal harness tool (`propose_config_change`):**
   - Exposed only in the internal `native_tools` catalog (and only for `deep_rca` or queries expressing remediation/change intent); **never** exposed on `/api/sentinel/mcp`.
   - Calls `validateSentinelProposal` + `sentinelCaseAllowsProposal` immediately; never executes router mutations. Returns structured status (`draft_recorded_pending_approval` or `blocked`) to the model.
3. **Deterministic Domain Tool Router:**
   - Selects 4–10 relevant tools based on query, Case source/title, and applicable `TRUSTED` skills.
   - Multi-domain union when a query spans domains; balanced fallback (~10 core tools) when no domain matches.
   - `sentinelToolRegistry` remains the enforcement point for scope, budgets, and `side_effect_class`.
4. **Deterministic Context Budgeter & Compaction:**
   - Configurable via `SENTINEL_ROUTINE_CONTEXT_BUDGET` and `SENTINEL_DEEP_RCA_CONTEXT_BUDGET` (default `16384` tokens, output reserve `2048`).
   - Compacts oldest `historical_evidence`, old `conversation_message`, and earlier-round `role:"tool"` messages first while preserving `evidence_id`, `tool`, `trust_class`, `"compacted": true`, and leaving the latest round and persisted DB evidence untouched.
   - Emits structured `slog` event `Sentinel context compacted`.
5. **Official `openai-go/v3` SDK Transport:**
   - Replaces raw JSON/HTTP request boilerplate in `ai_engine.go` using `openai.NewClient(...)` with `option.WithBaseURL`, `option.WithAPIKey`, `option.WithHTTPClient`, `option.WithMaxRetries(1)`, and `option.WithJSONSet` for `enable_thinking` / `caching`.
   - Preserves `offgridAIClient` (private/loopback IP dialing, no redirects, no proxies) strictly when `SENTINEL_OFFGRID=true`.
   - Captures `reasoning_content` via `RawJSON()` / `ExtraFields` only for telemetry/logging, never mixing it into `content`.
6. **Operational hygiene:**
   - Automated Cases (`source != "operator_chat"`) honor `SENTINEL_DEFAULT_LANGUAGE` unconditionally so English alert titles never override Spanish output.
   - Stale `sentinel_runs` (`status IN ('RUNNING','QUEUED')` older than 15 minutes) are reconciled to `FAILED` on startup.
   - Production deployment note: align `SENTINEL_CURATION_MODEL` and `SENTINEL_FRONTIER_MODEL` from `gemma4:e2b` to `gemma4:e4b`.

## Testing Strategy

- TDD (`red-green-refactor`) per task using standard Go `testing` and `httptest.NewServer`.
- Mandatory `-race` detector on all Sentinel and AI tests.
- Dedicated regression tests for every observed production failure:
  - Plain Markdown final answer in `native_tools` (0 retries).
  - `propose_config_change` valid draft, blocked `network` config, blocked credential option, out-of-scope device, and exclusion from MCP catalog.
  - Domain routing subsets + token reduction measurement vs full 23-tool catalog.
  - `"mide la velocidad al nodo uapmesh"` -> active probe trigger.
  - `"dame un reporte del estado de la red"` -> 4-tool general health prefetch.
  - Zero-evidence diagnostic query -> one-shot `tool_choice="required"` nudge.
  - Context compaction preserving provenance and last round.
  - Automated incident in English with `SENTINEL_DEFAULT_LANGUAGE=es` -> Spanish directive.
  - `openai-go/v3` round-trip, `enable_thinking`/`caching:false` JSON fields, `reasoning_content` isolation, off-grid private-IP guard, and 502/503 single retry.

## Boundaries

- **Always:** Run `go vet ./...` and `go test -race ./...`; preserve `legacy_json` and `/api/sentinel/mcp`; enforce Safety Kernel boundaries and secret redaction.
- **Ask first:** Production deployment / restarting `openwrt-controller.service`; editing `/etc/openwrt-controller/*` or `.env` on host.
- **Never:** Expose `propose_config_change` on MCP; enable automatic mutation execution; modify OpenWrt routers during this work; touch unrelated untracked files.

## Success Criteria

- [x] `protocol_error` on valid Markdown final answers in `native_tools` drops to 0% (0 retries).
- [x] `propose_config_change` works natively with full Safety Kernel validation and is absent from `/api/sentinel/mcp`.
- [x] Default domain-routed tool catalog reduces Turn 1 tool-schema prompt size by >= 50% compared to all 23 tools.
- [x] Natural Spanish speed/probe queries trigger active-probe handling; general status queries prefetch real telemetry; zero-evidence diagnostic turns trigger one-shot `tool_choice="required"` nudge.
- [x] Context budgeter enforces route budgets and logs `Sentinel context compacted` without losing `evidence_id` or last-round data.
- [x] Automated Cases honor `SENTINEL_DEFAULT_LANGUAGE=es`; stale `sentinel_runs` recover on startup; `ai_engine.go` runs on official `openai-go/v3` with off-grid transport preserved.
- [x] Full `go vet ./...`, `go test -race ./...`, and `go build ./cmd/openwrt-controller` pass cleanly.

---

## Implementation Plan

### Phase 1: Native Contract & Declarative Proposal Tool
- **Task 1.1:** Accept clean Markdown/text on `native_tools` final turn without retrying; keep legacy JSON unpacking and textual `tool_calls` rejection.
- **Task 1.2:** Add internal `propose_config_change` native tool wired to `validateSentinelProposal` + `sentinelCaseAllowsProposal`, excluded from MCP.
- **Checkpoint 1:** `go test -race ./internal/services/... ./internal/api/handlers/...` green.

### Phase 2: Domain Tool Router & Query Coverage
- **Task 2.1:** Implement deterministic domain tool router (`sentinel_tool_router.go`) + tests and wire into `sentinelNativeConversation`.
- **Task 2.2:** Expand natural active-probe triggers, add general health report prefetch, and add zero-evidence diagnostic nudge.
- **Checkpoint 2:** Tests green + verified >= 50% reduction in tool-schema payload size.

### Phase 3: Context Budget, `openai-go/v3` Transport & Operational Hygiene
- **Task 3.1:** Implement context budget estimator and deterministic compaction (`sentinel_context_budget.go`) integrated into `CompileSentinelCaseContext` and `sentinelNativeConversation`.
- **Task 3.2:** Migrate `ai_engine.go` to `github.com/openai/openai-go/v3` (preserving `offgridAIClient`, `enable_thinking`, `caching: false`, `reasoning_content` isolation, 1 retry on transient 429/502/503), enforce `SENTINEL_DEFAULT_LANGUAGE` on automated Cases, add startup stale-run recovery, and update `docs/SENTINEL_MODEL_ROUTING.md` + `.env.example`.
- **Checkpoint 3:** Full `go vet ./...`, `go test -race ./...`, and binary build pass.
