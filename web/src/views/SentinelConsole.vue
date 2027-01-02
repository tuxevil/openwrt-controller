<template>
  <div class="sentinel-console" data-testid="sentinel-console">
    <!-- ═══ Header / title bar ═══ -->
    <header class="console-head">
      <div class="head-left">
        <span class="logo-mark" aria-hidden="true">▣</span>
        <div class="head-titles">
          <div class="head-title">SENTINEL <span class="dim">//</span> OPERATOR CONSOLE</div>
          <div class="head-sub truncate">{{ sessionTitle || 'Sin sesión activa — escribe para empezar' }}</div>
        </div>
      </div>
      <div class="head-actions">
        <button type="button" class="head-btn" :class="{ active: showLeft }" @click="showLeft = !showLeft" title="Panel de sesiones (Ctrl+B)">
          ☰ Sesiones
        </button>
        <button type="button" class="head-btn" :class="{ active: showRight }" @click="showRight = !showRight" title="Panel de widgets (Ctrl+J)">
          ▦ Widgets
        </button>
        <button type="button" class="head-btn" :disabled="busy" @click="newSession" title="Nueva sesión (Ctrl+N)">+ Nueva</button>
        <button type="button" class="head-btn" :disabled="widgetLoading" @click="refreshWidgets" title="Actualizar widgets">↻ Actualizar</button>
        <button type="button" class="head-btn exit" @click="exitConsole" title="Volver al dashboard">← Salir</button>
      </div>
    </header>

    <!-- ═══ Stat strip ═══ -->
    <div class="stat-strip" data-testid="stat-strip">
      <span class="stat" title="Nodos que reportaron en los últimos 2 minutos">
        <b>{{ healthReport ? `${healthReport.fresh}/${healthReport.devices}` : '—' }}</b> nodos frescos
      </span>
      <span class="stat" title="Incidentes abiertos"><b>{{ healthReport?.open_incidents ?? '—' }}</b> incidentes</span>
      <span class="stat" title="Casos bajo investigación ahora"><b>{{ investigatingCount }}</b> investigando</span>
      <span class="stat" title="Propuestas pendientes de aprobación"><b>{{ proposals.length }}</b> propuestas</span>
      <span class="stat" :class="{ warn: unreadCount > 0 }" title="Alertas sin leer"><b>{{ unreadCount }}</b> alertas sin leer</span>
      <span class="stat" title="Última ejecución de Sentinel" v-if="lastRun">
        <b>{{ lastRun.tokensUsed ? lastRun.tokensUsed.toLocaleString() : '—' }}</b> tokens últ. run
      </span>
      <span class="stat spacer"></span>
      <span class="stat dim" v-if="healthReport">observado {{ fmtTime(healthReport.observed_at) }}</span>
    </div>

    <div class="console-body" :class="{ 'no-left': !showLeft, 'no-right': !showRight }">
      <!-- ═══ Left: sessions + cases ═══ -->
      <aside v-if="showLeft" class="pane pane-left" data-testid="session-pane">
        <section class="pane-section grow">
          <div class="pane-head">
            <span>{{ showArchivedSessions ? 'ARCHIVADAS' : 'SESIONES' }}</span>
            <span class="pane-head-actions">
              <button type="button" class="mini-btn" :disabled="busy" @click="toggleArchivedSessions" data-testid="toggle-archived-sessions">
                {{ showArchivedSessions ? 'Ver activas' : 'Archivadas' }}
              </button>
              <button type="button" class="mini-btn" :disabled="busy" @click="newSession">+ nueva</button>
              <button type="button" class="mini-btn" @click="showLeft = false" title="Cerrar panel">✕</button>
            </span>
          </div>
          <p v-if="sessionError" class="pane-error" role="alert">{{ sessionError }}</p>
          <p v-else-if="!conversations.length" class="pane-empty">
            {{ showArchivedSessions ? 'No hay sesiones archivadas.' : 'Aún no hay conversaciones. La primera se crea al enviar tu primer mensaje.' }}
          </p>
          <ul class="session-list" data-testid="session-list">
            <li v-for="item in conversations" :key="item.id" class="session-row">
              <button
                type="button"
                class="session-item"
                :class="{ active: item.id === conversationID }"
                :data-testid="`open-session-${item.id}`"
                :disabled="busy"
                @click="openConversation(item.id)"
              >
                <span class="session-title">{{ item.title || 'Sin título' }}</span>
                <span class="session-meta">{{ fmtDate(item.updated_at || item.created_at) }}</span>
              </button>
              <span class="session-actions">
                <button
                  v-if="!showArchivedSessions"
                  type="button"
                  class="mini-btn"
                  :data-testid="`archive-session-${item.id}`"
                  :title="`Archivar sesión ${item.title || ''}`"
                  @click="archiveSession(item)"
                >🗂 Archivar</button>
                <template v-else>
                  <button type="button" class="mini-btn" :data-testid="`restore-session-${item.id}`" @click="restoreSession(item)">Restaurar</button>
                  <button type="button" class="mini-btn reject" :data-testid="`delete-session-${item.id}`" @click="deleteSession(item)">Eliminar</button>
                </template>
              </span>
            </li>
          </ul>
        </section>

        <section class="pane-section">
          <div class="pane-head"><span>CASOS RECIENTES</span></div>
          <p v-if="!cases.length" class="pane-empty">Sin casos.</p>
          <ul class="mini-list">
            <li v-for="item in cases.slice(0, 12)" :key="item.id">
              <button type="button" class="mini-item" @click="selectCase(item)">
                <span class="sev" :class="sevClass(item.severity)">{{ item.severity }}</span>
                <span class="mini-title">{{ item.title }}</span>
                <span class="mini-meta">{{ item.status }}</span>
              </button>
            </li>
          </ul>
        </section>
      </aside>

      <!-- ═══ Center: chat ═══ -->
      <main class="pane pane-chat">
        <div ref="chatScroll" class="chat-scroll" data-testid="chat-scroll">
          <div v-if="!entries.length && !running" class="chat-empty">
            <div class="chat-empty-logo">▣</div>
            <h2>Sentinel Operator Console</h2>
            <p>Pregunta por la infraestructura: salud de nodos, clientes, DNS, WAN, cambios pendientes…<br>
               Sentinel investiga con herramientas tipadas y puede dejarte una propuesta lista para aprobar.</p>
            <div class="quick-prompts">
              <button v-for="prompt in quickPrompts" :key="prompt" type="button" class="quick-prompt" :disabled="busy" @click="useQuickPrompt(prompt)">
                {{ prompt }}
              </button>
            </div>
          </div>

          <article v-for="entry in entries" :key="entry.id" class="msg" :class="entry.role">
            <div class="msg-head">
              <span class="msg-who">{{ entry.role === 'user' ? 'OPERADOR' : 'SENTINEL' }}</span>
              <span class="msg-time" v-if="entry.created_at">{{ fmtTime(entry.created_at) }}</span>
              <button
                v-if="entry.case_id"
                type="button"
                class="msg-case"
                @click="openCaseById(entry.case_id)"
              >
                caso {{ shortId(entry.case_id) }} ↗
              </button>
            </div>
            <SentinelMarkdown v-if="entry.role === 'assistant'" :text="entry.content" class="msg-body" />
            <p v-else class="msg-body user-text">{{ entry.content }}</p>
            <p v-if="entry.note" class="msg-note">{{ entry.note }}</p>
            <details v-if="entry.evidence && hasEvidence(entry.evidence)" class="msg-evidence">
              <summary>Evidencia de la investigación</summary>
              <pre>{{ pretty(entry.evidence) }}</pre>
            </details>
          </article>

          <article v-if="running" class="msg assistant streaming">
            <div class="msg-head">
              <span class="msg-who">SENTINEL</span>
              <span class="msg-progress">{{ runProgress || 'Investigando…' }}<span class="cursor-blink">▌</span></span>
            </div>
            <SentinelMarkdown v-if="streamingAnswer" :text="streamingAnswer" class="msg-body" />
            <p v-else class="msg-body dim">Consultando herramientas tipadas<span class="cursor-blink">…</span></p>
          </article>

          <p v-if="error" class="chat-error" role="alert">{{ error }}</p>
        </div>

        <form class="composer" @submit.prevent="ask">
          <template v-if="!conversationID && sites.length">
            <label class="composer-site">
              Sitio
              <select v-model="selectedSite" :disabled="busy" data-testid="composer-site">
                <option value="">Sin sitio específico</option>
                <option v-for="site in sites" :key="site.id" :value="site.id">{{ site.name }}</option>
              </select>
            </label>
          </template>
          <textarea
            ref="composerEl"
            v-model="query"
            class="composer-input"
            data-testid="composer-input"
            rows="2"
            maxlength="8000"
            :disabled="(busy && !running) || currentArchived"
            :placeholder="currentArchived
              ? 'Sesión archivada — restáurala desde Archivadas para continuar escribiendo.'
              : 'Escribe una consulta para Sentinel…  (Enter para enviar · Shift+Enter nueva línea)'"
            aria-label="Consulta para Sentinel"
            @keydown="onComposerKeydown"
          ></textarea>
          <button type="submit" class="send-btn" :disabled="busy || currentArchived || !query.trim()" data-testid="composer-send">
            {{ running ? 'Investigando…' : 'Enviar ↵' }}
          </button>
        </form>
      </main>

      <!-- ═══ Right: inspector / widgets ═══ -->
      <aside v-if="showRight" class="pane pane-right" data-testid="widget-panel">
        <div class="pane-head sticky-head">
          <span>INSPECTOR · WIDGETS</span>
          <button type="button" class="mini-btn" @click="showRight = false" title="Cerrar panel">✕</button>
        </div>

        <!-- Selected case -->
        <section v-if="selectedCase" class="widget widget-case" data-testid="case-widget">
          <div class="widget-head">
            <span class="sev" :class="sevClass(selectedCase.severity)">{{ selectedCase.severity }}</span>
            <strong class="widget-title">{{ selectedCase.title }}</strong>
            <button type="button" class="mini-btn" @click="selectedCase = null">✕</button>
          </div>
          <div class="widget-meta">
            <span>{{ selectedCase.status }}</span>
            <span v-if="selectedCase.device_id">dispositivo {{ shortId(selectedCase.device_id) }}</span>
            <span v-if="selectedCase.source">{{ selectedCase.source }}</span>
            <span>{{ fmtDate(selectedCase.created_at) }}</span>
          </div>
          <SentinelMarkdown v-if="selectedCase.summary" :text="selectedCase.summary" class="widget-body" />
          <p v-if="selectedCase.acknowledged_at" class="widget-note">
            Revisado por {{ selectedCase.acknowledged_by || 'operador' }} · {{ fmtDate(selectedCase.acknowledged_at) }}
          </p>
          <button
            v-else-if="selectedCase.source !== 'operator_chat'"
            type="button"
            class="mini-btn"
            :disabled="acknowledging"
            @click="acknowledgeCase(selectedCase)"
          >Marcar como revisado</button>
          <details v-if="selectedCase.evidence && hasEvidence(selectedCase.evidence)" class="msg-evidence">
            <summary>Evidencia del caso</summary>
            <pre>{{ pretty(selectedCase.evidence) }}</pre>
          </details>
        </section>

        <!-- Selected insight / analysis -->
        <section v-else-if="selectedInsight" class="widget" data-testid="insight-widget">
          <div class="widget-head">
            <span class="sev" :class="sevClass(selectedInsight.severity)">{{ selectedInsight.severity }}</span>
            <strong class="widget-title">Análisis · {{ selectedInsight.correlation_id }}</strong>
            <button type="button" class="mini-btn" @click="selectedInsight = null">✕</button>
          </div>
          <div class="widget-meta">
            <span v-if="selectedInsight.llm_model">{{ selectedInsight.llm_model }}</span>
            <span v-if="selectedInsight.tokens_used">⚡ {{ selectedInsight.tokens_used.toLocaleString() }} tokens</span>
            <span>{{ fmtDate(selectedInsight.created_at) }}</span>
          </div>
          <div class="widget-body" v-html="renderMarkdown(selectedInsight.diagnosis)"></div>
          <p v-if="selectedInsight.involved_devices?.length" class="widget-note">
            Vectores: {{ selectedInsight.involved_devices.join(', ') }}
          </p>
        </section>

        <!-- Fleet health -->
        <section class="widget" data-testid="health-widget">
          <div class="widget-head"><strong>Salud de la flota</strong><span class="widget-meta-inline">{{ fmtTime(healthReport?.observed_at) }}</span></div>
          <p v-if="!healthReport" class="pane-empty">Sin datos de telemetría.</p>
          <template v-else>
            <div class="kpi-grid">
              <div class="kpi"><b>{{ healthReport.fresh }}/{{ healthReport.devices }}</b><span>nodos frescos (2 min)</span></div>
              <div class="kpi"><b>{{ healthReport.open_incidents }}</b><span>incidentes abiertos</span></div>
              <div class="kpi"><b>{{ healthReport.opened_last_24_hours }}</b><span>abiertos 24 h</span></div>
              <div class="kpi"><b>{{ healthReport.resolved_last_24_hours }}</b><span>resueltos 24 h</span></div>
              <div class="kpi" v-if="healthReport.never_reported"><b>{{ healthReport.never_reported }}</b><span>sin contacto nunca</span></div>
            </div>
            <div v-if="dailyReport" class="widget-note">
              Resumen {{ dailyReport.day_utc }} (UTC): {{ dailyReport.opened }} abiertos · {{ dailyReport.resolved }} resueltos ·
              {{ dailyReport.fresh_devices }}/{{ dailyReport.devices }} nodos frescos al generar.
            </div>
          </template>
          <div class="trigger-row">
            <label>Logs <input v-model.number="triggerLimit" type="number" min="10" max="1000" class="num-input" aria-label="Límite de logs"></label>
            <button type="button" class="mini-btn" :disabled="triggering" @click="triggerManual">
              {{ triggering ? 'Ejecutando…' : 'Ejecutar Sentinel AI' }}
            </button>
          </div>
          <p v-if="triggerError" class="pane-error" role="alert">{{ triggerError }}</p>
          <p v-if="queuedOperation" class="widget-note ok" role="status">{{ queuedOperation }}</p>
        </section>

        <!-- Proposals -->
        <section class="widget" data-testid="proposals-widget">
          <div class="widget-head"><strong>Propuestas pendientes</strong><span class="count-badge">{{ proposals.length }}</span></div>
          <p v-if="!proposals.length" class="pane-empty">Sin propuestas en espera de aprobación.</p>
          <article v-for="proposal in proposals" :key="proposal.id" class="proposal-card">
            <div class="proposal-head">
              <span>{{ proposal.device_id }}</span><span class="dim">·</span><span>{{ proposal.config }}</span>
              <button v-if="proposal.case_id" type="button" class="mini-btn" @click="openCaseById(proposal.case_id)">ver caso</button>
            </div>
            <p class="proposal-summary">{{ proposal.summary }}</p>
            <details>
              <summary>Revisar plan de cambio</summary>
              <p v-if="proposal.blocked_reason" class="pane-error" role="alert">{{ proposal.blocked_reason }}</p>
              <p v-if="proposal.plan?.plan_hash" class="widget-note break-all">Hash {{ proposal.plan.plan_hash }}</p>
              <pre v-if="proposal.plan?.commands?.length" class="plan-pre">{{ JSON.stringify(proposal.plan.commands, null, 2) }}</pre>
              <p v-if="proposal.plan?.health_checks?.length" class="widget-note">Comprobaciones: {{ proposal.plan.health_checks.join(', ') }}</p>
              <p class="widget-note">Vence {{ fmtDate(proposal.expires_at) }}</p>
            </details>
            <div class="proposal-actions">
              <button
                type="button"
                class="mini-btn approve"
                :disabled="approving || !!proposal.blocked_reason || !proposal.plan?.plan_hash || !proposal.plan?.commands?.length"
                @click="approveProposal(proposal)"
              >Aprobar y encolar</button>
              <button type="button" class="mini-btn reject" :disabled="approving" @click="rejectProposal(proposal)">Rechazar</button>
            </div>
          </article>
        </section>

        <!-- Alerts -->
        <section class="widget" data-testid="alerts-widget">
          <div class="widget-head">
            <strong>Alertas</strong>
            <span v-if="unreadCount" class="count-badge warn">{{ unreadCount }} sin leer</span>
            <button type="button" class="mini-btn" @click="toggleNotificationHistory">
              {{ showNotificationHistory ? 'Solo no leídas' : 'Ver historial' }}
            </button>
          </div>
          <p v-if="notificationsError" class="pane-error" role="alert">{{ notificationsError }}</p>
          <p v-else-if="!notifications.length" class="pane-empty">
            {{ showNotificationHistory ? 'No hay notificaciones registradas.' : 'Sin notificaciones pendientes.' }}
          </p>
          <article v-for="n in notifications" :key="n.id" class="notif-card" :class="{ critical: n.severity === 'CRITICAL' || n.severity === 'REGRESSION' }">
            <div class="notif-head">
              <span class="sev" :class="sevClass(n.severity)">{{ n.severity }}</span>
              <strong>{{ n.title }}</strong>
            </div>
            <p class="notif-body">{{ n.body }}</p>
            <div class="notif-actions">
              <span class="dim">{{ fmtDate(n.created_at) }}</span>
              <button v-if="n.case_id" type="button" class="mini-btn" @click="openCaseById(n.case_id)">Ver caso</button>
              <button v-if="!n.acknowledged_at" type="button" class="mini-btn" @click="ackNotification(n)">Entendido</button>
              <span v-else class="dim">revisado por {{ n.acknowledged_by || 'operador' }}</span>
            </div>
          </article>
        </section>

        <!-- Latest analysis -->
        <section class="widget" data-testid="insights-widget">
          <div class="widget-head"><strong>Último análisis</strong></div>
          <p v-if="!insights.length" class="pane-empty">Sin correlaciones recientes.</p>
          <ul class="mini-list">
            <li v-for="insight in insights.slice(0, 5)" :key="insight.id">
              <button type="button" class="mini-item" @click="selectInsight(insight)">
                <span class="sev" :class="sevClass(insight.severity)">{{ insight.severity }}</span>
                <span class="mini-title">{{ insight.correlation_id }}</span>
                <span class="mini-meta">{{ fmtDate(insight.created_at) }}</span>
              </button>
            </li>
          </ul>
        </section>

        <!-- Ignore Rules -->
        <section class="widget" data-testid="ignore-rules-widget">
          <div class="widget-head">
            <strong>Reglas de exclusión</strong>
            <span class="count-badge">{{ activeIgnoreRuleCount }}</span>
          </div>
          <form class="note-form" @submit.prevent="createIgnoreRule">
            <select v-model="ignoreRuleForm.source" aria-label="Origen de la alerta">
              <option value="flow_sense">flow_sense (P2P / flujos)</option>
              <option value="incident">incident (CPU / señal / nodo)</option>
              <option value="log_anomaly">log_anomaly (logs)</option>
              <option value="brute_force">brute_force (SSH)</option>
              <option value="*">* (cualquier origen)</option>
            </select>
            <input v-model="ignoreRuleForm.match_type" placeholder="Tipo (ej. SUSPECTED_P2P, CPU_OVERLOAD)" aria-label="Tipo de alerta o razón">
            <input v-model="ignoreRuleForm.src_ip" placeholder="IP origen / cliente (ej. 192.168.1.50)" aria-label="IP origen opcional">
            <input v-model="ignoreRuleForm.device_id" placeholder="device_id router (opcional)" aria-label="Device id opcional">
            <div class="rule-inline-row">
              <input v-model.number="ignoreRuleForm.dst_port" type="number" min="0" max="65535" placeholder="Puerto dst (opcional)" aria-label="Puerto destino opcional">
              <select v-model.number="ignoreRuleForm.expires_hours" aria-label="Duración">
                <option :value="0">Permanente</option>
                <option :value="24">24 horas</option>
                <option :value="168">7 días</option>
                <option :value="720">30 días</option>
              </select>
            </div>
            <input v-model="ignoreRuleForm.reason" maxlength="500" placeholder="Motivo (ej. descargas propias)" aria-label="Motivo de la regla">
            <button type="submit" class="mini-btn" :disabled="savingIgnoreRule">{{ savingIgnoreRule ? 'Guardando…' : '+ Agregar regla' }}</button>
          </form>
          <p v-if="ignoreRulesError" class="pane-error" role="alert">{{ ignoreRulesError }}</p>
          <p v-else-if="!ignoreRules.length" class="pane-empty">Sin reglas de exclusión.</p>
          <article v-for="rule in ignoreRules" :key="rule.id" class="note-card" :class="{ 'rule-disabled': !rule.enabled }">
            <div class="notif-head">
              <span class="sev">{{ rule.source }}</span>
              <strong>{{ rule.match_type || 'cualquier tipo' }}</strong>
              <span v-if="!rule.enabled" class="dim">(pausada)</span>
            </div>
            <p class="widget-note">
              <span v-if="rule.src_ip">src={{ rule.src_ip }} · </span>
              <span v-if="rule.device_id">dev={{ rule.device_id }} · </span>
              <span v-if="rule.dst_ip">dst={{ rule.dst_ip }} · </span>
              <span v-if="rule.dst_port">port={{ rule.dst_port }} · </span>
              <span>{{ rule.expires_at ? `vence ${fmtDate(rule.expires_at)}` : 'permanente' }}</span>
            </p>
            <p v-if="rule.reason">{{ rule.reason }}</p>
            <div class="notif-actions">
              <button type="button" class="mini-btn" @click="toggleIgnoreRule(rule)">
                {{ rule.enabled ? 'Pausar' : 'Activar' }}
              </button>
              <button type="button" class="mini-btn reject" @click="deleteIgnoreRule(rule)">Eliminar</button>
            </div>
          </article>
        </section>

        <!-- Notes -->
        <section class="widget" data-testid="notes-widget">
          <div class="widget-head"><strong>Notas de infraestructura</strong></div>
          <form class="note-form" @submit.prevent="createNote">
            <input v-model="noteForm.title" required maxlength="180" placeholder="Título" aria-label="Título de la nota">
            <input v-model="noteForm.device_id" placeholder="device_id (opcional)" aria-label="Device id opcional">
            <textarea v-model="noteForm.content" required rows="2" placeholder="Expectativa conocida, falso positivo documentado…" aria-label="Contenido de la nota"></textarea>
            <button type="submit" class="mini-btn" :disabled="savingNote">{{ savingNote ? 'Guardando…' : 'Guardar nota' }}</button>
          </form>
          <article v-for="note in operatorNotes.slice(0, 5)" :key="note.id" class="note-card">
            <strong>{{ note.title }}</strong> <span class="dim">{{ note.site_id || note.device_id || 'fleet' }}</span>
            <p>{{ note.content }}</p>
          </article>
        </section>
      </aside>
    </div>

    <!-- ═══ Status bar ═══ -->
    <footer class="status-bar">
      <span class="status-dot" :class="{ busy: running }"></span>
      <span>{{ running ? (runProgress || 'Sentinel investigando…') : 'Listo' }}</span>
      <span class="dim" v-if="conversationID">sesión {{ shortId(conversationID) }}</span>
      <span class="dim">{{ entries.length }} mensaje(s)</span>
      <span class="spacer"></span>
      <span class="dim hide-mobile">Ctrl+N nueva sesión · Ctrl+B sesiones · Ctrl+J widgets · Enter enviar</span>
    </footer>
  </div>
