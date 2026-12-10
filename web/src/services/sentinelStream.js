import api from './api.js'

export async function pollSentinelRun(runId, { onProgress, signal, intervalMs = 2000, maxAttempts = 180 } = {}) {
  for (let attempt = 0; attempt < maxAttempts; attempt += 1) {
    const { data: run } = await api.client.get(`/sentinel/runs/${runId}`, signal ? { signal } : undefined)
    if (run.progress) onProgress?.(run.progress)
    if (run.status === 'COMPLETED') return run
    if (run.status === 'FAILED') {
      throw new Error(run.error || 'Sentinel investigation failed')
    }
    await new Promise((resolve) => setTimeout(resolve, intervalMs))
    if (signal?.aborted) throw new Error('Sentinel stream aborted')
  }
  throw new Error('Sentinel investigation timed out')
}

export async function streamSentinelRun(runId, { onDelta, onProgress, signal } = {}) {
  try {
    const token = localStorage.getItem('jwt_token')
    const headers = { Accept: 'text/event-stream' }
    if (token) headers.Authorization = `Bearer ${token}`
    const response = await fetch(`/api/sentinel/runs/${runId}/stream`, { headers, signal })
    if (!response.ok || !response.body) {
      throw new Error(`Sentinel stream unavailable (${response.status})`)
    }
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n')
      let separatorIndex
      while ((separatorIndex = buffer.indexOf('\n\n')) >= 0) {
        const rawEvent = buffer.slice(0, separatorIndex)
        buffer = buffer.slice(separatorIndex + 2)
        for (const line of rawEvent.split('\n')) {
          if (!line.startsWith('data:')) continue
          const payload = line.slice(5).trim()
          if (!payload) continue
          let event
          try {
            event = JSON.parse(payload)
          } catch {
            continue
          }
          if (event.type === 'delta' && event.text) onDelta?.(event.text)
          if (event.type === 'progress' && event.progress) onProgress?.(event.progress)
          if (event.type === 'completed' && event.run) return event.run
          if (event.type === 'failed') {
            throw new Error(event.run?.error || 'Sentinel investigation failed')
          }
        }
      }
    }
    throw new Error('Sentinel stream ended without completion')
  } catch (err) {
    if (signal?.aborted) throw err
    return pollSentinelRun(runId, { onProgress, signal })
  }
}
