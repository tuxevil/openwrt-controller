<template>
  <div class="matrix-container">
    <div class="header">
      <h1 class="neon-purple">SENTINEL AI: <span class="neon-cyan">GLOBAL PULSE</span></h1>
      <p class="subtitle">Automated Multi-Device Anomaly Correlation</p>
    </div>

    <div class="notifications-panel" id="sentinel-notifications">
      <div class="notifications-head">
        <h2 class="neon-cyan">SENTINEL ALERTS</h2>
        <span v-if="notificationsUnread" class="notif-count">{{ notificationsUnread }} SIN LEER</span>
        <button type="button" class="action-btn neon-btn" @click="toggleNotificationsHistory">
          {{ showNotificationHistory ? 'Solo no leídas' : 'Ver historial' }}
        </button>
      </div>
      <p v-if="notificationsError" class="error-msg">{{ notificationsError }}</p>
      <p v-if="!notifications.length" class="notif-empty">
        {{ showNotificationHistory ? 'No hay notificaciones registradas.' : 'Sin notificaciones pendientes.' }}
      </p>
      <article
        v-for="notification in notifications"
        :key="notification.id"
        class="notif-item"
        :class="notification.severity === 'CRITICAL' || notification.severity === 'REGRESSION' ? 'notif-critical' : ''"
      >
        <div class="notif-main">
          <span class="severity-badge" :class="notification.severity.toLowerCase()">{{ notification.severity }}</span>
          <strong>{{ notification.title }}</strong>
          <span class="operator-case-status">{{ notification.event }}</span>
        </div>
        <p>{{ notification.body }}</p>
        <div class="notif-actions">
          <span class="notif-time">{{ new Date(notification.created_at).toLocaleString() }}</span>
          <button v-if="notification.case_id" type="button" class="notif-link" @click="openNotificationCase(notification)">
            Ver caso
          </button>
          <button v-if="!notification.acknowledged_at" type="button" class="notif-link" @click="ackNotification(notification)">
            Entendido
          </button>
          <span v-else class="notif-time">
            Revisado por {{ notification.acknowledged_by || 'operador' }}
          </span>
        </div>
      </article>
    </div>

    <SentinelConversation />

    <div class="manual-trigger-panel">
      <div class="trigger-controls">
        <label for="log-limit">Log Review Limit:</label>
        <input type="number" id="log-limit" v-model="triggerLimit" min="10" max="1000" class="neon-input" />
        <button @click="triggerManual" :disabled="triggering" class="action-btn neon-btn">
          <span v-if="triggering" class="internal-spinner"></span>
          <span v-else>Execute Sentinel AI</span>
        </button>
      </div>
      <p v-if="triggerError" class="error-msg">{{ triggerError }}</p>
    </div>

    <p v-if="queuedOperation" class="mb-3" role="status">{{ queuedOperation }}</p>
    <div class="operator-panel" v-if="operatorCases.length || proposals.length">
      <h2 class="neon-cyan">SENTINEL OPERATOR QUEUE</h2>
      <div v-for="item in operatorCases" :key="item.id" class="operator-case">
        <span class="severity-badge" :class="item.severity.toLowerCase()">{{ item.severity }}</span>
        <span class="operator-case-title">{{ item.title }}</span>
        <span class="operator-case-status">{{ item.status }}</span>
        <p>{{ item.summary }}</p>
        <p v-if="item.acknowledged_at">
          Revisado por {{ item.acknowledged_by }} · {{ new Date(item.acknowledged_at).toLocaleString() }}
        </p>
        <button v-else-if="item.source !== 'operator_chat'" type="button"
          class="action-btn neon-btn" :disabled="acknowledging"
          @click="acknowledgeCase(item)">Marcar como revisado</button>
      </div>
      <div v-for="proposal in proposals" :key="proposal.id" class="operator-proposal">
        <div><strong>ACTION PROPOSAL</strong> · {{ proposal.device_id }} · {{ proposal.config }}</div>
        <p>{{ proposal.summary }}</p>
        <details class="mb-2">
          <summary>Revisar plan de cambio</summary>
          <p v-if="proposal.case_id">Caso {{ proposal.case_id }}</p>
          <p>Vence {{ new Date(proposal.expires_at).toLocaleString() }}</p>
          <p v-if="proposal.blocked_reason" role="alert">{{ proposal.blocked_reason }}</p>
          <p v-if="proposal.plan?.plan_hash" class="break-all">Hash del plan {{ proposal.plan.plan_hash }}</p>
          <pre v-if="proposal.plan?.commands?.length" class="my-2 max-h-64 overflow-auto whitespace-pre-wrap break-words text-xs">{{ JSON.stringify(proposal.plan.commands, null, 2) }}</pre>
          <p v-if="proposal.plan?.health_checks?.length">Comprobaciones {{ proposal.plan.health_checks.join(', ') }}</p>
          <button type="button" class="action-btn neon-btn"
            :disabled="approving || !proposal.plan?.plan_hash || !proposal.plan?.commands?.length || !!proposal.blocked_reason"
            @click="approveProposal(proposal)">Aprobar y encolar</button>
        </details>
        <button type="button" class="action-btn reject-btn" :disabled="approving" @click="rejectProposal(proposal)">Rechazar</button>
      </div>
    </div>

    <div class="notes-panel">
      <h2 class="neon-cyan">INFRASTRUCTURE NOTES</h2>
      <form class="notes-form" @submit.prevent="createNote">
        <input v-model="noteForm.site_id" placeholder="Site UUID (optional)" class="neon-input note-input" />
        <input v-model="noteForm.device_id" placeholder="Device ID (optional)" class="neon-input note-input" />
        <input v-model="noteForm.title" placeholder="Note title" class="neon-input note-input" required />
        <textarea v-model="noteForm.content" placeholder="Role, dependency, service expectation..." class="note-textarea" required></textarea>
        <button class="action-btn neon-btn" type="submit" :disabled="savingNote">{{ editingNoteId ? 'Update note' : 'Save note' }}</button>
        <button v-if="editingNoteId" class="note-delete" type="button" @click="cancelEdit">Cancel</button>
      </form>
      <div v-for="note in operatorNotes" :key="note.id" class="operator-note">
        <div><strong>{{ note.title }}</strong> <span class="operator-case-status">{{ note.site_id || note.device_id || 'fleet' }}</span></div>
        <p>{{ note.content }}</p>
        <button class="note-delete" @click="startEdit(note)">Edit</button>
        <button class="note-delete" @click="deleteNote(note)">Delete</button>
      </div>
    </div>

    <div v-if="loading" class="loading">
      <div class="spinner"></div>
      <p>Establishing neural link...</p>
    </div>

    <div v-else-if="insights.length === 0" class="empty">
      <p>No critical anomalies detected in the fleet.</p>
    </div>

    <div v-else class="timeline">
      <div v-for="insight in insights" :key="insight.id" class="insight-card" :class="'severity-' + insight.severity.toLowerCase()">
        <div class="card-header">
          <div class="correlation-badge neon-cyan-bg">{{ insight.correlation_id }}</div>
          <div class="timestamp">{{ new Date(insight.created_at).toLocaleString() }}</div>
        </div>
        
        <div class="metrics">
          <span class="severity-badge" :class="insight.severity.toLowerCase()">{{ insight.severity }} RISK</span>
          <div class="meta-row" v-if="insight.llm_model || insight.tokens_used">
            <span class="meta-tag" v-if="insight.llm_model">
              <span class="meta-icon">🤖</span> {{ insight.llm_model }}
            </span>
            <span class="meta-tag" v-if="insight.tokens_used > 0">
              <span class="meta-icon">⚡</span> {{ insight.tokens_used.toLocaleString() }} tokens
            </span>
          </div>
        </div>

        <div class="diagnosis-block">
          <div class="diagnosis-text" v-html="renderMarkdown(insight.diagnosis)"></div>
        </div>

        <div class="involved-devices">
          <h4>Correlated Vectors:</h4>
          <div class="device-tags">
            <span v-for="dev in insight.involved_devices" :key="dev" class="device-tag">
              <span class="connector"></span> {{ dev }}
            </span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, onUnmounted } from 'vue';
