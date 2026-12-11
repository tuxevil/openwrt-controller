// @vitest-environment happy-dom

import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import SentinelNotificationWatcher from '../../src/components/SentinelNotificationWatcher.vue'
import api from '../../src/services/api.js'

vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal()
  return {
    ...actual,
    useRouter: () => ({ push: vi.fn() }),
  }
})

const ITEM = {
  id: 'notif-1',
  title: 'CPU_OVERLOAD en mr8300',
  body: 'Carga sostenida por encima del umbral.',
  severity: 'HIGH',
  event: 'incident_created',
  case_id: 'case-1',
  acknowledged_at: null,
}

describe('SentinelNotificationWatcher', () => {
  beforeEach(() => {
    vi.spyOn(api.client, 'get').mockResolvedValue({ data: { data: [ITEM] } })
    vi.spyOn(api.client, 'post').mockResolvedValue({ data: { status: 'acknowledged' } })
  })

  afterEach(() => {
    delete globalThis.Notification
    vi.restoreAllMocks()
  })

  it('keeps the in-app inbox item after showing a browser notification', async () => {
    const ctor = vi.fn()
    ctor.permission = 'granted'
    globalThis.Notification = ctor

    const wrapper = mount(SentinelNotificationWatcher)
    await flushPromises()

    expect(ctor).toHaveBeenCalledOnce()
    expect(api.client.post).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('CPU_OVERLOAD en mr8300')
    expect(wrapper.text()).toContain('ENTENDIDO')

    wrapper.unmount()
  })

  it('acknowledges only when the operator clicks entendido', async () => {
    const ctor = vi.fn()
    ctor.permission = 'granted'
    globalThis.Notification = ctor

    const wrapper = mount(SentinelNotificationWatcher)
    await flushPromises()

    const button = wrapper.findAll('button').find((current) => current.text() === 'ENTENDIDO')
    expect(button).toBeTruthy()
    await button.trigger('click')
    await flushPromises()

    expect(api.client.post).toHaveBeenCalledWith('/sentinel/notifications/notif-1/ack', {})

    wrapper.unmount()
  })
})
