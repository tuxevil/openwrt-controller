<template>
  <div
    v-if="(items.length || permissionState === 'default') && !onSentinelConsole"
    class="fixed bottom-4 right-4 z-[70] w-[min(22rem,calc(100vw-2rem))] space-y-2 font-mono"
    role="status"
    aria-live="polite"
  >
    <div
      v-if="permissionState === 'default'"
      class="border border-neon-cyan/50 bg-panel/95 p-3 text-xs text-neon-cyan clip-chamfer-sm shadow-[0_0_24px_rgba(0,240,255,0.18)]"
    >
      <div class="font-bold tracking-widest">AVISOS DE SENTINEL</div>
      <p class="mt-1 text-gray-200">Permitir notificaciones del navegador para alertas importantes.</p>
      <button type="button" class="mt-2 border border-neon-cyan/60 px-2.5 py-1.5 text-[10px] font-bold tracking-widest hover:bg-neon-cyan hover:text-black" @click="activatePermission">
        ACTIVAR
      </button>
      <button type="button" class="ml-2 px-2 py-1.5 text-[10px] tracking-widest text-muted hover:text-white" @click="dismissPermissionPrompt">
        AHORA NO
      </button>
    </div>

    <article
      v-for="item in items"
      :key="item.id"
      class="border bg-panel/95 p-3 text-xs clip-chamfer-sm shadow-[0_0_24px_rgba(0,0,0,0.55)]"
      :class="item.severity === 'CRITICAL' || item.severity === 'REGRESSION' ? 'border-neon-red/70 text-red-100' : 'border-neon-cyan/50 text-cyan-50'"
    >
      <div class="flex items-start justify-between gap-3">
        <div class="font-bold tracking-wide">{{ item.title }}</div>
        <span class="shrink-0 border border-current px-1.5 py-0.5 text-[9px] font-bold tracking-widest">{{ item.severity }}</span>
      </div>
      <p class="mt-1 whitespace-pre-wrap text-gray-200">{{ item.body }}</p>
      <div class="mt-2 flex flex-wrap gap-2">
        <button type="button" class="border border-current px-2 py-1 text-[10px] font-bold tracking-widest hover:bg-white hover:text-black" @click="ack(item)">
          ENTENDIDO
        </button>
        <button v-if="item.case_id" type="button" class="px-2 py-1 text-[10px] tracking-widest underline" @click="openSentinel(item)">
          VER CASO
        </button>
      </div>
    </article>
  </div>
</template>

<script setup>
import { onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { computed } from 'vue'
import api from '../services/api'
import {
  browserNotificationSupport,
  requestBrowserNotificationPermission,
  showBrowserNotification
} from '../services/sentinelNotifications.js'

const router = useRouter()
const route = useRoute()
// The Sentinel Operator Console has its own alerts widget; the floating
// inbox would duplicate it there. Browser OS notifications still fire.
const onSentinelConsole = computed(() => route?.path === '/global/sentinel')
const items = ref([])
const permissionState = ref(browserNotificationSupport())
const seenIds = new Set()
let timer = null
let permissionDismissed = false

async function ack(item) {
  items.value = items.value.filter((current) => current.id !== item.id)
  try {
    await api.client.post(`/sentinel/notifications/${item.id}/ack`, {})
  } catch {
    // Keep the inbox item hidden locally; it will reappear on a later poll if ack failed.
    seenIds.delete(item.id)
  }
}

async function fetchNotifications() {
  if (permissionDismissed && items.value.length === 0) return
  try {
    const { data } = await api.client.get('/sentinel/notifications?unread=true&limit=20')
    const fetched = data.data || []
    items.value = fetched
    for (const item of fetched) {
      if (!seenIds.has(item.id)) {
        seenIds.add(item.id)
        permissionState.value = browserNotificationSupport()
        // Keep the in-app inbox item until the operator acknowledges
        // it. Auto-acking here made the browser notification the only
        // visible copy, so the alert could not be found in the
        // dashboard afterwards.
        showBrowserNotification(item)
      }
    }
  } catch {
    // Notification polling is non-critical; the dashboard remains usable.
  }
}

async function activatePermission() {
  permissionState.value = await requestBrowserNotificationPermission()
  if (permissionState.value === 'granted') {
    permissionDismissed = false
    await fetchNotifications()
  }
}

function dismissPermissionPrompt() {
  permissionDismissed = true
  permissionState.value = 'dismissed'
}

function openSentinel(item) {
  void ack(item)
  if (item.case_id) {
    router.push({ path: '/global/sentinel', query: { case_id: item.case_id } })
  } else {
    router.push('/global/sentinel')
  }
}

onMounted(() => {
  permissionState.value = browserNotificationSupport()
  fetchNotifications()
  timer = setInterval(fetchNotifications, 30000)
})

onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>
