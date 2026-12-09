// @vitest-environment jsdom

import { describe, expect, it } from 'vitest'
import { renderSentinelMarkdown } from '../../src/utils/sentinelMarkdown.js'

describe('renderSentinelMarkdown', () => {
  it('renders headings, emphasis, lists, tables, and code', () => {
    const html = renderSentinelMarkdown(`
# Reporte de red

## Resumen

- **Nodos:** 3
- Estado \`OPTIMAL\`

| Nodo | Estado |
| --- | --- |
| mr8300 | **Online** |
`)

    expect(html).toContain('<h1')
    expect(html).toContain('<h2')
    expect(html).toContain('<strong>Nodos:</strong>')
    expect(html).toContain('<code>OPTIMAL</code>')
    expect(html).toContain('<table>')
    expect(html).toContain('<td>mr8300</td>')
    expect(html).toContain('<strong>Online</strong>')
  })

  it('strips scripts, handlers, and javascript links from model output', () => {
    const html = renderSentinelMarkdown(`
# Seguro

<script>alert('xss')</script>
<img src=x onerror="alert(1)">
[click](javascript:alert(1))
`)

    expect(html).toContain('<h1')
    expect(html).not.toContain('<script>')
    expect(html).not.toContain('onerror=')
    expect(html).not.toContain('href="javascript:')
  })

  it('returns an empty string for empty answers', () => {
    expect(renderSentinelMarkdown('')).toBe('')
    expect(renderSentinelMarkdown(null)).toBe('')
    expect(renderSentinelMarkdown(undefined)).toBe('')
  })
})
