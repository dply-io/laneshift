<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { withBase } from 'vitepress'
import { pick, savePick } from './pick'

const emit = defineEmits<{ lane: [] }>()
const ready = ref(false) // the server does not know the reader's choice
onMounted(() => (ready.value = true))
function setLane(v: string) { savePick('lane', v); emit('lane') }
</script>

<template>
  <div v-if="ready" class="ls-pick">
    <label>Lane language
      <select :value="pick.lane" @change="setLane(($event.target as HTMLSelectElement).value)">
        <option value="" disabled>Choose…</option>
        <option value="rust">Rust</option>
        <option value="go">Go</option>
        <option value="php" disabled>PHP</option>
      </select>
    </label>
    <p>
      <a :href="withBase('/frameworks/laravel')">Get started with Laravel →</a>
    </p>
  </div>
</template>

<style>
.ls-pick { display: grid; gap: 8px; margin: 16px 0 4px; font-size: 12px; color: var(--vp-c-text-2); }
.ls-pick label { display: grid; gap: 4px; }
.ls-pick select { appearance: auto; width: 100%; padding: 4px 6px; border: 1px solid var(--vp-c-divider); border-radius: 6px; background: var(--vp-c-bg); color: var(--vp-c-text-1); font-size: 13px; }
.ls-pick p { line-height: 1.5; }
.ls-pick a { display: block; color: var(--vp-c-brand-1); font-weight: 500; }
</style>
