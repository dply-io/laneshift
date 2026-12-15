<script setup lang="ts">
import DefaultTheme from 'vitepress/theme'
import { useData, useRoute } from 'vitepress'
import { nextTick, onMounted, watch } from 'vue'
import ArtHero from './ArtHero.vue'
import SharedHeader from './SharedHeader.vue'
import OutlineBar from './OutlineBar.vue'
import Picker from './Picker.vue'
import SearchBox from './SearchBox.vue'
import { laneOf, loadPick, pick, savePick, syncGroups } from './pick'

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
    // one language at a time: with a lane chosen, hide the other lane's tab (PHP and "Go raw"-style variants stay)
    const labels = [...g.querySelectorAll<HTMLElement>('.tabs label')]
    const has = !!pick.lane && labels.some((l) => l.dataset.lane === pick.lane)
    labels.forEach((l) => {
      const other = has && l.dataset.lane && l.dataset.lane !== 'php' && l.dataset.lane !== pick.lane
      l.classList.toggle('ls-off', !!other)
      ;(l.previousElementSibling as HTMLElement | null)?.classList.toggle('ls-off', !!other)
    })
    g.querySelectorAll('.tabs input').forEach((i) => {
      if ((i as HTMLElement).dataset.bound) return
      ;(i as HTMLElement).dataset.bound = '1'
      i.addEventListener('change', tagTabs)
    })
  })
}
// syncing changes block heights: keep `el` (the clicked tab, the linked heading) where it was on screen
function syncHolding(el: Element | null) {
  const top = el?.getBoundingClientRect().top ?? 0
  if (syncGroups() && el) window.scrollBy({ top: el.getBoundingClientRect().top - top, behavior: 'instant' })
}
function applyPick() {
  syncHolding(location.hash ? document.getElementById(decodeURIComponent(location.hash.slice(1))) : null)
  tagTabs()
}
// a tab the reader clicks is their language from now on, in every group
function onTabClick(e: MouseEvent) {
  const input = e.target as HTMLElement
  if (!e.isTrusted || !input.matches('.vp-code-group .tabs input')) return
  const label = input.nextElementSibling as HTMLElement
  const lane = laneOf(label.textContent)
  if (!lane || /\b(side|model)$/.test(label.textContent!)) return // "PHP side", "PHP model": the Laravel half, not a lane
  savePick('lane', lane)
  syncHolding(label)
}
onMounted(() => {
  loadPick()
  addEventListener('click', onTabClick)
  // after VitePress's own jump to a #heading (it measures first, scrolls a frame later)
  nextTick(() => setTimeout(() => { applyPick(); document.documentElement.classList.add('ls-ready') }, 50))
})
watch(() => route.path, () => nextTick(() => setTimeout(applyPick, 50)))
</script>

<template>
  <DefaultTheme.Layout>
    <template #doc-top><OutlineBar /></template>
    <template #doc-before>
      <SearchBox />
      <ArtHero />
    </template>
    <template #layout-top><SharedHeader /><div class="ls-scroll-offset" aria-hidden="true" /></template>
    <template #sidebar-nav-before><Picker @lane="applyPick" /></template>
  </DefaultTheme.Layout>
</template>

<style>
/* Where a #section jump lands: VitePress scrolls the heading to this ruler's bottom (config scrollOffset).
   Below 960px the "On this page" bar sticks lower, under the header and the local nav, so the ruler is taller. */
.ls-scroll-offset { position: fixed; top: 0; width: 0; height: 134px; visibility: hidden; }
@media (max-width: 959px) { .ls-scroll-offset { height: 172px; } }
</style>