</template>

<script setup>
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { marked } from 'marked';
import DOMPurify from 'dompurify';
import api from '../services/api';
import { streamSentinelRun } from '../services/sentinelStream.js';
import SentinelMarkdown from '../components/SentinelMarkdown.vue';

const router = useRouter();
const route = useRoute();
const lifetime = new AbortController();
const requestOptions = { signal: lifetime.signal };
const CONVERSATION_KEY = 'sentinel_conversation_id';

// ── layout ──
const narrow = typeof window !== 'undefined' && window.innerWidth < 1024;
const showLeft = ref(!narrow);
const showRight = ref(!narrow);

// ── chat ──
const conversations = ref([]);
const conversationID = ref('');
const sessionTitle = computed(() => conversations.value.find((c) => c.id === conversationID.value)?.title || '');
const messages = ref([]);          // persisted history entries {id, role, content, metadata, created_at}
const liveTurns = ref([]);         // turns produced in this mount {id, role:'assistant', content, case_id, evidence, note}
const sites = ref([]);
const selectedSite = ref('');
let pendingSite = '';
const query = ref('');
const running = ref(false);
const runProgress = ref('');
const streamingAnswer = ref('');
const error = ref('');
const sessionError = ref('');
const loadingSession = ref(false);
const busy = computed(() => running.value || loadingSession.value);
const lastRun = ref(null);
const chatScroll = ref(null);
const composerEl = ref(null);
const quickPrompts = [
  '¿Cuál es la salud general de la flota ahora mismo?',
  'Resume los incidentes abiertos más graves y su causa probable',
  '¿Qué propuestas tiene Sentinel pendientes de mi aprobación?',
];

