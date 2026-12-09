export function browserNotificationSupport() {
  if (typeof globalThis.Notification === 'undefined') return 'unsupported'
  return globalThis.Notification.permission || 'default'
}

export async function requestBrowserNotificationPermission() {
  const support = browserNotificationSupport()
  if (support === 'unsupported' || support === 'granted' || support === 'denied') {
    return support
  }
  try {
    return await globalThis.Notification.requestPermission()
  } catch {
    return browserNotificationSupport()
  }
}

export function showBrowserNotification(notification) {
  if (!notification || browserNotificationSupport() !== 'granted') return false
  try {
    new globalThis.Notification(notification.title || 'Sentinel', {
      body: notification.body || '',
      tag: `sentinel-${notification.id}`,
      data: {
        notificationId: notification.id,
        caseId: notification.case_id || '',
        proposalId: notification.proposal_id || ''
      }
    })
    return true
  } catch {
    return false
  }
}