import { useRouter } from 'vue-router';
import { marked } from 'marked';
import DOMPurify from 'dompurify';
import api from '../services/api';
import SentinelConversation from '../components/SentinelConversation.vue';

const router = useRouter();

const renderMarkdown = (text) => {
  if (!text) return '';
  return DOMPurify.sanitize(marked.parse(text));
};

const insights = ref([]);
const loading = ref(true);
let pollInterval = null;

const triggerLimit = ref(100);
const triggering = ref(false);
const triggerError = ref('');
const operatorCases = ref([]);
const acknowledging = ref(false);
const proposals = ref([]);
const approving = ref(false);
const queuedOperation = ref('');
const operatorNotes = ref([]);
const savingNote = ref(false);
const editingNoteId = ref('');
const noteForm = ref({ site_id: '', device_id: '', title: '', content: '' });
const notifications = ref([]);
const notificationsUnread = ref(0);
const notificationsError = ref('');
// Open on the recent history: alerts that were already acknowledged
// used to disappear from the dashboard entirely, which made them
// impossible to find after the browser notification fired.
const showNotificationHistory = ref(true);

const fetchNotifications = async () => {
  try {
    const { data } = await api.client.get(
      `/sentinel/notifications?unread=${showNotificationHistory.value ? 'false' : 'true'}&limit=20`);
    notifications.value = data.data || [];
    notificationsUnread.value = notifications.value.filter((item) => !item.acknowledged_at).length;
    notificationsError.value = '';
  } catch (e) {
    notificationsError.value = e.response?.data?.error?.message || 'No se pudieron cargar las notificaciones.';
  }
};

