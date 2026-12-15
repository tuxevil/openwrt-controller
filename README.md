# OMEGA OpenWrt Controller

[![CI](https://github.com/tuxevil/openwrt-controller/actions/workflows/ci.yml/badge.svg)](https://github.com/tuxevil/openwrt-controller/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8.svg?logo=go&logoColor=white)](go.mod)
[![Vue](https://img.shields.io/badge/Vue-3-42b883.svg?logo=vuedotjs&logoColor=white)](web/package.json)

OMEGA is a self-hosted control plane for OpenWrt fleets. It combines declarative site configuration, tenant isolation, device telemetry, secure SSH operations, topology visibility and staged rollout safeguards in one Go backend and Vue dashboard, with an embedded AI network operator (Sentinel) that investigates incidents from controller evidence under operator approval.

> **Status: Beta.** The project is suitable for controlled deployments. API and database contracts may change before a stable release. Read the [security checklist](SECURITY.md) before exposing a controller publicly.

## What It Provides

- **Fleet control:** site templates rendered by device role, UCI import, WLAN roaming settings, DHCP, DNS, firewall, SQM (including CAKE `layer_cake` diffserv4), SD-WAN (mwan3) and multi-WAN failover.
- **Safe operations:** read-only previews, synchronous Vault backups, explicit rollout confirmation, health checks and rollback-protected UCI batches, including commit-confirmed changes with automatic rollback on failed post-checks.
- **Device lifecycle:** first enrollment with a site key, per-device token handoff, telemetry heartbeat and procd-based agent operation. The agent supports OpenWrt 25.x (`apk` package detection) and collects DHCP leases from dnsmasq with an `ubus` fallback. Agent updates can be Ed25519-signed ([AGENT_SIGNING.md](docs/AGENT_SIGNING.md)).
- **Visibility:** CPU, memory, link and client telemetry, Starlink health, configuration drift, mesh benchmarks, hierarchical topology and flow radar.
- **WiFi surveys and maps:** survey PWA with live GPS capture, offline drone orthophoto (KMZ) and floorplan basemaps, IDW heatmaps, per-survey AP position snapshots, and runtime CARTO basemap configuration (`CARTO_API_KEY`) for the site and global maps.
- **Security boundaries:** PostgreSQL schema isolation per tenant, JWT/RBAC, audited privileged actions, SSH host-key TOFU and constrained UCI command namespaces.
- **Optional services:** WireGuard mesh, Tailscale/Headscale mesh with a commit-confirmed rollback guard, FreeRADIUS, Threat Shield, packet capture, iperf3, webhooks and Prometheus `/metrics`.

## Sentinel: Embedded AI Operator

Sentinel is OMEGA's evidence-driven network operator. It runs inside the controller, queries trusted controller data through a typed tool registry (never raw SQL or shell), and keeps model intelligence separated from execution authority: changes are proposed, previewed and applied only after operator approval.

- **Local-first model routing:** reasoning classes (`routine`, `deep_rca`, `curation`, `frontier_escalation`) map to OpenAI-compatible endpoints, so small local models can run routine investigations off-grid. Configure routes with `SENTINEL_ROUTINE_*` / `SENTINEL_DEEP_RCA_*` / `SENTINEL_CURATION_*` / `SENTINEL_FRONTIER_*` variables (see [.env.example](.env.example) and [Sentinel model routing](docs/SENTINEL_MODEL_ROUTING.md)).
- **Harness v2–v4:** native tool-calling with per-turn format retry, domain tool routing, context compaction, parallel and cached tool results, investigation timeouts, live SSE token streaming to the operator console, and prompt-cache-stable prefixes.
- **Deep read-only analysis:** timeline, anomaly, topology-path, packet-summary, backup-diff and episodic-recall tools, plus diagnostic probes (ping, traceroute, iperf3), AdGuardHome DNS stats/querylog (`SENTINEL_ADGUARD_*`), and offline MAC vendor (OUI) lookup.
- **Guarded autonomy:** `OBSERVE` / `ASSIST` / `GUARDED` reaction policies (`SENTINEL_AUTONOMY_MODE`, default `assist`). In guarded mode, approved R2 operational actions execute for real, post-change verifications are persisted, and regressions raise notifications.
- **Semantic intents:** a `NetworkIntent` compiler turns operator intent into a previewable change set with dry-run diff and invariant checks before anything is applied.
- **Follow-through:** unresolved serious cases automatically get a bounded follow-up investigation (`SENTINEL_SOLUTION_FOLLOWTHROUGH`, 900s default budget) until a proposal converges or the budget is exhausted.
- **Operator console:** fullscreen TUI console with widgets inspector, safe Markdown rendering, alerts inbox (notifications are no longer auto-acked), and archive/restore/delete for operator conversations.
- **Notifications outbox:** Sentinel attention events are delivered to the browser dashboard and optionally to Home Assistant (`SENTINEL_HA_WEBHOOK_URL` or `HOMEASSISTANT_URL`/`HOMEASSISTANT_TOKEN`), with Telegram as an optional fallback.
- **MCP endpoint:** external agents (OpenClaw, Hermes, …) can call the 23 read-only Sentinel tools plus `list_cases` and `ask_sentinel` over `/api/sentinel/mcp` with per-client identities. See [Sentinel MCP clients](docs/SENTINEL_MCP_CLIENTS.md).
- **Learning (opt-in):** episodic cases can be curated into learned memories and draft skills (`SENTINEL_AUTO_CURATION`), kept separate from authoritative controller state. See [Sentinel learning](docs/SENTINEL_LEARNING.md).

Sentinel settings and credentials are covered in [AI_ENGINE.md](docs/AI_ENGINE.md); the long-term/off-grid design is in [SENTINEL_OFFGRID_PLAN.md](docs/SENTINEL_OFFGRID_PLAN.md) and the operator cheatsheet for small local models is [SLM_OPERATOR_CHEATSHEET.md](docs/SLM_OPERATOR_CHEATSHEET.md).

## Architecture At A Glance

```text
Vue SPA  <---- REST / WebSocket / JWT ---->  Go controller
                                                |-- PostgreSQL: tenants, sites, desired state
                                                |-- InfluxDB: telemetry and benchmarks
                                                |-- FreeRADIUS (optional)
                                                |-- Sentinel (LLM routing + tool registry)
                                                |-- MCP endpoint (/api/sentinel/mcp)
                                                |-- SSH / WireGuard / HTTPS
                                                         |
                                              OpenWrt devices + nerve-agent
```

The production backend can run as a native systemd service. Docker Compose is the supported local and all-in-one deployment path, and `docker-compose.coolify.yml` is the production stack for Coolify-hosted deployments behind a reverse proxy (TLS terminated by the proxy). See [architecture](docs/ARCHITECTURE.md) for boundaries and data flows.

## Quick Start

### Requirements

- Linux host
- Docker Engine and Docker Compose v2
- Network reachability from OpenWrt devices to the controller
- OpenSSL for generating local secrets

### Start The Local Stack

```bash
git clone https://github.com/tuxevil/openwrt-controller.git
cd openwrt-controller
cp .env.example .env
```

Set strong values for `POSTGRES_PASSWORD`, `INFLUXDB_PASSWORD`, `INFLUX_TOKEN` and `JWT_SECRET` in `.env`, then:

```bash
chmod 600 .env
docker compose --env-file .env up -d
docker compose logs -f openwrt-controller
```

Open `http://localhost:3000`. The initial administrator password is generated and logged on first boot unless `SUPERADMIN_DEFAULT_PASSWORD` is set.

The `.env.example` file documents the optional Sentinel, Home Assistant, AdGuardHome and CARTO variables. For a Coolify production deployment (no published host ports, secrets injected by Coolify, TLS terminated by its proxy), follow [COOLIFY.md](COOLIFY.md) and use `docker-compose.coolify.yml` instead.

### Adopt A Device

1. Create a site in the dashboard and copy its site key.
2. Install the agent and configure its controller URL and site key, or bake `devices/99-nerve-center-bootstrap` into an OpenWrt Image Builder profile.
3. Start the procd agent on the device.
4. Adopt the pending device in the dashboard.

The first configuration pull transfers a per-device token. Later configuration and telemetry requests use that token. Follow the [device agent guide](docs/DEVICE_AGENT.md) for exact field and endpoint behavior.

## Documentation

The README is intentionally an entry point. Detailed operational material lives in `docs/`:

| Guide | Purpose |
|---|---|
| [Documentation index](docs/README.md) | Map of project documentation and source references |
| [Architecture](docs/ARCHITECTURE.md) | Components, tenant boundaries and data flows |
| [Deployment](docs/DEPLOYMENT.md) | Docker, native systemd and production preparation |
| [Coolify deployment](COOLIFY.md) | Production stack behind Coolify's reverse proxy |
| [Operations](docs/OPERATIONS.md) | Preview, backup, rollout, rollback and health procedures |
| [Security model](docs/SECURITY_MODEL.md) | Authentication, authorization, secrets and threat boundaries |
| [Device agent](docs/DEVICE_AGENT.md) | Enrollment, tokens, telemetry and OpenWrt installation |
| [Device enrollment](docs/DEVICE_ENROLLMENT.md) | Site enrollment tokens vs. per-device tokens |
| [Agent update signing](docs/AGENT_SIGNING.md) | Ed25519-signed agent updates |
| [Agent config guard](docs/AGENT_CONFIG_GUARD.md) | Commit-confirmed protection for `/etc/nerve/agent.conf` |
| [Commit-confirmed lab](docs/COMMIT_CONFIRMED_LAB.md) | Disposable-node experiments for commit-confirmed changes |
| [Sentinel architecture](docs/SENTINEL_ARCHITECTURE.md) | Sentinel as an approval-gated OpenWrt operator |
| [Sentinel harness v2](docs/SENTINEL_HARNESS_V2_SPEC.md) | SLM-first harness hardening and failure modes |
| [Sentinel harness v3](docs/SENTINEL_HARNESS_V3_SPEC.md) | Responsiveness, deep analysis and guarded actions |
| [Sentinel harness v4](docs/SENTINEL_HARNESS_V4_SPEC.md) | Outbox, R2 actions, verifications and NetworkIntent |
| [Sentinel model routing](docs/SENTINEL_MODEL_ROUTING.md) | Local-first reasoning classes and routes |
| [Sentinel MCP clients](docs/SENTINEL_MCP_CLIENTS.md) | Connect OpenClaw/Hermes to `/api/sentinel/mcp` |
| [Sentinel learning](docs/SENTINEL_LEARNING.md) | Episodic cases, learned memories and procedural skills |
| [Sentinel identity & trust](docs/SENTINEL_IDENTITY_TRUST_SPEC.md) | Node/client labels and trusted operator endpoints |
| [Sentinel SLM references](docs/SENTINEL_SLM_REFERENCES.md) | Small-model harness references and budgets |
| [Sentinel off-grid plan](docs/SENTINEL_OFFGRID_PLAN.md) | Resident Sentinel for off-grid homelabs (plan) |
| [SLM operator cheatsheet](docs/SLM_OPERATOR_CHEATSHEET.md) | Bounded local-model operating guide and system prompt |
| [AI engine](docs/AI_ENGINE.md) | OpenAI-compatible provider configuration and encrypted keys |
| [Testing](docs/TESTING.md) | Quality gates, integration tests and safe local verification |
| [API reference](openapi.yaml) | OpenAPI 3.1 endpoint contract (core fleet endpoints) |
| [Contributing](CONTRIBUTING.md) | Development workflow and repository conventions |
| [Security policy](SECURITY.md) | Private vulnerability reporting and operator checklist |

## Development

```bash
go mod download
go test -race -count=1 ./...
go vet ./...
go build -o /tmp/openwrt-controller ./cmd/openwrt-controller

npm --prefix web ci
npm --prefix web test -- --run
npm --prefix web run build
```

Run the full contract checks before opening a change:

```bash
docker compose config --quiet
sh -n devices/agent.sh devices/99-nerve-center-bootstrap
devices/agent_contract_test.sh
devices/agent_log_collection_test.sh
git diff --check
```

Database migration tests are opt-in and use a disposable database URL:

```bash
DATABASE_URL_TEST=postgres://... OPENWRT_INTEGRATION_DB=1 \
  go test ./internal/database -run Migration -count=1
```

## Project Layout

```text
cmd/                    Executables; openwrt-controller is the production binary
internal/api/           HTTP routes, handlers, middleware and SPA serving
internal/authtickets/   Single-use WebSocket tickets (JWT never in URLs)
internal/database/      PostgreSQL migrations/queries and InfluxDB client
internal/metrics/       Prometheus registry and HTTP metrics
internal/orchestrator/  SSH, host keys, UCI execution and VPN operations
internal/rolloutworker/ Staged rollout execution worker
internal/secrets/       Shared secret loading helpers
internal/services/      Desired state, telemetry, Sentinel, benchmarks and workers
internal/models/        Shared domain structures
web/                    Vue 3 + Vite dashboard (incl. Sentinel console and survey PWA)
devices/                OpenWrt agent, bootstrap, signing and config-guard scripts
docs/                   Detailed project documentation
```

## Support And Contributions

Use [GitHub Issues](https://github.com/tuxevil/openwrt-controller/issues) for reproducible non-security bugs. Include the controller commit, OpenWrt versions, relevant controller logs and device `logread` output.

Do not publish vulnerability details in an issue. Use the private process in [SECURITY.md](SECURITY.md).

Contributions should use focused commits, add tests for business logic and add forward-compatible migrations for schema changes. The project is released under the [MIT License](LICENSE).
