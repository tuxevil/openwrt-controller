// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from 'vitest'
import { streamSentinelRun } from '../../src/services/sentinelStream.js'

function sseResponse(events) {
  const stream = new ReadableStream({
    start(controller) {
      const encoder = new TextEncoder()
      for (const event of events) {
        controller.enqueue(encoder.encode(`data: ${JSON.stringify(event)}\n\n`))
      }
      controller.close()
    }
  })
  return { ok: true, status: 200, body: stream }
}

describe('streamSentinelRun', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
  })

  it('delivers deltas incrementally and returns the completed run', async () => {
    localStorage.setItem('jwt_token', 'test-token')
    const finalRun = { id: 'run-1', status: 'COMPLETED', answer: 'Hola mundo' }
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(sseResponse([
      { type: 'progress', progress: 'Generando respuesta...' },
      { type: 'delta', text: 'Hola ' },
      { type: 'delta', text: 'mundo' },
      { type: 'completed', status: 'COMPLETED', run: finalRun }
    ])))

    const deltas = []
    const progresses = []
    const run = await streamSentinelRun('run-1', {
      onDelta: (d) => deltas.push(d),
      onProgress: (p) => progresses.push(p)
    })

    expect(deltas).toEqual(['Hola ', 'mundo'])
    expect(progresses).toContain('Generando respuesta...')
    expect(run).toEqual(finalRun)
    expect(fetch).toHaveBeenCalledWith(
      '/api/sentinel/runs/run-1/stream',
      expect.objectContaining({ headers: expect.objectContaining({ Authorization: 'Bearer test-token' }) })
    )
  })
})