const toggleNotificationsHistory = async () => {
  showNotificationHistory.value = !showNotificationHistory.value;
  await fetchNotifications();
};

const ackNotification = async (notification) => {
  try {
    await api.client.post(`/sentinel/notifications/${notification.id}/ack`, {});
    await fetchNotifications();
  } catch (e) {
    notificationsError.value = e.response?.data?.error?.message || 'No se pudo registrar el acuse.';
  }
};

const openNotificationCase = (notification) => {
  if (!notification.case_id) return;
  router.push({ path: '/global/sentinel', query: { case_id: notification.case_id } });
  document.querySelector('.operator-panel')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
};

const fetchInsights = async () => {
  try {
    const token = localStorage.getItem('jwt_token');
    const res = await fetch('/api/global/sentinel', {
      headers: { 'Authorization': `Bearer ${token}` }
    });
    if (!res.ok) throw new Error('Failed to fetch AI insights');
    const data = await res.json();
    if (data.status === 'success') {
      insights.value = data.insights || [];
    }
  } catch (e) {
    console.error('Sentinel fetch error:', e);
  } finally {
    loading.value = false;
  }
};

const fetchOperatorState = async () => {
  try {
    const [casesResponse, proposalsResponse, notesResponse] = await Promise.all([
      api.client.get('/sentinel/cases?limit=20'),
      api.client.get('/sentinel/proposals?status=PENDING&limit=20'),
      api.client.get('/sentinel/notes?limit=20')
    ]);
    operatorCases.value = casesResponse.data.data || [];
    proposals.value = proposalsResponse.data.data || [];
    operatorNotes.value = notesResponse.data.data || [];
  } catch (e) {
    console.error('Sentinel operator state error:', e);
  }
};

const createNote = async () => {
  if (savingNote.value) return;
  savingNote.value = true;
  try {
    if (editingNoteId.value) {
      await api.client.patch(`/sentinel/notes/${editingNoteId.value}`, {
        title: noteForm.value.title,
        content: noteForm.value.content
      });
    } else {
      await api.client.post('/sentinel/notes', noteForm.value);
    }
    noteForm.value = { site_id: '', device_id: '', title: '', content: '' };
    editingNoteId.value = '';
    await fetchOperatorState();
  } catch (e) {
    triggerError.value = e.response?.data?.error?.message || e.message;
  } finally {
    savingNote.value = false;
  }
};

const startEdit = (note) => {
  editingNoteId.value = note.id;
  noteForm.value = {
    site_id: note.site_id || '',
    device_id: note.device_id || '',
    title: note.title,
    content: note.content
  };
};

const cancelEdit = () => {
  editingNoteId.value = '';
  noteForm.value = { site_id: '', device_id: '', title: '', content: '' };
};

