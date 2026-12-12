<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter, withBase } from 'vitepress'
import { pick, savePick } from './pick'

const emit = defineEmits<{ lane: [] }>()
const ready = ref(false) // the server does not know the reader's choice
onMounted(() => (ready.value = true))
const router = useRouter()
const FRAMEWORK_PAGES: Record<string, [string, string]> = {
  laravel: ['/frameworks/laravel', 'Get started with Laravel'],
  rails: ['/frameworks/rails', 'Get started with Rails'],
  adonis: ['/frameworks/adonis', 'Get started with AdonisJS'],
}
function setLane(v: string) { savePick('lane', v); emit('lane') }
// picking a framework opens its pages
function setFramework(v: string) {
  savePick('framework', v)
  router.go(withBase(FRAMEWORK_PAGES[v][0]))
}
</script>

<template>
  <div v-if="ready" class="ls-pick">
    <label>Framework
      <select :value="pick.framework" @change="setFramework(($event.target as HTMLSelectElement).value)">
        <option value="laravel">Laravel</option>
        <option value="rails">Rails</option>
        <option value="adonis">AdonisJS</option>
      </select>
    </label>
    <label>Lane language
      <select :value="pick.lane" @change="setLane(($event.target as HTMLSelectElement).value)">
        <option value="" disabled>Choose…</option>
        <option value="rust">Rust</option>
        <option value="go">Go</option>
        <option value="php" :disabled="pick.framework === 'laravel'">PHP</option>
      </select>
    </label>
    <p>
      <a :href="withBase(FRAMEWORK_PAGES[pick.framework][0])">{{ FRAMEWORK_PAGES[pick.framework][1] }} →</a>
    </p>
  </div>
</template>

<style>
.ls-pick { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin: 16px 0 4px; font-size: 12px; color: var(--vp-c-text-2); }
.ls-pick label { display: grid; gap: 4px; }
.ls-pick select { appearance: auto; width: 100%; padding: 4px 6px; border: 1px solid var(--vp-c-divider); border-radius: 6px; background: var(--vp-c-bg); color: var(--vp-c-text-1); font-size: 13px; }
.ls-pick p { grid-column: 1 / -1; line-height: 1.5; }
.ls-pick a { display: block; color: var(--vp-c-brand-1); font-weight: 500; }
/* each framework's page shows only to its readers (and while you are on it) */
html:is([data-framework='rails'], [data-framework='adonis']) .VPSidebarItem:not(.is-active):has(> .item > a[href='/docs/frameworks/laravel']),
html:is([data-framework='rails'], [data-framework='adonis']) .VPDocFooter a[href='/docs/frameworks/laravel'],
html:not([data-framework='rails']) .VPSidebarItem:not(.is-active):has(> .item > a[href='/docs/frameworks/rails']),
html:not([data-framework='adonis']) .VPSidebarItem:not(.is-active):has(> .item > a[href='/docs/frameworks/adonis']),
html:not([data-framework='rails']) .VPDocFooter a[href='/docs/frameworks/rails'],
html:not([data-framework='adonis']) .VPDocFooter a[href='/docs/frameworks/adonis'] { display: none; }
/* every other page is written for Laravel: say so to Rails and AdonisJS readers */
html:is([data-framework='rails'], [data-framework='adonis']) .VPSidebar a:not([href*='/frameworks/']):not([href$='/send-work']) .text::after {
  content: 'Laravel'; margin-left: 6px; padding: 0 4px; font-size: 9px; font-weight: 600; letter-spacing: .06em; text-transform: uppercase;
  color: var(--vp-c-text-2); border: 1px solid var(--vp-c-divider); border-radius: 3px; vertical-align: 1px; white-space: nowrap;
}
</style>
