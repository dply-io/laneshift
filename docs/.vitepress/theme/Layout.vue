<script setup lang="ts">
import DefaultTheme from 'vitepress/theme'
import { useData, useRoute } from 'vitepress'
import { nextTick, onMounted, watch } from 'vue'
import ArtHero from './ArtHero.vue'
import SharedHeader from './SharedHeader.vue'
import OutlineBar from './OutlineBar.vue'
import Picker from './Picker.vue'
import { laneOf, loadPick, savePick, syncGroups } from './pick'

const { isDark } = useData()
const route = useRoute()

// shared tokens key off html[data-theme]; VitePress keys off html.dark. Keep them in step.
watch(isDark, (d) => { if (typeof document === 'undefined') return; document.documentElement.dataset.theme = d ? 'dark' : 'light' }, { immediate: true })

// tag code-group tabs with their lane so Rust / Go / PHP read as lanes, not just languages
function tagTabs() {
  document.querySelectorAll<HTMLElement>('.vp-code-group .tabs label').forEach((l) => {
    const lane = laneOf(l.textContent)
    if (lane) l.dataset.lane = lane
  })
  document.querySelectorAll<HTMLElement>('.vp-code-group').forEach((g) => {
    const active = g.querySelector<HTMLElement>('.tabs input:checked + label')
    g.dataset.lane = active?.dataset.lane || ''
    g.querySelectorAll('.tabs input').forEach((i) => {
      if ((i as HTMLElement).dataset.bound) return
      ;(i as HTMLElement).dataset.bound = '1'
      i.addEventListener('change', tagTabs)
    })
  })
}
function applyPick() {
  // blocks change height: put a linked heading back under the reader
  if (syncGroups() && location.hash) document.getElementById(decodeURIComponent(location.hash.slice(1)))?.scrollIntoView()
  tagTabs()
}
// a tab the reader clicks is their language from now on, in every group
function onTabClick(e: MouseEvent) {
  const input = e.target as HTMLElement
  if (!e.isTrusted || !input.matches('.vp-code-group .tabs input')) return
  const label = input.nextElementSibling as HTMLElement
  const lane = laneOf(label.textContent)
  if (!lane || /\b(side|model)$/.test(label.textContent!)) return // "PHP side", "PHP model": the Laravel half, not a lane
  const top = label.getBoundingClientRect().top
  savePick('lane', lane)
  syncGroups()
  window.scrollBy({ top: label.getBoundingClientRect().top - top, behavior: 'instant' }) // keep the clicked tab still
}
onMounted(() => {
  loadPick()
  addEventListener('click', onTabClick)
  nextTick(() => { applyPick(); document.documentElement.classList.add('ls-ready') })
})
watch(() => route.path, () => nextTick(() => setTimeout(applyPick, 50)))
</script>

<template>
  <DefaultTheme.Layout>
    <template #doc-top><OutlineBar /></template>
    <template #doc-before><ArtHero /></template>
    <template #layout-top><SharedHeader /></template>
    <template #sidebar-nav-before><Picker @lane="applyPick" /></template>
  </DefaultTheme.Layout>
</template>
