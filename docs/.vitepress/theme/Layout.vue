<script setup lang="ts">
import DefaultTheme from 'vitepress/theme'
import { useData, useRoute } from 'vitepress'
import { onMounted, ref, watch } from 'vue'
import SharedHeader from './SharedHeader.vue'
import Picker from './Picker.vue'
import { loadPick, reveal, setPick } from './pick'

const { isDark, frontmatter } = useData()
const route = useRoute()
const ready = ref(false) // the server does not know the reader's choice

// shared tokens key off html[data-theme]; VitePress keys off html.dark. Keep them in step.
watch(isDark, (d) => { if (typeof document === 'undefined') return; document.documentElement.dataset.theme = d ? 'dark' : 'light' }, { immediate: true })

// a page about one app or lane (frontmatter `app:` / `lane:`) switches the reader to it
// (only an app page is remembered; a visit to a Laravel reference page is not a choice)
const follow = () => setPick(frontmatter.value.app, frontmatter.value.lane, route.path.includes('/frameworks/'))
onMounted(() => {
  loadPick()
  follow()
  ready.value = true
  document.documentElement.classList.add('ls-ready')
  reveal()
})
watch(() => route.path, follow, { flush: 'post' })
</script>

<template>
  <DefaultTheme.Layout>
    <template #layout-top><SharedHeader /></template>
    <template #doc-before><Picker v-if="ready" /></template>
  </DefaultTheme.Layout>
</template>