const deleteNote = async (note) => {
  try {
    await api.client.delete(`/sentinel/notes/${note.id}`);
    await fetchOperatorState();
  } catch (e) {
    triggerError.value = e.response?.data?.error?.message || e.message;
  }
};

const acknowledgeCase = async (item) => {
  acknowledging.value = true;
  triggerError.value = '';
  try {
    const { data } = await api.client.post(`/sentinel/cases/${item.id}/acknowledge`);
    operatorCases.value = operatorCases.value.map(current =>
      current.id === item.id ? { ...current, ...data } : current);
  } catch (error) {
    triggerError.value = error.response?.data?.error?.message || 'No se pudo registrar el acuse.';
  } finally {
    acknowledging.value = false;
  }
};

const approveProposal = async (proposal) => {
  if (approving.value || proposal.blocked_reason || !proposal.plan?.plan_hash || !proposal.plan?.commands?.length) return;
  if (!window.confirm(`¿Aprobar el plan ${proposal.plan.plan_hash} para ${proposal.device_id}?`)) return;
  approving.value = true;
  triggerError.value = '';
  queuedOperation.value = '';
  try {
    const { data } = await api.client.post(`/sentinel/proposals/${proposal.id}/approve`);
    queuedOperation.value = `Operación ${data.operation_id} encolada para ${proposal.device_id}, generación ${data.generation}.`;
    await fetchOperatorState();
  } catch (e) {
    triggerError.value = e.response?.data?.error?.message || e.message;
  } finally {
    approving.value = false;
  }
};

const rejectProposal = async (proposal) => {
  try {
    await api.client.post(`/sentinel/proposals/${proposal.id}/reject`, { reason: 'Rejected from Sentinel console' });
    await fetchOperatorState();
  } catch (e) {
    triggerError.value = e.response?.data?.error?.message || e.message;
  }
};

const triggerManual = async () => {
  if (triggering.value) return;
  triggering.value = true;
  triggerError.value = '';
  
  try {
    const token = localStorage.getItem('jwt_token');
    const res = await fetch('/api/global/sentinel/trigger', {
      method: 'POST',
      headers: {
        'Authorization': `Bearer ${token}`,
        'Content-Type': 'application/json'
      },
      body: JSON.stringify({ limit: triggerLimit.value })
    });
    
    if (!res.ok) {
      const errorText = await res.text();
      throw new Error(errorText || 'Manual execution failed');
    }
    
    // Refresh insights table to show new diagnosis
    await fetchInsights();
  } catch (e) {
    console.error('Manual trigger error:', e);
    triggerError.value = e.message;
  } finally {
    triggering.value = false;
  }
};

onMounted(() => {
  fetchInsights();
  fetchOperatorState();
  fetchNotifications();
  pollInterval = setInterval(() => {
    fetchInsights();
    fetchOperatorState();
    fetchNotifications();
  }, 15000);
});

onUnmounted(() => {
  if (pollInterval) clearInterval(pollInterval);
});
</script>

<style scoped>
.matrix-container {
  padding: 1rem;
  background-color: #050607;
  min-height: 100%;
  color: #e5e7eb;
  font-family: 'JetBrains Mono', 'Fira Code', monospace;
}

@media (min-width: 640px) {
  .matrix-container {
    padding: 1.5rem 2rem;
  }
}

.header {
  text-align: center;
  margin-bottom: 1.75rem;
  border-bottom: 1px solid rgba(0, 240, 255, 0.28);
  padding-bottom: 1.25rem;
}

h1 {
  font-size: clamp(1.35rem, 3.5vw, 2.15rem);
  margin: 0;
  letter-spacing: 2px;
}

.neon-purple {
  color: #00ff41;
  text-shadow: 0 0 10px rgba(0, 255, 65, 0.45);
}

.neon-cyan {
  color: #00f0ff;
  text-shadow: 0 0 10px rgba(0, 240, 255, 0.45);
}

.neon-cyan-bg {
  background-color: rgba(0, 240, 255, 0.1);
  border: 1px solid #00f0ff;
  color: #00f0ff;
  box-shadow: 0 0 8px rgba(0, 240, 255, 0.35);
}

