<script setup lang="ts">
// The shared laneshift header (site/public/shared/header.html|css|js). Theme drives VitePress's own.
import { onMounted } from 'vue'
import { useData } from 'vitepress'
import header from '../../../site/public/shared/header.html?raw'
const { isDark } = useData()
const click = (e: Event) => {
  const t = e.target as HTMLElement
  if (t.closest('#theme')) isDark.value = !isDark.value
}
onMounted(() => {
  // header.js edits this header's DOM, so it loads after hydration (which re-applies v-html)
  if (!document.querySelector('script[data-lsh]')) { const s = document.createElement('script'); s.src = '/shared/header.js'; s.dataset.lsh = ''; document.head.append(s) }
})
</script>

<template>
  <div class="vp-raw" @click="click" v-html="header" />
</template>
