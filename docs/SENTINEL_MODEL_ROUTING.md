# Sentinel local-first model routing

Sentinel selects a **reasoning class**, never a provider. The routing layer maps that class to an OpenAI-compatible endpoint and model alias.

## Reasoning classes

| Class | Purpose | Normal-path policy |
| --- | --- | --- |
| `routine` | extraction, classification, summaries, simple investigations | local only |
| `deep_rca` | harder RCA, hypothesis generation, planning | local only; falls back to `routine` |
| `curation` | optional skill/memory/eval consolidation | explicit route; asynchronous |
| `frontier_escalation` | optional unresolved-case analysis | explicit route; asynchronous |

Operator/network text can select only `routine` or `deep_rca`. `curation` and `frontier_escalation` are controller-owned workload types; prompt text cannot select them.

## Configuration

The existing platform AI engine remains the common OpenAI-compatible gateway/base configuration. Per-class environment variables can override it:

```text
SENTINEL_ROUTINE_BASE_URL
SENTINEL_ROUTINE_MODEL
SENTINEL_ROUTINE_API_KEY
SENTINEL_ROUTINE_LOCAL

SENTINEL_DEEP_RCA_BASE_URL
SENTINEL_DEEP_RCA_MODEL
SENTINEL_DEEP_RCA_API_KEY
SENTINEL_DEEP_RCA_LOCAL

SENTINEL_CURATION_BASE_URL
SENTINEL_CURATION_MODEL
SENTINEL_CURATION_API_KEY
SENTINEL_CURATION_LOCAL

SENTINEL_FRONTIER_BASE_URL
SENTINEL_FRONTIER_MODEL
SENTINEL_FRONTIER_API_KEY
SENTINEL_FRONTIER_LOCAL
```

`routine` defaults to the platform AI engine model. `deep_rca` defaults to the routine model unless a stronger local alias is configured. `curation` and `frontier_escalation` require an explicit model alias, so enabling a general AI engine cannot silently cause Case context to be sent to a remote model.

Local endpoints may be keyless. Remote optional routes require an API key. Locality is inferred from loopback/private/link-local addresses, `.local`/`.internal` names, and single-label service names. `*_LOCAL=true|false` is an explicit operator override for deployments where DNS does not reveal topology.

Example using a local LiteLLM gateway:

```text
AI engine base URL: http://litellm:4000/v1
AI engine model: sentinel-routine
SENTINEL_DEEP_RCA_MODEL=sentinel-deep-rca
```

The gateway aliases can point to Ollama, llama.cpp, vLLM, MLX, or any other OpenAI-compatible local backend without Sentinel knowing which provider/runtime serves them.

Optional remote routes can use the same gateway or a separate OpenAI-compatible endpoint:

```text
SENTINEL_FRONTIER_BASE_URL=https://ai-gateway.example.com/v1
SENTINEL_FRONTIER_MODEL=sentinel-frontier
SENTINEL_FRONTIER_API_KEY=...
```

## Offline behavior

Normal Case investigation uses only `routine`/`deep_rca`; those classes reject non-local routes. Tool Registry access, policy checks, proposals, approval, execution, verification, and rollback remain unchanged by model routing.

Optional `curation` and `frontier_escalation` work is stored in the tenant-local `sentinel_model_tasks` queue. Tasks are claimed transactionally and requeued with bounded exponential backoff when the route is unavailable. Controller restart does not make the task part of World State or give it execution authority.

Automatic frontier escalation is disabled by default. It can be enabled explicitly with:

```text
SENTINEL_AUTO_FRONTIER_ESCALATION=true
```

When enabled, an unresolved local investigation can enqueue a `frontier_escalation` artifact. The operator-facing local investigation remains complete independently of whether that optional task can reach its route.

## Automatic investigation gating

Deterministic detectors (alerts, log anomalies, and FlowSense) always persist incidents and Cases regardless of model availability. To avoid unnecessary local model load, automatic background investigations are gated by two environment variables:

```text
SENTINEL_AUTO_INVESTIGATE_MIN_SEVERITY=HIGH   # CRITICAL | HIGH | MEDIUM | LOW | ALL | OFF
SENTINEL_AUTO_INVESTIGATE_COOLDOWN_MINUTES=60 # per-case and per-anomaly cooldown
```

