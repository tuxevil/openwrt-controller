# Spec: Sentinel Harness v3 (Responsiveness, Deep Analysis & Guarded Actions)

## Objective

Upgrade Sentinel from a single-shot diagnostic assistant into a fast, deeply observable, and action-capable OpenWrt network operator tailored for `Qwen4-35B-A3B` (and compatible local models), while preserving the deterministic Safety Kernel and read-only MCP boundary.

## Tech Stack

- **Backend:** Go 1.26 (`openwrt-controller`), PostgreSQL 15, InfluxDB 2.7, `golang.org/x/sync/errgroup`
- **Frontend:** Vue 3 + Vite (`web/src/components/SentinelConversation.vue`, `web/src/components/ChatOpsTerminal.vue`)
- **LLM:** `github.com/openai/openai-go/v3` via LiteLLM → Unsloth Studio (`Qwen4-35B-A3B`)

## Commands

```bash
go vet ./...
go test -race ./...
cd web && npm test && npm run build
```

## Architecture & Phases

### Phase 1: Responsiveness
1. **Parallel Tool Execution:** Run prefetch tools (`CompileSentinelCaseContext`) and multi-tool model batches (`runSentinelInvestigationForCase`) concurrently with `errgroup`, reserving `SentinelToolBudget` deterministically before launch and preserving exact result ordering.
2. **Stable System Prompt Prefix:** Keep `sentinelNativeSystemPrompt()` concise and immutable across queries so `llama.cpp` KV prefix cache hits across conversations.
3. **Live Run Progress:** Add `progress` status updates on `sentinel_runs` (`"Compilando contexto..."`, `"Ejecutando herramientas..."`, `"Analizando (ronda N)..."`, `"Completado"`) surfaced in `GET /api/sentinel/runs/{run_id}` and rendered in `SentinelConversation.vue` and `ChatOpsTerminal.vue`.

### Phase 2: Analysis Capabilities
1. **`query_telemetry_history`:** Read-only InfluxDB tool querying `device_metrics` and `starlink_health` over `1h`, `6h`, `24h`, or `7d` (returning min/avg/max/latest + downsampled points).
2. **`get_device_drift`:** Read-only UCI desired-vs-observed comparison reusing shared drift logic.
3. **`get_wifi_survey_summary`:** Read-only summary of recent `wifi_surveys` and `wifi_survey_points` for the site.
4. **Tailscale & SQM/CAKE in `get_wan_health`:** Parse `tailscale status --json` (backend state, peers, direct vs DERP) and `tc -s qdisc` (CAKE drops/overlimits) on gateways.
5. **`save_operator_note` (internal harness tool):** Allow Sentinel to persist site/device-scoped `sentinel_notes` (secret-redacted, `created_by="sentinel"`), excluded from `/api/sentinel/mcp`.

### Phase 3: Action Capabilities
1. **`DeviceChangeSet` Compilation:** `ApproveSentinelProposal` compiles supported namespaces (`system`, `dhcp`, `firewall`, `dropbear`, `sqm`) into durable `DeviceChangeSet`s with `ConfirmationLocalAuto`, keeping `wireless` on `QueueDeviceOperation`.
2. **R2 Operational Actions (`propose_operational_action`):** Approval-gated internal tool for `kick_wifi_client`, allowlisted `restart_service` (`dnsmasq`, `usteer`, `sqm`, `tailscale`), and `vault_backup`. Never auto-executed without human approval.
3. **Post-Change Verifier:** Capture pre-change baseline on proposal approval and run a delayed deterministic verification check recording `SUCCESS`, `NEUTRAL`, or `REGRESSION`.
4. **Proactive Incident Triage:** Attach a deterministic diagnostic snapshot (`get_rf_spectrum` / `ping_host`) to `OpenIncident` for `HIGH`/`CRITICAL` alerts before queuing the LLM.

## Boundaries

- **Always:** Run `go vet ./...`, `go test -race ./...`, and `cd web && npm test && npm run build`; preserve `/api/sentinel/mcp` read-only surface; enforce Safety Kernel and secret redaction.
- **Never:** Expose mutating tools on `/api/sentinel/mcp`; allow arbitrary shell execution; auto-execute R2/R3/R4 actions without human approval.
