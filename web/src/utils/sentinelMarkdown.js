import DOMPurify from 'dompurify'
import { marked } from 'marked'

const SANITIZE_OPTIONS = {
  USE_PROFILES: { html: true },
  FORBID_TAGS: ['form', 'style'],
  FORBID_ATTR: ['style']
}

export function renderSentinelMarkdown(text) {
  if (typeof text !== 'string' || !text.trim()) return ''

  const html = marked.parse(text, {
    async: false,
    breaks: true,
    gfm: true
  })

  return DOMPurify.sanitize(html, SANITIZE_OPTIONS)
}