.subtitle {
  color: #7b8a97;
  margin-top: 0.4rem;
  font-size: 0.85rem;
}

.loading, .empty {
  text-align: center;
  color: #00ffff;
  margin-top: 5rem;
  font-size: 1.2rem;
}

.spinner {
  width: 40px;
  height: 40px;
  border: 3px solid rgba(0, 255, 255, 0.3);
  border-top-color: #00ffff;
  border-radius: 50%;
  animation: spin 1s linear infinite;
  margin: 0 auto 1rem;
}

@keyframes spin {
  to { transform: rotate(360deg); }
}

.timeline {
  display: flex;
  flex-direction: column;
  gap: 2rem;
  width: 95%;
  max-width: 95%;
  margin: 0 auto;
  position: relative;
}

.timeline::before {
  content: '';
  position: absolute;
  top: 0;
  bottom: 0;
  left: 20px;
  width: 2px;
  background: linear-gradient(to bottom, #bc13fe, #00ffff);
  opacity: 0.5;
}

.insight-card {
  background: rgba(10, 10, 25, 0.8);
  border: 1px solid rgba(188, 19, 254, 0.3);
  border-radius: 8px;
  padding: 1.5rem;
  margin-left: 50px;
  position: relative;
  transition: transform 0.2s, box-shadow 0.2s;
}

.insight-card:hover {
  transform: translateY(-2px);
  box-shadow: 0 5px 15px rgba(188, 19, 254, 0.2);
}

.insight-card::before {
  content: '';
  position: absolute;
  left: -35px;
  top: 20px;
  width: 12px;
  height: 12px;
  border-radius: 50%;
  background: #bc13fe;
  box-shadow: 0 0 10px #bc13fe;
}

.card-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 1rem;
}

.correlation-badge {
  padding: 0.25rem 0.75rem;
  border-radius: 4px;
  font-size: 0.85rem;
  font-weight: bold;
}

.timestamp {
  color: #aaa;
  font-size: 0.9rem;
}

