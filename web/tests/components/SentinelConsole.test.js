// @vitest-environment happy-dom

import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import SentinelConsole from '../../src/views/SentinelConsole.vue'
import api from '../../src/services/api.js'

const streamMocks = vi.hoisted(() => ({
  streamSentinelRun: vi.fn(),
}))

vi.mock('../../src/services/sentinelStream.js', () => ({
  streamSentinelRun: streamMocks.streamSentinelRun,
}))

vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal()
  return {
    ...actual,
    useRouter: () => ({ push: vi.fn() }),
    useRoute: () => ({ query: {}, path: '/global/sentinel' }),
  }
})

const SESSIONS = [
  { id: 'conv-1', title: 'Salud de mr8300', updated_at: '2026-12-11T02:00:00Z' },
  { id: 'conv-2', title: 'DNS del sitio', updated_at: '2026-12-10T22:00:00Z' },
]

const CASES = [
  {
    id: 'case-1',
    severity: 'HIGH',
    status: 'OPEN',
    title: 'CPU_OVERLOAD recurrente en mr8300',
    summary: 'La carga supera 4.0 en dos muestras consecutivas.',
    source: 'incident',
    device_id: 'e8:9f:80:14:69:c5',
    created_at: '2026-12-11T01:22:19Z',
    evidence: { incident_type: 'CPU_OVERLOAD' },
  },
]

const PROPOSALS = [
  {
    id: 'prop-1',
    device_id: 'e8:9f:80:14:69:c5',
    config: 'sqm',
    summary: 'Quitar ack-filter de CAKE',
    status: 'PENDING',
    case_id: 'case-1',
    expires_at: '2026-12-12T00:00:00Z',
    plan: { plan_hash: 'abc123', commands: [{ action: 'set', config: 'sqm', section: 'eth1', option: 'eqdisc_opts', value: 'nat' }], health_checks: ['10.128.128.1'] },
  },
]

const NOTIFICATIONS = [
  {
    id: 'notif-1',
    severity: 'HIGH',
    title: 'Sentinel creó una propuesta para tu aprobación',
    body: 'Revisa el plan en la consola.',
    event: 'proposal_pending',
    case_id: 'case-1',
    acknowledged_at: null,
    created_at: '2026-12-11T02:34:29Z',
  },
]

function mockApi({ sessions = SESSIONS } = {}) {
  vi.spyOn(api.client, 'get').mockImplementation(async (url) => {
    if (url === '/sentinel/conversations?archived=true') {
      return { data: { data: [{ id: 'conv-old', title: 'Sesión vieja', status: 'ARCHIVED', updated_at: '2026-12-01T10:00:00Z' }] } }
    }
    if (url === '/sentinel/conversations') return { data: { data: sessions } }
    if (url === '/sentinel/conversations/conv-2') {
      return {
        data: {
          id: 'conv-2',
          title: 'DNS del sitio',
          messages: [
            { id: 'm1', role: 'user', content: '¿Cómo está el DNS?', created_at: '2026-12-10T22:00:00Z' },
            { id: 'm2', role: 'assistant', content: 'El DNS responde en 12 ms.', metadata: { case_id: 'case-1' }, created_at: '2026-12-10T22:01:00Z' },
          ],
        },
      }
    }
    if (url.startsWith('/sentinel/cases')) return { data: { data: CASES } }
    if (url.startsWith('/sentinel/proposals')) return { data: { data: PROPOSALS } }
    if (url.startsWith('/sentinel/notes')) return { data: { data: [] } }
    if (url.startsWith('/sentinel/notifications')) return { data: { data: NOTIFICATIONS } }
    if (url === '/sentinel/health-report') {
      return { data: { observed_at: '2026-12-11T02:40:00Z', devices: 3, fresh: 3, never_reported: 0, open_incidents: 2, opened_last_24_hours: 5, resolved_last_24_hours: 4 } }
    }
    if (url === '/sentinel/daily-report') {
      return { data: { day_utc: '2026-12-11', opened: 5, resolved: 4, devices: 3, fresh_devices: 3 } }
    }
    if (url === '/sites') return { data: { data: [{ id: 'site-1', name: 'Pallatanga HQ' }] } }
    return { data: { data: [] } }
  })
  vi.spyOn(api.client, 'delete').mockResolvedValue({ data: { status: 'deleted' } })
  vi.spyOn(api.client, 'post').mockImplementation(async (url) => {
    if (url === '/sentinel/conversations') return { data: { id: 'conv-new', title: 'Nueva consulta' } }
    if (url.startsWith('/sentinel/conversations/') && url.includes('/messages')) return { data: { id: 'run-1' } }
    return { data: {} }
  })
}

function mountConsole() {
  return mount(SentinelConsole)
}