const entries = computed(() => [
  ...messages.value.map((m) => ({
    id: m.id,
    role: m.role === 'user' ? 'user' : 'assistant',
    content: m.content || '',
    case_id: m.metadata?.case_id || '',
    evidence: null,
    created_at: m.created_at,
  })),
  ...liveTurns.value,
]);

const stopReasons = {
  timeout: 'Tiempo de investigación agotado.',
  canceled: 'Investigación cancelada.',
  model_error: 'Falló el turno del modelo.',
  context_error: 'No se pudo preparar el contexto del caso.',
  tool_limit: 'Resultado parcial: presupuesto de herramientas agotado.',
  round_limit: 'Resultado parcial: límite de rondas alcanzado.',
};

// ── widgets ──
const cases = ref([]);
const proposals = ref([]);
const notifications = ref([]);
const notificationsError = ref('');
const showNotificationHistory = ref(true);
const insights = ref([]);
const healthReport = ref(null);
const dailyReport = ref(null);
const operatorNotes = ref([]);
const ignoreRules = ref([]);
const ignoreRulesError = ref('');
const savingIgnoreRule = ref(false);
const ignoreRuleForm = ref({
  source: 'flow_sense',
  match_type: 'SUSPECTED_P2P',
  src_ip: '',
  device_id: '',
  dst_port: 0,
  expires_hours: 0,
  reason: '',
});
const widgetLoading = ref(false);
const selectedCase = ref(null);
const selectedInsight = ref(null);
const acknowledging = ref(false);
const approving = ref(false);
const triggerLimit = ref(100);
const triggering = ref(false);
const triggerError = ref('');
const queuedOperation = ref('');
const noteForm = ref({ title: '', content: '', device_id: '' });
const savingNote = ref(false);
let pollTimer = null;