.metrics {
  margin-bottom: 1rem;
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.meta-row {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-top: 0.25rem;
}

.meta-tag {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  background: rgba(0, 255, 255, 0.05);
  border: 1px solid rgba(0, 255, 255, 0.25);
  color: #7af;
  padding: 0.2rem 0.6rem;
  border-radius: 4px;
  font-size: 0.8rem;
  font-family: 'Courier New', monospace;
}

.meta-icon {
  font-size: 0.85rem;
}

.severity-badge {
  padding: 0.25rem 0.75rem;
  border-radius: 4px;
  font-weight: bold;
  font-size: 0.85rem;
  display: inline-block;
  align-self: flex-start;
}

.severity-badge.critical {
  background: rgba(255, 0, 50, 0.1);
  color: #ff0032;
  border: 1px solid #ff0032;
  box-shadow: 0 0 10px rgba(255, 0, 50, 0.5);
}

.severity-badge.high {
  background: rgba(255, 100, 0, 0.1);
  color: #ff6400;
  border: 1px solid #ff6400;
}

.severity-badge.medium {
  background: rgba(255, 200, 0, 0.1);
  color: #ffc800;
  border: 1px solid #ffc800;
}

.severity-badge.low {
  background: rgba(0, 200, 255, 0.1);
  color: #00c8ff;
  border: 1px solid #00c8ff;
}

.diagnosis-block {
  background: rgba(0, 0, 0, 0.4);
  padding: 1rem;
  border-left: 3px solid #bc13fe;
  margin-bottom: 1.5rem;
}

.diagnosis-text {
  margin: 0;
  line-height: 1.6;
  color: #eee;
}

/* Markdown prose styles scoped within the diagnosis block */
.diagnosis-block :deep(h1),
.diagnosis-block :deep(h2),
.diagnosis-block :deep(h3),
.diagnosis-block :deep(h4) {
  color: #bc13fe;
  margin: 1rem 0 0.5rem;
  text-shadow: 0 0 8px rgba(188, 19, 254, 0.4);
}
.diagnosis-block :deep(p) {
  margin: 0.5rem 0;
  color: #eee;
}
.diagnosis-block :deep(ul),
.diagnosis-block :deep(ol) {
  padding-left: 1.5rem;
  margin: 0.5rem 0;
  color: #eee;
}
.diagnosis-block :deep(li) {
  margin: 0.25rem 0;
}
.diagnosis-block :deep(strong) {
  color: #00ffff;
}
.diagnosis-block :deep(em) {
  color: #e0b0ff;
}
.diagnosis-block :deep(code) {
  background: rgba(0,255,255,0.1);
  color: #00ffff;
  padding: 0.1rem 0.35rem;
  border-radius: 3px;
  font-family: 'Courier New', monospace;
  font-size: 0.9em;
}
.diagnosis-block :deep(pre) {
  background: rgba(0,0,0,0.5);
  border: 1px solid rgba(0,255,255,0.2);
  border-radius: 4px;
  padding: 0.75rem;
  overflow-x: auto;
  margin: 0.75rem 0;
}
.diagnosis-block :deep(pre code) {
  background: none;
  padding: 0;
}
.diagnosis-block :deep(blockquote) {
  border-left: 3px solid #bc13fe;
  margin: 0.5rem 0;
  padding-left: 1rem;
  color: #aaa;
}
.diagnosis-block :deep(hr) {
  border: none;
  border-top: 1px solid rgba(188, 19, 254, 0.3);
  margin: 1rem 0;
}
.diagnosis-block :deep(table) {
  border-collapse: collapse;
  width: 100%;
  margin: 0.5rem 0;
}
.diagnosis-block :deep(th) {
  background: rgba(188, 19, 254, 0.2);
  color: #00ffff;
  padding: 0.4rem 0.75rem;
  border: 1px solid rgba(188, 19, 254, 0.4);
}
.diagnosis-block :deep(td) {
  padding: 0.4rem 0.75rem;
  border: 1px solid rgba(188, 19, 254, 0.2);
  color: #eee;
}

.involved-devices h4 {
  margin: 0 0 0.5rem 0;
  color: #00ffff;
  font-size: 0.9rem;
  text-transform: uppercase;
}

.device-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.device-tag {
  background: rgba(188, 19, 254, 0.1);
  border: 1px solid rgba(188, 19, 254, 0.5);
  color: #e0b0ff;
  padding: 0.25rem 0.5rem;
  border-radius: 4px;
  font-size: 0.85rem;
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.connector {
  width: 6px;
  height: 6px;
  background: #00ffff;
  border-radius: 50%;
  box-shadow: 0 0 5px #00ffff;
}

.manual-trigger-panel {
  width: 95%;
  max-width: 95%;
  margin: 0 auto 3rem auto;
  padding: 1.5rem;
  background: rgba(188, 19, 254, 0.05);
  border: 1px solid rgba(188, 19, 254, 0.4);
  border-radius: 8px;
  text-align: center;
}

.notifications-panel {
  width: 95%;
  max-width: 95%;
  margin: 0 auto 2rem;
  padding: 1.5rem;
  background: rgba(0, 240, 255, 0.04);
  border: 1px solid rgba(0, 240, 255, 0.35);
  border-radius: 8px;
}

.notifications-head {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
  margin-bottom: 0.75rem;
}

.notifications-head h2 {
  margin: 0;
  font-size: 1rem;
  letter-spacing: 0.18em;
}

.notif-count {
  color: #ffcf4d;
  border: 1px solid #ffcf4d;
  padding: 0 0.4rem;
  font-size: 0.7rem;
  letter-spacing: 0.12em;
}

.notif-empty {
  color: #7b8a97;
  font-size: 0.85rem;
}

.notif-item {
  padding: 0.85rem;
  margin-top: 0.6rem;
  border: 1px solid rgba(0, 240, 255, 0.25);
  background: rgba(10, 10, 25, 0.7);
}

.notif-item.notif-critical {
  border-color: rgba(255, 92, 124, 0.55);
  background: rgba(60, 0, 12, 0.35);
}

.notif-main {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  flex-wrap: wrap;
}

.notif-main strong {
  color: #fff;
}

.notif-item p {
  margin: 0.5rem 0;
  color: #bbb;
  white-space: pre-wrap;
}

.notif-actions {
  display: flex;
  align-items: center;
  gap: 0.9rem;
  flex-wrap: wrap;
}

.notif-time {
  color: #7b8a97;
  font-size: 0.75rem;
}

.notif-link {
  background: none;
  border: none;
  color: #00f0ff;
  text-decoration: underline;
  cursor: pointer;
  font: inherit;
  font-size: 0.78rem;
  padding: 0;
}

.notif-link:hover {
  color: #fff;
}

.operator-panel {
  width: 95%;
  max-width: 95%;
  margin: 0 auto 3rem;
  padding: 1.5rem;
  background: rgba(0, 255, 255, 0.04);
  border: 1px solid rgba(0, 255, 255, 0.35);
  border-radius: 8px;
}

.operator-panel h2 {
  margin: 0 0 1rem;
  font-size: 1rem;
  letter-spacing: 0.18em;
}

.operator-case, .operator-proposal {
  padding: 0.9rem;
  margin-top: 0.75rem;
  border: 1px solid rgba(188, 19, 254, 0.3);
  background: rgba(10, 10, 25, 0.7);
}

.operator-case-title, .operator-case-status {
  margin-left: 0.75rem;
  color: #fff;
}

.operator-case-status {
  color: #888;
  font-size: 0.8rem;
}

.operator-case p, .operator-proposal p {
  margin: 0.6rem 0;
  color: #bbb;
}

.reject-btn {
  color: #ff5c7c;
  border-color: #ff5c7c;
  margin-left: 0.5rem;
}

.notes-panel {
  width: 95%;
  max-width: 95%;
  margin: 0 auto 3rem;
  padding: 1.5rem;
  border: 1px solid rgba(57, 255, 20, 0.3);
  background: rgba(57, 255, 20, 0.03);
  border-radius: 8px;
}

.notes-panel h2 {
  margin: 0 0 1rem;
  font-size: 1rem;
  letter-spacing: 0.18em;
}

.notes-form {
  display: flex;
  gap: 0.6rem;
  flex-wrap: wrap;
  align-items: center;
}

.note-input {
  width: 180px;
  text-align: left;
}

.note-textarea {
  min-width: 280px;
  min-height: 70px;
  flex: 1;
  color: #fff;
  background: rgba(0, 0, 0, 0.5);
  border: 1px solid rgba(57, 255, 20, 0.4);
  padding: 0.5rem;
  border-radius: 4px;
}

.operator-note {
  border-top: 1px solid rgba(57, 255, 20, 0.2);
  margin-top: 1rem;
  padding-top: 0.8rem;
  color: #bbb;
}

.operator-note p {
  margin: 0.4rem 0;
  white-space: pre-wrap;
}

.note-delete {
  color: #ff5c7c;
  background: transparent;
  border: 0;
  cursor: pointer;
  padding: 0;
}

.trigger-controls {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 1rem;
  flex-wrap: wrap;
}

.trigger-controls label {
  color: #00ffff;
  font-weight: bold;
}

.neon-input {
  background: rgba(0, 0, 0, 0.5);
  border: 1px solid #bc13fe;
  color: #e0b0ff;
  padding: 0.5rem;
  border-radius: 4px;
  width: 100px;
  text-align: center;
}

.neon-input:focus {
  outline: none;
  box-shadow: 0 0 10px rgba(188, 19, 254, 0.5);
}

.action-btn {
  padding: 0.5rem 1.5rem;
  background: transparent;
  color: #00ffff;
  border: 1px solid #00ffff;
  border-radius: 4px;
  cursor: pointer;
  font-weight: bold;
  transition: all 0.2s;
  display: flex;
  align-items: center;
  justify-content: center;
  min-width: 180px;
}

.action-btn:hover:not(:disabled) {
  background: rgba(0, 255, 255, 0.1);
  box-shadow: 0 0 10px rgba(0, 255, 255, 0.5);
}

.action-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.error-msg {
  color: #ff0032;
  margin-top: 1rem;
  font-size: 0.9rem;
}

.internal-spinner {
  width: 16px;
  height: 16px;
  border: 2px solid rgba(0, 255, 255, 0.3);
  border-top-color: #00ffff;
  border-radius: 50%;
  animation: spin 1s linear infinite;
}

</style>