describe('SentinelConsole', () => {
  beforeEach(() => {
    localStorage.clear()
    Object.defineProperty(window, 'innerWidth', { value: 1400, configurable: true })
    window.confirm = vi.fn(() => true)
    globalThis.fetch = vi.fn(async () => ({
      ok: true,
      json: async () => ({
        status: 'success',
        insights: [{
          id: 'ins-1',
          correlation_id: 'corr-1',
          severity: 'HIGH',
          diagnosis: 'Carga sostenida en mr8300.',
          involved_devices: ['mr8300'],
          llm_model: 'Qwen4-35B-A3B',
          tokens_used: 12345,
          created_at: '2026-12-11T02:30:00Z',
        }],
      }),
    }))
    streamMocks.streamSentinelRun.mockResolvedValue({
      id: 'run-1',
      status: 'COMPLETED',
      answer: 'La flota está sana: 3 de 3 nodos frescos.',
      evidence: { tokens_used: 999 },
      proposal: null,
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
    streamMocks.streamSentinelRun.mockReset()
  })

  it('renders sessions, stats and widgets on load', async () => {
    mockApi()
    const wrapper = mountConsole()
    await flushPromises()

    expect(wrapper.get('[data-testid="sentinel-console"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="session-list"]').text()).toContain('Salud de mr8300')
    expect(wrapper.get('[data-testid="stat-strip"]').text()).toContain('3/3')
    expect(wrapper.get('[data-testid="health-widget"]').text()).toContain('incidentes abiertos')
    expect(wrapper.get('[data-testid="proposals-widget"]').text()).toContain('Quitar ack-filter de CAKE')
    expect(wrapper.get('[data-testid="alerts-widget"]').text()).toContain('Sentinel creó una propuesta')

    wrapper.unmount()
  })

  it('opens a past conversation from the session list', async () => {
    mockApi()
    const wrapper = mountConsole()
    await flushPromises()

    await wrapper.get('[data-testid="open-session-conv-2"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-testid="chat-scroll"]').text()).toContain('¿Cómo está el DNS?')
    expect(wrapper.get('[data-testid="chat-scroll"]').text()).toContain('El DNS responde en 12 ms.')
    expect(localStorage.getItem('sentinel_conversation_id')).toBe('conv-2')

    wrapper.unmount()
  })

  it('shows the selected case in the inspector widget', async () => {
    mockApi()
    const wrapper = mountConsole()
    await flushPromises()

    const caseButton = wrapper.findAll('.mini-item').find((b) => b.text().includes('CPU_OVERLOAD recurrente'))
    expect(caseButton).toBeTruthy()
    await caseButton.trigger('click')
    await flushPromises()

    const widget = wrapper.get('[data-testid="case-widget"]')
    expect(widget.text()).toContain('CPU_OVERLOAD recurrente en mr8300')
    expect(widget.text()).toContain('La carga supera 4.0')

    wrapper.unmount()
  })

  it('sends a message and renders the streamed answer', async () => {
    mockApi()
    const wrapper = mountConsole()
    await flushPromises()

    await wrapper.get('[data-testid="composer-input"]').setValue('¿Cómo está la flota?')
    await wrapper.get('form.composer').trigger('submit')
    await flushPromises()

    expect(api.client.post).toHaveBeenCalledWith(
      '/sentinel/conversations/conv-new/messages?async=true',
      expect.objectContaining({ query: '¿Cómo está la flota?' }),
      expect.objectContaining({ signal: expect.anything() }),
    )
    expect(wrapper.get('[data-testid="chat-scroll"]').text()).toContain('La flota está sana: 3 de 3 nodos frescos.')

    wrapper.unmount()
  })

  it('archives a session from the list', async () => {
    mockApi()
    const wrapper = mountConsole()
    await flushPromises()

    await wrapper.get('[data-testid="archive-session-conv-1"]').trigger('click')
    await flushPromises()

    expect(api.client.post).toHaveBeenCalledWith(
      '/sentinel/conversations/conv-1/archive',
      {},
      expect.objectContaining({ signal: expect.anything() }),
    )

    wrapper.unmount()
  })

  it('shows archived sessions with restore and delete actions', async () => {
    mockApi()
    const wrapper = mountConsole()
    await flushPromises()

    await wrapper.get('[data-testid="toggle-archived-sessions"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-testid="session-list"]').text()).toContain('Sesión vieja')
    expect(wrapper.get('[data-testid="restore-session-conv-old"]').exists()).toBe(true)

    await wrapper.get('[data-testid="delete-session-conv-old"]').trigger('click')
    await flushPromises()

    expect(api.client.delete).toHaveBeenCalledWith(
      '/sentinel/conversations/conv-old',
      expect.objectContaining({ signal: expect.anything() }),
    )

    wrapper.unmount()
  })

  it('shows the empty state with quick prompts when there are no sessions', async () => {
    mockApi({ sessions: [] })
    const wrapper = mountConsole()
    await flushPromises()

    expect(wrapper.text()).toContain('Aún no hay conversaciones')
    expect(wrapper.get('[data-testid="chat-scroll"]').text()).toContain('Sentinel Operator Console')
    expect(wrapper.findAll('.quick-prompt').length).toBeGreaterThan(0)

    wrapper.unmount()
  })
})