const investigatingCount = computed(() => cases.value.filter((c) => c.status === 'INVESTIGATING').length);
const unreadCount = computed(() => notifications.value.filter((n) => !n.acknowledged_at).length);
const activeIgnoreRuleCount = computed(() => ignoreRules.value.filter((r) => r.enabled).length);

const renderMarkdown = (text) => (!text ? '' : DOMPurify.sanitize(marked.parse(text)));
const shortId = (id) => (id ? String(id).slice(0, 8) : '');
const fmtDate = (value) => (value ? new Date(value).toLocaleString() : '');
const fmtTime = (value) => (value ? new Date(value).toLocaleTimeString() : '');
const sevClass = (severity) => String(severity || '').toLowerCase();
const pretty = (value) => {
  try { return JSON.stringify(value, null, 2); } catch { return String(value); }
};
const hasEvidence = (value) => {
  if (!value) return false;
  if (typeof value === 'string') return value.trim().length > 2;
  return Object.keys(value).length > 0;
};

async function scrollChat() {
  await nextTick();
  const el = chatScroll.value;
  if (el) el.scrollTop = el.scrollHeight;
}

// ── sessions ──
const showArchivedSessions = ref(false);
const currentArchived = ref(false);

async function refreshSessions() {
  try {
    const url = showArchivedSessions.value ? '/sentinel/conversations?archived=true' : '/sentinel/conversations';
    const { data } = await api.client.get(url, requestOptions);
    conversations.value = data.data || [];
    sessionError.value = '';
  } catch {
    if (!lifetime.signal.aborted) sessionError.value = 'No se pudo cargar el historial de sesiones.';
  }
}

async function toggleArchivedSessions() {
  showArchivedSessions.value = !showArchivedSessions.value;
  await refreshSessions();
}

async function archiveSession(item) {
  if (!window.confirm(`¿Archivar la sesión "${item.title || 'Sin título'}"? Desaparecerá de la lista normal y podrás restaurarla desde Archivadas.`)) return;
  try {
    await api.client.post(`/sentinel/conversations/${item.id}/archive`, {}, requestOptions);
    if (item.id === conversationID.value) newSession();
    await refreshSessions();
  } catch {
    sessionError.value = 'No se pudo archivar la sesión.';
  }
}

async function restoreSession(item) {
  try {
    await api.client.post(`/sentinel/conversations/${item.id}/restore`, {}, requestOptions);
    if (item.id === conversationID.value) currentArchived.value = false;
    await refreshSessions();
  } catch {
    sessionError.value = 'No se pudo restaurar la sesión.';
  }
}

async function deleteSession(item) {
  if (!window.confirm(`¿Eliminar definitivamente la sesión "${item.title || 'Sin título'}"? Se borran sus mensajes y esta acción no se puede deshacer.`)) return;
  try {
    await api.client.delete(`/sentinel/conversations/${item.id}`, requestOptions);
    if (item.id === conversationID.value) newSession();
    await refreshSessions();
  } catch {
    sessionError.value = 'No se pudo eliminar la sesión.';
  }
}

