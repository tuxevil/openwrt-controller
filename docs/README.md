# OMEGA Documentation

This directory contains the detailed guides behind the project README. Start with the document that matches the task:

| Document | Use it when you need... |
|---|---|
| [ARCHITECTURE.md](ARCHITECTURE.md) | Understand components, boundaries and data flow |
| [DEPLOYMENT.md](DEPLOYMENT.md) | Install locally or run the native systemd service |
| [COOLIFY.md](../COOLIFY.md) | Deploy the production stack on Coolify behind its reverse proxy |
| [OPERATIONS.md](OPERATIONS.md) | Perform previews, rollouts, backups and recovery |
| [SECURITY_MODEL.md](SECURITY_MODEL.md) | Review authentication, tenant isolation and secrets |
| [DEVICE_AGENT.md](DEVICE_AGENT.md) | Install, enroll or troubleshoot an OpenWrt device |
| [DEVICE_ENROLLMENT.md](DEVICE_ENROLLMENT.md) | Issue site enrollment tokens and understand per-device tokens |
| [AGENT_SIGNING.md](AGENT_SIGNING.md) | Sign agent updates with Ed25519 and verify on-device |
| [AGENT_CONFIG_GUARD.md](AGENT_CONFIG_GUARD.md) | Protect `/etc/nerve/agent.conf` with commit-confirmed changes |
| [COMMIT_CONFIRMED_LAB.md](COMMIT_CONFIRMED_LAB.md) | Run commit-confirmed experiments on the disposable test node |
| [TESTING.md](TESTING.md) | Run quality gates or opt-in integration checks |
| [AI_ENGINE.md](AI_ENGINE.md) | Configure an OpenAI-compatible provider and encrypted key |

## Sentinel (embedded AI operator)

| Document | Use it when you need... |
|---|---|
| [SENTINEL_ARCHITECTURE.md](SENTINEL_ARCHITECTURE.md) | Understand Sentinel as an approval-gated OpenWrt operator |
| [SENTINEL_HARNESS_V2_SPEC.md](SENTINEL_HARNESS_V2_SPEC.md) | SLM-first harness hardening (native calls, compaction, budgets) |
| [SENTINEL_HARNESS_V3_SPEC.md](SENTINEL_HARNESS_V3_SPEC.md) | Responsiveness, deep-analysis tools and guarded actions |
| [SENTINEL_HARNESS_V4_SPEC.md](SENTINEL_HARNESS_V4_SPEC.md) | Notification outbox, R2 actions, post-change verification, NetworkIntent |
| [SENTINEL_MODEL_ROUTING.md](SENTINEL_MODEL_ROUTING.md) | Configure local-first reasoning classes and model routes |
| [SENTINEL_MCP_CLIENTS.md](SENTINEL_MCP_CLIENTS.md) | Connect OpenClaw/Hermes to the `/api/sentinel/mcp` endpoint |
| [SENTINEL_LEARNING.md](SENTINEL_LEARNING.md) | Understand episodic cases, learned memories and procedural skills |
| [SENTINEL_IDENTITY_TRUST_SPEC.md](SENTINEL_IDENTITY_TRUST_SPEC.md) | Resolve node/client labels and mark trusted operator endpoints |
| [SENTINEL_SLM_REFERENCES.md](SENTINEL_SLM_REFERENCES.md) | Small-model harness references and context budgets |
| [SENTINEL_OFFGRID_PLAN.md](SENTINEL_OFFGRID_PLAN.md) | Plan a resident, off-grid Sentinel deployment |
| [SLM_OPERATOR_CHEATSHEET.md](SLM_OPERATOR_CHEATSHEET.md) | Give a local model bounded access to monitoring and operations |

Related references:

- [OpenAPI contract](../openapi.yaml) (core fleet endpoints)
- [Operator security checklist](../SECURITY.md)
- [Contribution workflow](../CONTRIBUTING.md)
- [Changelog](../CHANGELOG.md)

Documentation describes the current repository behavior. When a guide and implementation disagree, treat the code and tests as the source of truth and open an issue to correct the documentation.