By default only `HIGH` and `CRITICAL` anomalies invoke the local model automatically, at most once per 60 minutes per Case or anomaly fingerprint (persisted across restarts through the Case evidence ledger). Set `SENTINEL_AUTO_INVESTIGATE_MIN_SEVERITY=OFF` to run the model exclusively on demand from operator chat or MCP. Optional background tasks (`curation` and `frontier_escalation`) stop retrying permanently after 3 failed attempts and abandon stale `RUNNING` entries after 15 minutes.

## Trust boundary

Routing changes model selection only. It does **not** change:

- Tool Registry capabilities or budgets;
- Case/site/device scope injection;
- Context Compiler provenance classes;
- proposal validation;
- approval requirements;
- the device-operation executor or rollback path.

A stronger or remote model therefore has exactly the same Safety Kernel boundaries as a small local model.

## Modo off-grid de Sentinel

Configura `SENTINEL_OFFGRID=true`, `SENTINEL_ROUTINE_MODEL=gemma4:e2b` y `SENTINEL_ROUTINE_BASE_URL=http://127.0.0.1:11434/v1` si Ollama comparte el host. Para un proveedor LAN con DNS y HTTPS, conserva su URL y configura `SENTINEL_ROUTINE_LOCAL=true` si el nombre tiene un dominio público. La conexión usa solo direcciones privadas o de loopback y TLS valida el hostname original. El transporte de inferencia descarta proxies y redirecciones HTTP en este modo. El monitor conserva incidentes y casos localmente y omite Telegram y los webhooks de creación de incidentes.

La conversación aparece en **Sentinel AI** del dashboard. Usa las ejecuciones asíncronas existentes y muestra la respuesta, el identificador del caso y la evidencia devuelta. El monitor de alertas existente ejecuta el barrido aunque el navegador esté cerrado. El modo off-grid también pausa la descarga de listas externas de Threat Shield. La lista local existente sigue disponible. El aislamiento de red del despliegue completo sigue siendo una prueba independiente.

## Contrato de respuesta para investigaciones

El modelo devuelve un objeto JSON con `message`, `tool_calls` y una
`proposal` opcional. Sentinel acepta el objeto directamente o dentro de
un único bloque Markdown `json`. Una respuesta vacía, truncada o con texto
fuera del objeto produce un error de investigación. Sentinel valida el
turno antes de enviar llamadas al Tool Registry. Conserva la evidencia
recopilada hasta ese punto en el resultado de la investigación.

## Tool calling nativo por ruta

El flujo por Case usa `legacy_json` por defecto. Configura
`SENTINEL_ROUTINE_TOOL_MODE=native_tools` o
`SENTINEL_DEEP_RCA_TOOL_MODE=native_tools` para enviar los esquemas
del registro como funciones OpenAI-compatible mediante el SDK oficial
`openai-go/v3` (conservando el transporte `offgrid` de IP privada sin
redirecciones ni proxies).

En modo `native_tools`:
- Un router determinista por dominio (`sentinel_tool_router.go`) selecciona
  solo 4–10 herramientas relevantes por consulta (más las de skills `TRUSTED`)
  en lugar de enviar las 23 herramientas en cada turno.
- El turno final acepta directamente texto/Markdown limpio (sin envoltorio JSON
  obligatorio), manteniendo desempaquetado retrocompatible si el modelo emite
  el envoltorio JSON legado.
- Las propuestas de cambio se registran mediante la herramienta interna
  `propose_config_change` (sujeta a `validateSentinelProposal` y aprobación
  humana, y nunca expuesta en `/api/sentinel/mcp`).
- El presupuesto de contexto por ruta se controla con
  `SENTINEL_ROUTINE_CONTEXT_BUDGET` y `SENTINEL_DEEP_RCA_CONTEXT_BUDGET`
  (por defecto `16384` tokens; para modelos MoE con ventana amplia como
  `Qwen4-35B-A3B` en `llama.cpp` se recomienda `49152`/`65536` para
  preservar el KV prefix cache entre rondas de herramientas). El contexto
  inicial compilado (`CASE_CONTEXT_JSON`) se acota a `16384` tokens para
  mantener un prefill rápido en la ronda 1.
- El timeout por investigación es configurable con
  `SENTINEL_INVESTIGATION_TIMEOUT_SECONDS` (por defecto `180`, rango `30`–`900`).
- Las investigaciones automáticas (`source != "operator_chat"`) respetan
  `SENTINEL_DEFAULT_LANGUAGE` (ej. `es`) incluso cuando el título del incidente
  está en inglés.