async function openConversation(id) {
  if (busy.value && id !== conversationID.value) return;
  loadingSession.value = true;
  error.value = '';
  try {
    const conversation = id
      ? (await api.client.get(`/sentinel/conversations/${id}`, requestOptions)).data
      : null;
    conversationID.value = id || '';
    currentArchived.value = conversation?.status === 'ARCHIVED';
    pendingSite = '';
    messages.value = conversation?.messages || [];
    liveTurns.value = [];
    if (id) localStorage.setItem(CONVERSATION_KEY, id);
    else localStorage.removeItem(CONVERSATION_KEY);
    await scrollChat();
    composerEl.value?.focus();
  } catch {
    if (!lifetime.signal.aborted) error.value = 'No se pudo abrir la conversación.';
  } finally {
    loadingSession.value = false;
  }
}

function newSession() {
  if (busy.value) return;
  conversationID.value = '';
  currentArchived.value = false;
  pendingSite = '';
  messages.value = [];
  liveTurns.value = [];
  error.value = '';
  localStorage.removeItem(CONVERSATION_KEY);
  nextTick(() => composerEl.value?.focus());
}

function useQuickPrompt(prompt) {
  query.value = prompt;
  composerEl.value?.focus();
}

// ── chat send / streaming ──
async function ask() {
  const question = query.value.trim();
  if (!question || busy.value || currentArchived.value) return;
  running.value = true;
  error.value = '';
  streamingAnswer.value = '';
  runProgress.value = 'Preparando investigación…';
  try {
    if (!conversationID.value) {
      const { data } = await api.client.post('/sentinel/conversations', { title: question.slice(0, 100) }, requestOptions);
      conversationID.value = data.id;
      pendingSite = selectedSite.value;
      conversations.value.unshift(data);
      localStorage.setItem(CONVERSATION_KEY, data.id);
    }
    messages.value.push({
      id: `local-${Date.now()}`,
      role: 'user',
      content: question,
      metadata: null,
      created_at: new Date().toISOString(),
    });
    query.value = '';
    await scrollChat();

    const { data: queued } = await api.client.post(
      `/sentinel/conversations/${conversationID.value}/messages?async=true`,
      { query: question, ...(pendingSite ? { site_id: pendingSite } : {}) },
      requestOptions,
    );
    pendingSite = '';

    const run = await streamSentinelRun(queued.id, {
      onDelta: (delta) => {
        streamingAnswer.value += delta;
        scrollChat();
      },
      onProgress: (progress) => { runProgress.value = progress; },
      signal: lifetime.signal,
    });
    lastRun.value = {
      id: run.id,
      status: run.status,
      tokensUsed: run.evidence?.tokens_used || run.tokens_used || 0,
      caseId: run.case_id || run.proposal?.case_id || '',
    };
    const stopNote = stopReasons[run.evidence?.stop_reason] || '';
    liveTurns.value.push({
      id: run.id || `turn-${Date.now()}`,
      role: 'assistant',
      content: run.answer || streamingAnswer.value || 'Sentinel no devolvió contenido.',
      case_id: run.case_id || run.proposal?.case_id || '',
      evidence: hasEvidence(run.evidence) ? run.evidence : null,
      note: run.proposal
        ? (run.proposal.blocked_reason
          ? `Propuesta ${run.proposal.status || ''} (bloqueada): ${run.proposal.blocked_reason}`
          : `Propuesta ${run.proposal.status || 'PENDING'} registrada para ${run.proposal.device_id || ''} — revisa el panel de widgets.`)
        : stopNote,
    });
    await refreshWidgets();
  } catch {
    if (!lifetime.signal.aborted) error.value = 'No se pudo completar la consulta a Sentinel.';
  } finally {
    running.value = false;
    runProgress.value = '';
    streamingAnswer.value = '';
    await scrollChat();
    composerEl.value?.focus();
  }
}

function onComposerKeydown(event) {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault();
    ask();
  }
}

// ── widgets data ──
async function fetchWidgets() {
  widgetLoading.value = true;
  const [casesRes, proposalsRes, notesRes, ignoreRes, notifRes, healthRes, dailyRes] = await Promise.allSettled([
    api.client.get('/sentinel/cases?limit=30', requestOptions),
    api.client.get('/sentinel/proposals?status=PENDING&limit=20', requestOptions),
    api.client.get('/sentinel/notes?limit=20', requestOptions),
    api.client.get('/sentinel/ignore-rules', requestOptions),
    api.client.get(`/sentinel/notifications?unread=${showNotificationHistory.value ? 'false' : 'true'}&limit=20`, requestOptions),
    api.client.get('/sentinel/health-report', requestOptions),
    api.client.get('/sentinel/daily-report', requestOptions),
  ]);
  if (casesRes.status === 'fulfilled') cases.value = casesRes.value.data.data || [];
  if (proposalsRes.status === 'fulfilled') proposals.value = proposalsRes.value.data.data || [];
  if (notesRes.status === 'fulfilled') operatorNotes.value = notesRes.value.data.data || [];
  if (ignoreRes.status === 'fulfilled') {
    ignoreRules.value = ignoreRes.value.data.data || [];
    ignoreRulesError.value = '';
  } else if (!lifetime.signal.aborted) {
    ignoreRulesError.value = 'No se pudieron cargar las reglas de exclusión.';
  }
  if (notifRes.status === 'fulfilled') {
    notifications.value = notifRes.value.data.data || [];
    notificationsError.value = '';
  } else if (!lifetime.signal.aborted) {
    notificationsError.value = 'No se pudieron cargar las notificaciones.';
  }
  if (healthRes.status === 'fulfilled') healthReport.value = healthRes.value.data;
  if (dailyRes.status === 'fulfilled') dailyReport.value = dailyRes.value.data;

  try {
    const token = localStorage.getItem('jwt_token');
    const res = await fetch('/api/global/sentinel', { headers: token ? { Authorization: `Bearer ${token}` } : {}, signal: lifetime.signal });
    if (res.ok) {
      const data = await res.json();
      if (data.status === 'success') insights.value = data.insights || [];
    }
  } catch { /* widgets remain usable without insights */ }
  widgetLoading.value = false;
}

async function refreshWidgets() {
  await Promise.all([fetchWidgets(), refreshSessions()]);
}

async function toggleNotificationHistory() {
  showNotificationHistory.value = !showNotificationHistory.value;
  await fetchWidgets();
}

async function ackNotification(notification) {
  try {
    await api.client.post(`/sentinel/notifications/${notification.id}/ack`, {}, requestOptions);
    await fetchWidgets();
  } catch {
    notificationsError.value = 'No se pudo registrar el acuse de la alerta.';
  }
}

// ── case / insight selection ──
function selectCase(item) {
  selectedCase.value = item;
  selectedInsight.value = null;
  if (window.innerWidth < 1024) showRight.value = true;
}

function selectInsight(insight) {
  selectedInsight.value = insight;
  selectedCase.value = null;
  if (window.innerWidth < 1024) showRight.value = true;
}

async function openCaseById(caseId) {
  if (!caseId) return;
  const known = cases.value.find((c) => c.id === caseId);
  if (known) selectCase(known);
  try {
    const { data } = await api.client.get(`/sentinel/cases/${caseId}`, requestOptions);
    selectCase(data?.data || data);
  } catch {
    if (!known) error.value = 'No se pudo cargar el caso indicado.';
  }
}

async function acknowledgeCase(item) {
  if (!item?.id || acknowledging.value) return;
  acknowledging.value = true;
  try {
    const { data } = await api.client.post(`/sentinel/cases/${item.id}/acknowledge`, {}, requestOptions);
    selectedCase.value = { ...item, ...data };
    cases.value = cases.value.map((current) => (current.id === item.id ? { ...current, ...data } : current));
  } catch {
    error.value = 'No se pudo registrar el acuse del caso.';
  } finally {
    acknowledging.value = false;
  }
}

