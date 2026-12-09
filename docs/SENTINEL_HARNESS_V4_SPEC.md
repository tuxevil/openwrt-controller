# Spec: Sentinel Harness v4

## Objective

Close Sentinel's operational loop with Qwen4-35B-A3B:

1. Notifications outbox with browser and Home Assistant delivery (Telegram optional fallback).
2. Real approval-gated R2 operational actions.
3. Durable post-change verification.
4. Semantic NetworkIntent compiler with dry-run previews and invariant checks.
5. Deeper read-only analysis tools.
6. Guarded reaction policies (`OBSERVE`, `ASSIST`, `GUARDED`).
7. Shadow curation and regression evaluation.
8. Streaming responses and short-lived tool-result caching/coalescing.

## Decisions

- Notifications are decided by deterministic policy, not the LLM.
- Browser notifications require a secure context and user permission; polling remains the fallback while no service-worker push subscription exists yet.
- Home Assistant delivery uses its webhook/REST notification API through configured private endpoints; secrets stay in Coolify env vars.
- Sentinel remains read-only on `/api/sentinel/mcp`; all mutating capabilities stay internal and approval-gated.
- `network` and credential-bearing operations remain blocked.

## Commands

```bash
go vet ./...
go test -race ./...
cd web && npm test && npm run build
```

## Boundaries

- Always: tests first for new behavior; preserve proposal approval and Safety Kernel checks.
- Ask first: enabling browser notification permission prompts in production UI copy; enabling external Telegram delivery.
- Never: expose shell/SQL/SSH tools to the model or auto-execute R3/R4 changes.
