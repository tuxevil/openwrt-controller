<template>
  <div class="sentinel-markdown" v-html="renderedHtml"></div>
</template>

<script setup>
import { computed } from 'vue'
import { renderSentinelMarkdown } from '../utils/sentinelMarkdown.js'

const props = defineProps({
  text: {
    type: String,
    default: ''
  }
})

const renderedHtml = computed(() => renderSentinelMarkdown(props.text))
</script>

<style scoped>
.sentinel-markdown {
  min-width: 0;
  overflow-x: auto;
  overflow-wrap: anywhere;
  line-height: 1.55;
}

.sentinel-markdown :deep(h1),
.sentinel-markdown :deep(h2),
.sentinel-markdown :deep(h3),
.sentinel-markdown :deep(h4),
.sentinel-markdown :deep(h5),
.sentinel-markdown :deep(h6) {
  color: inherit;
  font-weight: 700;
  line-height: 1.25;
  margin: 1em 0 0.5em;
}

.sentinel-markdown :deep(h1) {
  font-size: 1.35em;
}

.sentinel-markdown :deep(h2) {
  font-size: 1.2em;
}

.sentinel-markdown :deep(h3),
.sentinel-markdown :deep(h4),
.sentinel-markdown :deep(h5),
.sentinel-markdown :deep(h6) {
  font-size: 1.05em;
}

.sentinel-markdown :deep(h1:first-child),
.sentinel-markdown :deep(h2:first-child),
.sentinel-markdown :deep(h3:first-child),
.sentinel-markdown :deep(p:first-child) {
  margin-top: 0;
}

.sentinel-markdown :deep(p) {
  margin: 0.55em 0;
}

.sentinel-markdown :deep(ul),
.sentinel-markdown :deep(ol) {
  /* Outside markers are painted beyond the list border box in Chrome; shifting
     the whole list with margin-left keeps markers inside the overflow container. */
  margin: 0.55em 0 0.55em 1.5em;
  padding-left: 0.25em;
}

.sentinel-markdown :deep(ul) {
  list-style: disc;
}

.sentinel-markdown :deep(ol) {
  list-style: decimal;
}

.sentinel-markdown :deep(li) {
  margin: 0.22em 0;
}

.sentinel-markdown :deep(li > input[type='checkbox']) {
  margin-right: 0.45em;
  accent-color: currentColor;
}

.sentinel-markdown :deep(strong) {
  color: inherit;
  font-weight: 700;
}

.sentinel-markdown :deep(a) {
  color: #22d3ee;
  text-decoration: underline;
  text-underline-offset: 0.18em;
}

.sentinel-markdown :deep(code) {
  padding: 0.1em 0.35em;
  border: 1px solid rgba(34, 211, 238, 0.25);
  background: rgba(34, 211, 238, 0.1);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.9em;
  white-space: nowrap;
}

.sentinel-markdown :deep(pre) {
  max-width: 100%;
  overflow-x: auto;
  margin: 0.75em 0;
  padding: 0.75em;
  border: 1px solid rgba(34, 211, 238, 0.25);
  background: rgba(0, 0, 0, 0.45);
}

.sentinel-markdown :deep(pre code) {
  padding: 0;
  border: 0;
  background: transparent;
  white-space: pre;
}

.sentinel-markdown :deep(blockquote) {
  margin: 0.75em 0;
  padding-left: 0.9em;
  border-left: 3px solid currentColor;
  opacity: 0.85;
}

.sentinel-markdown :deep(hr) {
  margin: 1em 0;
  border: 0;
  border-top: 1px solid currentColor;
  opacity: 0.35;
}

.sentinel-markdown :deep(table) {
  display: block;
  width: max-content;
  max-width: 100%;
  margin: 0.75em 0;
  overflow-x: auto;
  border-collapse: collapse;
}

.sentinel-markdown :deep(th),
.sentinel-markdown :deep(td) {
  padding: 0.45em 0.7em;
  border: 1px solid currentColor;
  text-align: left;
  vertical-align: top;
  white-space: normal;
}

.sentinel-markdown :deep(th) {
  font-weight: 700;
  background: rgba(34, 211, 238, 0.12);
}
</style>