// ── proposals ──
async function approveProposal(proposal) {
  if (approving.value || proposal.blocked_reason || !proposal.plan?.plan_hash || !proposal.plan?.commands?.length) return;
  if (!window.confirm(`¿Aprobar el plan ${proposal.plan.plan_hash} para ${proposal.device_id}?`)) return;
  approving.value = true;
  triggerError.value = '';
  queuedOperation.value = '';
  try {
    const { data } = await api.client.post(`/sentinel/proposals/${proposal.id}/approve`, {}, requestOptions);
    queuedOperation.value = `Operación ${data.operation_id} encolada para ${proposal.device_id}, generación ${data.generation}.`;
    await fetchWidgets();
  } catch (e) {
    triggerError.value = e.response?.data?.error?.message || e.message;
  } finally {
    approving.value = false;
  }
}

async function rejectProposal(proposal) {
  try {
    await api.client.post(`/sentinel/proposals/${proposal.id}/reject`, { reason: 'Rejected from Sentinel console' }, requestOptions);
    await fetchWidgets();
  } catch (e) {
    triggerError.value = e.response?.data?.error?.message || e.message;
  }
}

// ── ignore rules ──
async function createIgnoreRule() {
  if (savingIgnoreRule.value) return;
  savingIgnoreRule.value = true;
  ignoreRulesError.value = '';
  try {
    await api.client.post('/sentinel/ignore-rules', {
      source: ignoreRuleForm.value.source || 'flow_sense',
      match_type: ignoreRuleForm.value.match_type.trim(),
      src_ip: ignoreRuleForm.value.src_ip.trim(),
      device_id: ignoreRuleForm.value.device_id.trim(),
      dst_port: Number(ignoreRuleForm.value.dst_port) || 0,
      expires_hours: Number(ignoreRuleForm.value.expires_hours) || 0,
      reason: ignoreRuleForm.value.reason.trim(),
    }, requestOptions);
    ignoreRuleForm.value = {
      source: 'flow_sense',
      match_type: 'SUSPECTED_P2P',
      src_ip: '',
      device_id: '',
      dst_port: 0,
      expires_hours: 0,
      reason: '',
    };
    await fetchWidgets();
  } catch (e) {
    ignoreRulesError.value = e.response?.data?.error?.message || e.message || 'No se pudo crear la regla.';
  } finally {
    savingIgnoreRule.value = false;
  }
}

async function toggleIgnoreRule(rule) {
  ignoreRulesError.value = '';
  try {
    await api.client.patch(`/sentinel/ignore-rules/${rule.id}`, { enabled: !rule.enabled }, requestOptions);
    await fetchWidgets();
  } catch (e) {
    ignoreRulesError.value = e.response?.data?.error?.message || e.message || 'No se pudo actualizar la regla.';
  }
}

async function deleteIgnoreRule(rule) {
  if (!window.confirm('¿Eliminar esta regla de exclusión?')) return;
  ignoreRulesError.value = '';
  try {
    await api.client.delete(`/sentinel/ignore-rules/${rule.id}`, requestOptions);
    await fetchWidgets();
  } catch (e) {
    ignoreRulesError.value = e.response?.data?.error?.message || e.message || 'No se pudo eliminar la regla.';
  }
}

// ── notes + manual trigger ──
async function createNote() {
  if (!noteForm.value.title.trim() || !noteForm.value.content.trim()) return;
  savingNote.value = true;
  try {
    await api.client.post('/sentinel/notes', {
      title: noteForm.value.title.trim(),
      content: noteForm.value.content.trim(),
      device_id: noteForm.value.device_id.trim(),
    }, requestOptions);
    noteForm.value = { title: '', content: '', device_id: '' };
    await fetchWidgets();
  } catch (e) {
    triggerError.value = e.response?.data?.error?.message || e.message;
  } finally {
    savingNote.value = false;
  }
}

async function triggerManual() {
  if (triggering.value) return;
  triggering.value = true;
  triggerError.value = '';
  try {
    const token = localStorage.getItem('jwt_token');
    const res = await fetch('/api/global/sentinel/trigger', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      body: JSON.stringify({ limit: triggerLimit.value }),
      signal: lifetime.signal,
    });
    if (!res.ok) throw new Error(await res.text() || 'Manual execution failed');
    await fetchWidgets();
  } catch (e) {
    if (!lifetime.signal.aborted) triggerError.value = e.message;
  } finally {
    triggering.value = false;
  }
}

// ── chrome / keyboard ──
function exitConsole() {
  router.push('/global');
}

function handleKeydown(event) {
  const mod = event.metaKey || event.ctrlKey;
  if (!mod) return;
  const key = event.key.toLowerCase();
  if (key === 'n') { event.preventDefault(); newSession(); }
  else if (key === 'b') { event.preventDefault(); showLeft.value = !showLeft.value; }
  else if (key === 'j') { event.preventDefault(); showRight.value = !showRight.value; }
}

watch(
  () => route.query.case_id,
  (caseId) => { if (typeof caseId === 'string' && caseId) openCaseById(caseId); },
  { immediate: true },
);

onMounted(async () => {
  window.addEventListener('keydown', handleKeydown);
  await Promise.all([refreshSessions(), fetchWidgets()]);
  try {
    const { data } = await api.client.get('/sites', requestOptions);
    sites.value = data.data || [];
    if (sites.value.length === 1) selectedSite.value = sites.value[0].id;
  } catch { /* a conversation can start without a site */ }

  const restored = localStorage.getItem(CONVERSATION_KEY) || '';
  if (restored && conversations.value.some((c) => c.id === restored)) {
    await openConversation(restored);
  } else {
    composerEl.value?.focus();
    scrollChat();
  }
  pollTimer = setInterval(fetchWidgets, 15000);
});

onUnmounted(() => {
  lifetime.abort();
  window.removeEventListener('keydown', handleKeydown);
  clearInterval(pollTimer);
});
</script>

<style scoped>
.sentinel-console {
  --line: rgba(0, 240, 255, 0.22);
  --line-soft: rgba(148, 163, 184, 0.16);
  --panel: rgba(6, 12, 16, 0.92);
  --panel-2: rgba(10, 18, 24, 0.75);
  display: flex;
  flex-direction: column;
  height: 100dvh;
  background:
    radial-gradient(1200px 500px at 70% -10%, rgba(0, 240, 255, 0.06), transparent 60%),
    #04070a;
  color: #e5e7eb;
  font-family: 'JetBrains Mono', ui-monospace, Menlo, monospace;
  font-size: 13px;
  overflow: hidden;
}

