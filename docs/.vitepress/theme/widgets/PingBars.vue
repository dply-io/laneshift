<script setup lang="ts">
// Renders docs/bench/ping.json (the median of 3 laneshift-bench runs on the ping route, never hand-edited): requests per second per lane, plus p50 and p99.
import { computed, ref } from 'vue'
import ping from '../../../bench/ping.json'

type Row = { lane: string; via: 'proxy' | 'direct'; concurrency: number; rps: number; latency_ms: { p50: number; p99: number } }
const rows = ping.results as Row[]
const lanes = ['php', 'rust', 'go']
const concs = ping.methodology.concurrency as number[]
const items = concs.map((c) => ({ id: c, label: String(c) }))
const conc = ref(concs[1] ?? concs[0])
const get = (lane: string, via: string) => rows.find((r) => r.lane === lane && r.via === via && r.concurrency === conc.value)
const max = computed(() => Math.max(...rows.filter((r) => r.concurrency === conc.value).map((r) => r.rps)))
const n = (v: number) => Math.round(v).toLocaleString('en')
const ms = (v: number) => (v >= 10 ? v.toFixed(1) : v.toFixed(2))
</script>

<template>
  <WidgetFrame title="Requests per second on the ping route" goal="Pick how many requests run at once. Longer bar is more requests per second." measured note="median of 3 runs on a busy machine, never hand-edited">
    <div class="wg-row"><Presets v-model="conc" :items="items" label="at once" /></div>
    <div class="pb" role="img" :aria-label="`requests per second at ${conc} at once: ` + lanes.map((l) => `${l} ${n(get(l, 'proxy')!.rps)}`).join(', ')">
      <div v-for="l in lanes" :key="l" class="pb-lane" :data-lane="l">
        <LanePill :lane="l" />
        <div v-for="v in ['proxy', 'direct']" :key="v" class="pb-bar" :class="v">
          <span class="pb-tag">{{ v === 'proxy' ? 'via proxy' : 'direct' }}</span>
          <span class="pb-track"><i :style="{ width: Math.max(0.5, (get(l, v)!.rps / max) * 100) + '%' }" /></span>
          <span class="pb-val">{{ n(get(l, v)!.rps) }}<small> req/s</small></span>
          <span class="pb-lat wg-hint">p50 {{ ms(get(l, v)!.latency_ms.p50) }} ms · p99 {{ ms(get(l, v)!.latency_ms.p99) }} ms</span>
        </div>
      </div>
      <div class="wg-hint pb-axis">linear scale · {{ ping.methodology.endpoint }} · {{ conc }} at once</div>
    </div>
  </WidgetFrame>
</template>

<style scoped>
.pb { display: grid; gap: 10px; }
.pb-lane { display: grid; gap: 4px; padding: 8px 10px; border: 1px solid var(--border); background: var(--background); }
.pb-bar { display: grid; grid-template-columns: 62px 1fr 104px; gap: 2px 8px; align-items: center; }
.pb-tag { font-size: 10.5px; color: var(--muted-foreground); }
.pb-track { height: 14px; background: var(--secondary); position: relative; overflow: hidden; }
.pb-track i { position: absolute; inset: 0 auto 0 0; background: var(--c); }
.pb-bar.direct .pb-track i { background: repeating-linear-gradient(135deg, var(--c) 0 3px, color-mix(in srgb, var(--c) 40%, transparent) 3px 6px); }
.pb-val { text-align: right; font-variant-numeric: tabular-nums; color: var(--foreground); } .pb-val small { color: var(--muted-foreground); font-size: 10.5px; }
.pb-lat { grid-column: 2 / -1; }
.pb-axis { text-align: right; }
@media (max-width: 560px) { .pb-bar { grid-template-columns: 1fr 96px; } .pb-tag, .pb-lat { grid-column: 1 / -1; } }
</style>
