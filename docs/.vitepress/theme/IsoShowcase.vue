<script setup lang="ts">
// the four tile materials, drawn by the same tile() generator that builds every hero and the home platform
import { computed } from 'vue'
import { tile, platform } from './art/iso.js'
const items = [['none', '/login', 'neutral slab: unrouted, default'], ['php', '/checkout', 'violet slab: PHP lane'], ['rust', '/search', 'copper block, bevelled lid: Rust lane'], ['go', '/export', 'cyan glass: Go lane']] as const
const svg = (lane: string, label: string) => `<svg class="iso" viewBox="0 0 200 130" role="img" aria-label="${lane} tile">${platform({ cols: 3.2, rows: 2.6, s: 34, ox: 100, oy: 4, thick: 8 })}${tile({ gx: .3, gy: .8, w: 2.6, d: 1, s: 34, ox: 100, oy: 4, lane: lane as any, label })}</svg>`
const cells = computed(() => items.map(([l, t, d]) => ({ l, d, svg: svg(l, t) })))
</script>
<template>
  <div class="ig-iso">
    <figure v-for="c in cells" :key="c.l"><div v-html="c.svg" /><figcaption><code>{{ c.l }}</code> {{ c.d }}</figcaption></figure>
  </div>
</template>
