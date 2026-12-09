// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  browserNotificationSupport,
  requestBrowserNotificationPermission,
  showBrowserNotification
} from '../../src/services/sentinelNotifications.js'

describe('sentinelNotifications browser helpers', () => {
  afterEach(() => {
    delete globalThis.Notification
    vi.restoreAllMocks()
  })

  it('reports unsupported when Notification API is unavailable', () => {
    delete globalThis.Notification
    expect(browserNotificationSupport()).toBe('unsupported')
    expect(showBrowserNotification({ id: 'n1', title: 'T', body: 'B' })).toBe(false)
  })

  it('shows a browser notification only when permission is granted', () => {
    const ctor = vi.fn(function (title, options) {
      this.title = title
      this.options = options
    })
    ctor.permission = 'granted'
    ctor.requestPermission = vi.fn().mockResolvedValue('granted')
    globalThis.Notification = ctor

    expect(browserNotificationSupport()).toBe('granted')
    expect(showBrowserNotification({ id: 'n1', title: 'NODE_DOWN', body: 'uapmesh', severity: 'CRITICAL' })).toBe(true)
    expect(ctor).toHaveBeenCalledWith('NODE_DOWN', expect.objectContaining({ body: 'uapmesh', tag: 'sentinel-n1' }))
  })

  it('requests permission explicitly', async () => {
    const ctor = vi.fn()
    ctor.permission = 'default'
    ctor.requestPermission = vi.fn().mockResolvedValue('granted')
    globalThis.Notification = ctor

    await expect(requestBrowserNotificationPermission()).resolves.toBe('granted')
    expect(ctor.requestPermission).toHaveBeenCalledOnce()
  })
})