/* header */
.console-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  padding: 0.55rem 0.9rem;
  border-bottom: 1px solid var(--line);
  background: var(--panel);
  flex-wrap: wrap;
}
.head-left { display: flex; align-items: center; gap: 0.7rem; min-width: 0; }
.logo-mark { color: #00f0ff; font-size: 1.35rem; text-shadow: 0 0 12px rgba(0, 240, 255, 0.7); }
.head-title { font-weight: 700; letter-spacing: 0.14em; color: #00ff41; white-space: nowrap; }
.head-title .dim { color: #64748b; }
.head-sub { color: #94a3b8; font-size: 0.72rem; max-width: 34rem; }
.head-actions { display: flex; gap: 0.4rem; flex-wrap: wrap; }
.head-btn {
  background: transparent; color: #7dd3fc; border: 1px solid rgba(125, 211, 252, 0.4);
  padding: 0.3rem 0.65rem; font: inherit; font-size: 0.72rem; letter-spacing: 0.06em; cursor: pointer;
}
.head-btn:hover:not(:disabled), .head-btn.active { background: rgba(0, 240, 255, 0.12); color: #fff; }
.head-btn.exit { color: #fda4af; border-color: rgba(253, 164, 175, 0.4); }
.head-btn:disabled, .mini-btn:disabled { opacity: 0.45; cursor: not-allowed; }

/* stat strip */
.stat-strip {
  display: flex; align-items: center; gap: 1.1rem; flex-wrap: wrap;
  padding: 0.35rem 0.9rem; border-bottom: 1px solid var(--line-soft);
  background: rgba(0, 240, 255, 0.03); font-size: 0.72rem; color: #94a3b8;
}
.stat b { color: #e2e8f0; font-size: 0.8rem; }
.stat.warn b { color: #fbbf24; }
.stat.spacer, .spacer { flex: 1; }
.dim { color: #64748b; }
.hide-mobile { margin-left: auto; }

/* body grid */
.console-body {
  flex: 1; min-height: 0; display: grid;
  grid-template-columns: 17rem minmax(0, 1fr) 21rem;
}
.console-body.no-left { grid-template-columns: minmax(0, 1fr) 21rem; }
.console-body.no-right { grid-template-columns: 17rem minmax(0, 1fr); }
.console-body.no-left.no-right { grid-template-columns: minmax(0, 1fr); }
.pane { min-height: 0; min-width: 0; display: flex; flex-direction: column; }
.pane-left { border-right: 1px solid var(--line-soft); background: var(--panel-2); overflow-y: auto; }
.pane-right { border-left: 1px solid var(--line-soft); background: var(--panel-2); overflow-y: auto; }
.pane-section { padding: 0.7rem; border-bottom: 1px solid var(--line-soft); }
.pane-section.grow { flex: 1; }
.pane-head {
  display: flex; align-items: center; justify-content: space-between; gap: 0.5rem;
  font-size: 0.68rem; letter-spacing: 0.16em; color: #7dd3fc; margin-bottom: 0.55rem; font-weight: 700;
}
.pane-head.sticky-head { position: sticky; top: 0; background: var(--panel); padding: 0.7rem 0.7rem 0.45rem; z-index: 2; margin-bottom: 0; border-bottom: 1px solid var(--line-soft); }
.pane-head-actions { display: inline-flex; gap: 0.35rem; }
.pane-empty { color: #64748b; font-size: 0.75rem; line-height: 1.5; }
.pane-error { color: #fda4af; font-size: 0.75rem; margin: 0.3rem 0; }

/* sessions + mini lists */
.session-list, .mini-list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 0.25rem; }
.session-item, .mini-item {
  width: 100%; text-align: left; background: transparent; border: 1px solid transparent;
  color: #cbd5e1; font: inherit; font-size: 0.78rem; padding: 0.45rem 0.55rem; cursor: pointer;
  display: flex; flex-direction: column; gap: 0.1rem;
}
.session-item:hover:not(:disabled), .mini-item:hover { background: rgba(0, 240, 255, 0.07); border-color: var(--line-soft); }
.session-item.active { border-color: rgba(0, 240, 255, 0.45); background: rgba(0, 240, 255, 0.1); color: #fff; }
.session-row { display: flex; gap: 0.35rem; align-items: stretch; }
.session-row .session-item { flex: 1; min-width: 0; }
.session-actions { display: flex; flex-direction: column; gap: 0.25rem; justify-content: center; flex-shrink: 0; }
.session-title, .mini-title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; display: block; width: 100%; }
.session-meta, .mini-meta { color: #64748b; font-size: 0.66rem; }
.mini-item { flex-direction: row; align-items: center; gap: 0.45rem; }
.mini-item .mini-title { flex: 1; min-width: 0; }
.sev { font-size: 0.6rem; font-weight: 700; letter-spacing: 0.08em; padding: 0.05rem 0.3rem; border: 1px solid; flex-shrink: 0; }
.sev.critical, .sev.regression { color: #ff5c7c; border-color: #ff5c7c; background: rgba(255, 0, 50, 0.12); }
.sev.high { color: #ff9a3d; border-color: #ff9a3d; background: rgba(255, 140, 0, 0.1); }
.sev.warning, .sev.medium { color: #fbbf24; border-color: #fbbf24; background: rgba(255, 200, 0, 0.08); }
.sev.info, .sev.low { color: #38bdf8; border-color: #38bdf8; background: rgba(0, 200, 255, 0.08); }

/* chat */
.pane-chat { background: transparent; }
.chat-scroll { flex: 1; min-height: 0; overflow-y: auto; padding: 1.1rem 1.2rem 1.4rem; scroll-behavior: smooth; }
.chat-empty { max-width: 44rem; margin: 8vh auto 0; text-align: center; color: #94a3b8; }
.chat-empty-logo { font-size: 2.4rem; color: #00f0ff; text-shadow: 0 0 18px rgba(0, 240, 255, 0.6); }
.chat-empty h2 { color: #00ff41; letter-spacing: 0.12em; font-size: 1.05rem; margin: 0.6rem 0; }
.chat-empty p { line-height: 1.7; font-size: 0.82rem; }
.quick-prompts { display: flex; flex-direction: column; gap: 0.45rem; margin-top: 1.2rem; align-items: center; }
.quick-prompt {
  background: rgba(0, 240, 255, 0.04); border: 1px solid var(--line-soft); color: #7dd3fc;
  font: inherit; font-size: 0.76rem; padding: 0.5rem 0.9rem; cursor: pointer; max-width: 100%;
}
.quick-prompt:hover:not(:disabled) { border-color: rgba(0, 240, 255, 0.5); color: #fff; }

/* Chat uses the full width of the center column: operator and
   Sentinel messages stretch edge to edge (tables and long evidence
   lines benefit), with only the scroll container padding as margin. */
.msg { margin: 0 0 1.15rem; }
.msg-head { display: flex; align-items: center; gap: 0.7rem; margin-bottom: 0.35rem; font-size: 0.68rem; letter-spacing: 0.14em; }
.msg-who { font-weight: 700; }
.msg.user .msg-who { color: #00ff41; }
.msg.assistant .msg-who { color: #00f0ff; }
.msg-time { color: #475569; letter-spacing: 0; }
.msg-progress { color: #94a3b8; letter-spacing: 0.02em; }
.msg-case { background: none; border: 1px solid var(--line-soft); color: #7dd3fc; font: inherit; font-size: 0.66rem; padding: 0.1rem 0.4rem; cursor: pointer; }
.msg-case:hover { color: #fff; border-color: rgba(0, 240, 255, 0.5); }
.msg-body { font-size: 0.86rem; line-height: 1.65; }
.msg.user .msg-body {
  background: rgba(0, 255, 65, 0.05); border: 1px solid rgba(0, 255, 65, 0.25);
  border-left: 3px solid #00ff41; padding: 0.65rem 0.85rem; white-space: pre-wrap;
}
.msg.assistant .msg-body { border-left: 3px solid rgba(0, 240, 255, 0.5); padding-left: 0.85rem; }
.msg-note { color: #7dd3fc; font-size: 0.75rem; margin-top: 0.4rem; }
.msg-evidence summary { color: #64748b; font-size: 0.72rem; cursor: pointer; margin-top: 0.4rem; }
.msg-evidence pre, .plan-pre {
  background: rgba(0, 0, 0, 0.55); border: 1px solid var(--line-soft); padding: 0.6rem;
  font-size: 0.68rem; max-height: 16rem; overflow: auto; white-space: pre-wrap; word-break: break-word; margin-top: 0.4rem;
}
.cursor-blink { color: #00f0ff; animation: blink 1s steps(1) infinite; }
@keyframes blink { 50% { opacity: 0; } }
.chat-error { margin: 0 0 1rem; color: #fda4af; border: 1px solid rgba(253, 164, 175, 0.4); padding: 0.6rem 0.8rem; font-size: 0.8rem; }

/* composer */
.composer {
  display: flex; gap: 0.6rem; align-items: flex-end;
  padding: 0.7rem 0.9rem calc(0.7rem + env(safe-area-inset-bottom));
  border-top: 1px solid var(--line); background: var(--panel);
}
.composer-site { display: flex; flex-direction: column; gap: 0.2rem; font-size: 0.66rem; color: #94a3b8; letter-spacing: 0.1em; }
.composer-site select, .note-form input, .note-form select, .note-form textarea, .num-input {
  background: rgba(0, 0, 0, 0.5); border: 1px solid var(--line-soft); color: #e2e8f0; font: inherit; font-size: 0.78rem; padding: 0.45rem 0.55rem;
}
.composer-input {
  flex: 1 1 auto; min-width: 0; resize: vertical; max-height: 9rem;
  background: rgba(0, 0, 0, 0.55); border: 1px solid rgba(0, 240, 255, 0.35); color: #fff;
  font: inherit; font-size: 0.86rem; padding: 0.6rem 0.75rem; line-height: 1.5;
}
.composer-input:focus { outline: none; box-shadow: 0 0 0 1px rgba(0, 240, 255, 0.5), 0 0 14px rgba(0, 240, 255, 0.15); }
.send-btn {
  background: rgba(0, 240, 255, 0.12); color: #00f0ff; border: 1px solid #00f0ff;
  font: inherit; font-size: 0.78rem; font-weight: 700; letter-spacing: 0.08em;
  padding: 0.6rem 1.1rem; cursor: pointer; white-space: nowrap;
}
.send-btn:hover:not(:disabled) { background: #00f0ff; color: #000; }
.send-btn:disabled { opacity: 0.4; cursor: not-allowed; }

/* widgets */
.widget { padding: 0.75rem 0.7rem; border-bottom: 1px solid var(--line-soft); }
.widget-head { display: flex; align-items: center; gap: 0.5rem; flex-wrap: wrap; margin-bottom: 0.5rem; }
.widget-head strong, .widget-title { color: #e2e8f0; font-size: 0.8rem; }
.widget-title { flex: 1; min-width: 0; }
.widget-meta { display: flex; gap: 0.7rem; flex-wrap: wrap; color: #64748b; font-size: 0.68rem; margin-bottom: 0.5rem; }
.widget-meta-inline { color: #64748b; font-size: 0.66rem; margin-left: auto; }
.widget-body { font-size: 0.8rem; line-height: 1.6; color: #cbd5e1; }
.widget-body :deep(h1), .widget-body :deep(h2), .widget-body :deep(h3) { color: #00f0ff; font-size: 0.95rem; margin: 0.7em 0 0.35em; }
.widget-body :deep(table) { border-collapse: collapse; font-size: 0.72rem; }
.widget-body :deep(th), .widget-body :deep(td) { border: 1px solid var(--line-soft); padding: 0.25rem 0.45rem; text-align: left; }
.widget-note { color: #94a3b8; font-size: 0.72rem; margin-top: 0.45rem; line-height: 1.55; }
.widget-note.ok { color: #86efac; }
.widget-note.break-all { word-break: break-all; }
.kpi-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 0.45rem; }
.kpi { border: 1px solid var(--line-soft); background: rgba(0, 240, 255, 0.03); padding: 0.5rem 0.6rem; display: flex; flex-direction: column; gap: 0.1rem; }
.kpi b { color: #00ff41; font-size: 1rem; }
.kpi span { color: #64748b; font-size: 0.64rem; letter-spacing: 0.04em; }
.trigger-row { display: flex; align-items: center; gap: 0.6rem; margin-top: 0.6rem; font-size: 0.72rem; color: #94a3b8; }
.num-input { width: 4.5rem; text-align: center; margin-left: 0.3rem; }
.count-badge { font-size: 0.64rem; border: 1px solid rgba(0, 240, 255, 0.4); color: #7dd3fc; padding: 0.05rem 0.35rem; }
.count-badge.warn { border-color: #fbbf24; color: #fbbf24; }

.mini-btn {
  background: transparent; border: 1px solid rgba(125, 211, 252, 0.4); color: #7dd3fc;
  font: inherit; font-size: 0.68rem; padding: 0.22rem 0.5rem; cursor: pointer; white-space: nowrap;
}
.mini-btn:hover:not(:disabled) { color: #fff; background: rgba(0, 240, 255, 0.1); }
.mini-btn.approve { border-color: rgba(0, 255, 65, 0.55); color: #86efac; }
.mini-btn.reject { border-color: rgba(255, 92, 124, 0.55); color: #fda4af; }

.proposal-card, .notif-card, .note-card { border: 1px solid var(--line-soft); background: rgba(0, 0, 0, 0.35); padding: 0.6rem; margin-top: 0.5rem; }
.note-card.rule-disabled { opacity: 0.55; }
.rule-inline-row { display: grid; grid-template-columns: 1fr 1fr; gap: 0.4rem; }
.proposal-head, .notif-head { display: flex; gap: 0.45rem; align-items: baseline; flex-wrap: wrap; font-size: 0.74rem; }
.proposal-summary, .notif-body, .note-card p { color: #cbd5e1; font-size: 0.76rem; line-height: 1.55; margin: 0.4rem 0; white-space: pre-wrap; }
.proposal-actions, .notif-actions { display: flex; gap: 0.45rem; align-items: center; flex-wrap: wrap; margin-top: 0.5rem; font-size: 0.7rem; }
.proposal-card details summary, .widget details summary { color: #64748b; font-size: 0.72rem; cursor: pointer; }
.notif-card.critical { border-color: rgba(255, 92, 124, 0.5); }
.notif-body { color: #94a3b8; }
.note-form { display: flex; flex-direction: column; gap: 0.4rem; }
.note-form textarea { resize: vertical; }
.note-card strong { font-size: 0.76rem; }

/* status bar */
.status-bar {
  display: flex; align-items: center; gap: 0.9rem;
  padding: 0.3rem 0.9rem; border-top: 1px solid var(--line);
  background: var(--panel); font-size: 0.68rem; color: #94a3b8; flex-wrap: wrap;
}
.status-dot { width: 8px; height: 8px; border-radius: 50%; background: #00ff41; box-shadow: 0 0 8px rgba(0, 255, 65, 0.8); flex-shrink: 0; }
.status-dot.busy { background: #fbbf24; box-shadow: 0 0 8px rgba(251, 191, 36, 0.8); animation: blink 1s steps(1) infinite; }

/* responsive: panes become overlays/stacked toggles */
@media (max-width: 1023px) {
  .console-body, .console-body.no-left, .console-body.no-right, .console-body.no-left.no-right {
    grid-template-columns: minmax(0, 1fr);
  }
  .pane-left, .pane-right {
    position: fixed; top: 0; bottom: 0; width: min(20rem, 88vw); z-index: 30;
    box-shadow: 0 0 40px rgba(0, 0, 0, 0.7);
  }
  .pane-left { left: 0; }
  .pane-right { right: 0; }
  .hide-mobile { display: none; }
  .head-sub { display: none; }
  .chat-scroll { padding: 0.9rem 0.8rem 1.2rem; }
}
</style>