Prueba tu modelo y servidor con una consulta que requiera herramientas.
Algunos servidores anuncian compatibilidad OpenAI pero implementan un
subconjunto del formato. Para volver al contrato anterior, establece
`legacy_json` en la ruta y reinicia el controlador. Puedes cambiar el
modelo o endpoint mediante las variables de la misma ruta.

### Validación con LiteLLM en la LAN

El 2026-11-21 se probó el LiteLLM configurado en Nerve Center con
`gemma4:e2b`, TLS y el transporte off-grid. En modo JSON textual, una
consulta sintética devolvió JSON válido en 946 ms. En modo nativo, la
primera respuesta solicitó `get_device_status` en 1,789 s. Tras validar
los argumentos con el registro, la prueba devolvió una muestra sintética
como mensaje tool con su identificador. El modelo citó la hora de la
muestra y cerró la investigación en 897 ms adicionales.

La medición cubre el intercambio autenticado entre el harness y LiteLLM.
Las comprobaciones de arranque del dashboard y de independencia de WAN
del servidor de inferencia forman parte de una prueba de despliegue.

Ante un turno nativo que devuelve llamadas en JSON textual, Sentinel
descarta ese turno y solicita una reformulación una sola vez por
investigación. La reformulación consume una de las ocho rondas y sus
tokens se suman al total. Las llamadas rechazadas quedan fuera del
historial del proveedor y del registro de ejecución de herramientas.

### Razonamiento explícito con LiteLLM y Unsloth Studio

`SENTINEL_DEEP_RCA_ENABLE_THINKING=true` activa el razonamiento en la
ruta profunda. Para una ruta rápida explícita, usa
`SENTINEL_ROUTINE_ENABLE_THINKING=false`. Omitir la variable conserva
el comportamiento del proveedor. Configura también el ámbito local y
el transporte de la ruta profunda si usa LiteLLM con DNS dividido.

Cuando el ajuste es explícito, Sentinel envía `enable_thinking` en el
cuerpo OpenAI-compatible y desactiva la caché de LiteLLM con
`caching: false`. En el despliegue de prueba, la cabecera Cache-Control
por sí sola permitió reutilizar una respuesta de la otra modalidad.
Sentinel procesa el contenido final y las llamadas nativas.

Con una pregunta sintética sobre telemetría, LiteLLM devolvió 81 tokens
de salida en 0,87 s con `false` y 716 tokens en 4,47 s con `true`.
Solo la segunda respuesta incluyó un campo de razonamiento separado.
La muestra confirma el efecto del parámetro. La calidad requiere
evaluar más casos con evidencia conocida.

### Evaluación de evidencia de roaming

Se comparó el prompt base del investigador con una pauta que distingue
el resultado de asociación y la continuidad del tráfico. La prueba
usó Gemma 4 E2B en LiteLLM, razonamiento activo, caché deshabilitada,
temperatura cero y los mismos datos sintéticos en ambas variantes.
La evaluación manual se hizo sobre el JSON final con evidencia ya
recopilada.

- Con FT completado y un segundo de pérdida, ambas variantes conservaron
  el traspaso y la pérdida observada.
- Sin medición del cliente, la pauta mejorada expresó que el corte era
  indeterminado. El prompt base sugirió una interrupción a partir de la
  ausencia de datos.
- Con cero pérdidas a diez paquetes por segundo, la pauta mejorada
  interpretó correctamente la medición. El prompt base confundió
  frecuencia de muestreo con pérdidas.
- Con rechazo de asociación y el cliente aún en el AP original, la
  variante mejorada conservó esos hechos, pero quedó ambigua sobre
  si el intento se completó. Una segunda redacción omitió la evidencia
  del rechazo y se descartó.
- El caso de control sobre el colector siguió siendo incierto en ambas
  variantes.

La prueba aísla la interpretación de evidencia. La selección de
herramientas y la precisión durante roaming real requieren evaluación
por separado.

El compilador adelanta la lectura de hostapd para consultas de roaming
con sitio asignado. El controlador conserva los logs originales y
entrega al modelo una vista estructurada de las conexiones y rechazos
reconocidos. Un seguimiento requiere el mismo cliente, nodo, interfaz
y un evento posterior dentro de diez segundos. La ventana vincula
observaciones cercanas y no atribuye causalidad. Un rechazo se conserva
aunque aparezca una conexión posterior. La continuidad se mantiene
desconocida en los datos derivados de hostapd.

En una conversación nueva del dashboard puedes seleccionar el sitio.
Si el tenant tiene un solo sitio, el panel lo preselecciona. El alcance
del caso se conserva durante las consultas posteriores.
