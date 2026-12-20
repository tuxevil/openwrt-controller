# Sentinel A2A (Agent2Agent)

Nerve Center expone Sentinel como servidor A2A (JSON-RPC 2.0, protocolo `0.3.0`) y también permite que Sentinel delegue preguntas de solo lectura a otros agentes A2A en lista blanca.

## 1. A2A Server (entrante)

### Endpoints
- **Agent Card:** `GET /.well-known/agent-card.json` (alias `GET /.well-known/agent.json`)
  - Devuelve metadatos estáticos de capacidades (`network_diagnostics` y `approval_gated_proposals`).
  - No expone datos de tenants, sitios ni dispositivos.
- **JSON-RPC 2.0:** `POST /api/sentinel/a2a`
  - Métodos soportados: `message/send`, `message/stream` (SSE), `tasks/get`, `tasks/cancel`.

### Autenticación y alcance
- Reutiliza `SENTINEL_MCP_IDENTITIES_FILE` (archivo JSON con permisos `0600`, `token_sha256`, `tenant_schema` y `site_id`).
- Requiere TLS (`r.TLS != nil`, o `X-Forwarded-Proto: https` si `SENTINEL_MCP_TRUST_PROXY_TLS=true`) y rechaza requests con cabecera `Origin`.
- Cada tarea queda aislada al `(tenant_schema, site_id, client_name)` de la credencial. Revocar una entrada en el archivo bloquea la siguiente petición.
- Si Sentinel genera una propuesta de cambio, se guarda en Nerve Center como borrador `PENDING` sujeto a aprobación humana (`approval_gated_proposal`). **Nunca se ejecuta directamente vía A2A.**

### Variable opcional
- `SENTINEL_A2A_PUBLIC_URL`: URL pública base (ej. `https://10.128.128.6:8443`) anunciada en el campo `url` del Agent Card. Si se omite, se deduce de la petición.

### Ejemplo `message/send`
```bash
curl --cacert /ruta/nerve-center.crt \
  -H "Authorization: Bearer $SENTINEL_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "jsonrpc": "2.0",
    "id": "1",
    "method": "message/send",
    "params": {
      "message": {
        "role": "user",
        "parts": [{"kind": "text", "text": "Revisa la salud WAN del sitio."}]
      }
    }
  }' \
  https://10.128.128.6:8443/api/sentinel/a2a
```

## 2. A2A Client (saliente desde Sentinel)

Configura `SENTINEL_A2A_PEERS_FILE` apuntando a un archivo JSON de permisos `0600` (máx. 64 KiB) con la lista blanca de agentes externos:

```json
[
  {
    "name": "hermes",
    "url": "https://10.128.128.10:8443/api/a2a",
    "token": "TOKEN_DEL_PEER",
    "description": "Agente personal Hermes",
    "timeout_seconds": 20
  }
]
```

- Solo se permite `https://` salvo que `allow_http: true` esté declarado explícitamente.
- El transporte HTTP reutiliza `dialSentinelPrivateEndpoint` (solo IPs privadas/loopback, sin redirects) y limita la respuesta a 256 KiB.
- La herramienta `delegate_to_agent` queda registrada como `read-only` y con `trust_class: untrusted_evidence`. No se re-expone por MCP para evitar bucles de delegación.
