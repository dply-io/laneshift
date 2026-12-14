<script setup lang="ts">
// Under a page's "## Try it": the widgets in the slot are created only when the reader asks, or a link points at that heading.
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
const root = ref<HTMLElement>(), body = ref<HTMLElement>(), open = ref(false)

async function show() {
  open.value = true
  await nextTick()
  body.value?.focus({ preventScroll: true }) // the pressed button is gone: keep the keyboard here
}
function onHash() {
  let h = root.value?.previousElementSibling
  while (h && h.tagName !== 'H2') h = h.previousElementSibling
  if (h && location.hash === '#' + h.id) open.value = true
}
onMounted(() => { onHash(); addEventListener('hashchange', onHash) })
onBeforeUnmount(() => removeEventListener('hashchange', onHash))
</script>

<template>
  <div ref="root" class="ls-try">
    <button v-if="!open" type="button" class="wg-btn primary" @click="show"><span aria-hidden="true">▸</span> Try it</button>
    <div v-else ref="body" tabindex="-1"><slot /></div>
  </div>
</template>

<style>
.vp-doc p:has(+ .ls-try) { color: var(--muted-foreground); font-size: 14px; margin-bottom: 10px; }
.ls-try { margin: 0 0 28px; }
.ls-try > [tabindex] { outline: none; }
/* until the page is interactive the button cannot work (no JavaScript: never) */
html:not(.ls-ready) .ls-try > button { visibility: hidden; }
</style>
