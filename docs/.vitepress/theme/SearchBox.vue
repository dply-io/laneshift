<script setup lang="ts">
// A search field at the top of every page. It only opens VitePress's own local search (its navbar button, hidden with the navbar).
const open = () => document.querySelector<HTMLElement>('.VPNavBarSearch button')?.click()
</script>

<template>
  <button type="button" class="ls-search" aria-keyshortcuts="Meta+K Control+K /" @click="open">
    <svg width="18" height="18" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="9" cy="9" r="6" /><path d="M14 14l4 4" /></svg>
    <span>Search the docs</span>
    <kbd aria-hidden="true">⌘K</kbd>
  </button>
</template>

<style>
.ls-search { display: flex; align-items: center; gap: 12px; width: 100%; min-height: 48px; margin: 0 0 24px; padding: 0 14px; border: 1px solid var(--edge); border-radius: 4px; background: var(--card); color: var(--muted-foreground); font: 500 14px var(--font-mono); text-align: left; cursor: text; transition: border-color .15s, box-shadow .15s; }
.ls-search:hover, .ls-search:focus-visible { border-color: var(--signal-ink); box-shadow: var(--glow); color: var(--foreground); }
.ls-search svg { flex: none; color: var(--signal-ink); }
.ls-search span { flex: 1; }
.ls-search kbd { font: 500 11px var(--font-mono); padding: 3px 7px; border: 1px solid var(--edge); border-radius: 3px; }
@media (max-width: 699px) { .ls-search kbd { display: none; } }
</style>
