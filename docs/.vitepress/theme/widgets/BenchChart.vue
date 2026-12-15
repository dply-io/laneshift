<script setup lang="ts">
// Renders docs/bench/results.json (written by laneshift-bench, never hand-edited): one bar per lane, direct vs via-proxy.
import { computed, onMounted, ref } from 'vue'
import bench from '../../../bench/results.json'
import { useLive } from './kit/live'

type Row = { lane: string; via: 'proxy' | 'direct'; concurrency: number; requests: number; errors: number; rps: number; latency_ms: Record<string, number> }
const rows = bench.results as Row[]
const lanes = ['php', 'rust', 'go'] as const
const concs: number[] = (bench.methodology.concurrency as number[]) ?? [1, 16, 64]
const metrics = [{ id: 'p50', label: 'p50' }, { id: 'p95', label: 'p95' }, { id: 'p99', label: 'p99' }, { id: 'rps', label: 'req/s' }]
const viaOpts = [{ id: 'both', label: 'both' }, { id: 'proxy', label: 'via proxy' }, { id: 'direct', label: 'direct' }]

const metric = ref('p95'), conc = ref(concs[concs.length > 1 ? 1 : 0]), via = ref('both'), log = ref(true)
const hasDirect = rows.some((r) => r.via === 'direct')
const get = (lane: string, v: string) => rows.find((r) => r.lane === lane && r.via === v && r.concurrency === conc.value)
const val = (r?: Row) => (r ? (metric.value === 'rps' ? r.rps : r.latency_ms[metric.value]) : 0)
const unit = computed(() => (metric.value === 'rps' ? 'req/s' : 'ms'))
const fmt = (v: number) => (metric.value === 'rps' ? Math.round(v).toLocaleString('en') : v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v >= 1 ? v.toFixed(2) : v.toFixed(3))

const shown = computed(() => (via.value === 'both' ? (hasDirect ? ['proxy', 'direct'] : ['proxy']) : [via.value]))
const max = computed(() => Math.max(...lanes.flatMap((l) => shown.value.map((v) => val(get(l, v)))), 1e-9))
const min = computed(() => Math.min(...lanes.flatMap((l) => shown.value.map((v) => val(get(l, v)))).filter((x) => x > 0), max.value))
// log scale: bar length ∝ log10(v / (min/2)); linear: v / max
const width = (v: number) => {
  if (v <= 0) return 0
  if (!log.value) return Math.max(0.5, (v / max.value) * 100)
  const lo = Math.log10(min.value / 2), hi = Math.log10(max.value)
  return Math.max(2, ((Math.log10(v) - lo) / (hi - lo)) * 100)
}
const vsPhp = (lane: string) => {
  const a = val(get('php', 'proxy')), b = val(get(lane, 'proxy'))
  if (!a || !b || lane === 'php') return ''
  const x = metric.value === 'rps' ? b / a : a / b
  return `${x >= 10 ? Math.round(x) : x.toFixed(1)}× ${metric.value === 'rps' ? 'more req/s' : 'faster'} than php`
}
const overhead = (lane: string) => {
  const p = get(lane, 'proxy'), d = get(lane, 'direct')
  if (!p || !d) return ''
  const a = val(p), b = val(d)
  if (metric.value === 'rps') return `proxy keeps ${Math.round((a / b) * 100)}% of direct throughput`
  const delta = a - b
  return `proxy adds ${delta >= 0 ? '+' : ''}${Math.abs(delta) >= 10 ? delta.toFixed(1) : delta.toFixed(2)} ms`
}
const hot = ref('')

// A sanity probe of the stack this page is served from: a few sequential requests per lane from your browser. Not the benchmark.
const { call } = useLive()
const now = ref<{ lane: 'php' | 'rust' | 'go'; ms: number; n: number }[]>([]), busy = ref(false)
async function sample() {
  busy.value = true; now.value = []
  for (const lane of lanes) {
    const t: number[] = []
    for (let i = 0; i < 5; i++) { const h = await call(bench.methodology.endpoint.replace('{lane}', lane)); if (h?.ok) t.push(h.ms) }
    if (t.length) now.value = [...now.value, { lane, ms: t.sort((a, b) => a - b)[t.length >> 1], n: t.length }]
  }
  busy.value = false
}

onMounted(sample)

const mem = Math.round((bench.machine.memory_bytes ?? 0) / 2 ** 30)
const when = bench.generated_at?.slice(0, 10)
const cmd = computed(() => `go run ./proxy/cmd/bench --base http://127.0.0.1:8080 --direct \\\n  --concurrency ${concs.join(',')} --duration ${bench.methodology.duration_s}s --warmup ${bench.methodology.warmup_s}s \\\n  --path '${bench.methodology.endpoint}' --out docs/bench/results.json`)
const table = computed(() => {
  const head = `| lane | via | c | req/s | p50 ms | p95 ms | p99 ms |\n|---|---|--:|--:|--:|--:|--:|\n`
  return head + rows.filter((r) => r.concurrency === conc.value).map((r) => `| ${r.lane} | ${r.via} | ${r.concurrency} | ${Math.round(r.rps)} | ${r.latency_ms.p50} | ${r.latency_ms.p95} | ${r.latency_ms.p99} |`).join('\n') + '\n'
})
const tab = ref('table')
const tabs = computed(() => [{ id: 'table', label: 'markdown table', code: table.value }, { id: 'cmd', label: 'reproduce', code: cmd.value }])
const take = computed(() => {
  const v = shown.value[0], vals = lanes.map((l) => ({ l, x: val(get(l, v)) })).filter((e) => e.x > 0)
  if (!vals.length) return ''
  const best = vals.slice().sort((a, b) => (metric.value === 'rps' ? b.x - a.x : a.x - b.x))[0]
  const worst = vals.slice().sort((a, b) => (metric.value === 'rps' ? a.x - b.x : b.x - a.x))[0]
  const ratio = best.x && worst.x ? (metric.value === 'rps' ? best.x / worst.x : worst.x / best.x) : 1
  const path = v === 'proxy' ? 'through the proxy' : 'direct'
  const what = metric.value === 'rps' ? `handled the most requests per second (${fmt(best.x)})` : `was fastest (${metric.value} ${fmt(best.x)} ms)`
  return `With ${conc.value} worker${conc.value > 1 ? 's' : ''} ${path}, ${best.l} ${what}` + (worst.l !== best.l ? `, about ${ratio >= 10 ? Math.round(ratio) : ratio.toFixed(1)}× ${metric.value === 'rps' ? 'more' : 'quicker'} than ${worst.l}.` : '.')
})
const ann = computed(() => `${metric.value} at concurrency ${conc.value}: ` + lanes.map((l) => `${l} ${fmt(val(get(l, shown.value[0])))} ${unit.value}`).join(', '))
function reset() { metric.value = 'p95'; conc.value = concs[concs.length > 1 ? 1 : 0]; via.value = 'both'; log.value = true }
const lat = computed(() => metric.value !== 'rps')
</script>

<template>
  <WidgetFrame title="Which lane is fastest?" goal="Pick a measure (speed or requests per second) and how many users at once; the bars show recorded results for each lane." :announce="ann" measured note="re-run with the command below; never hand-edited" @reset="reset">
    <template #head><span class="wg-pill" data-lane="none">{{ when }}</span></template>
    <div class="wg-row" style="gap:14px 22px;align-items:flex-start">
      <Presets v-model="metric" :items="metrics" label="metric" />
      <Presets v-model="via" :items="viaOpts" label="path" />
      <div class="wg-presets" role="group" aria-label="Concurrency">
        <span class="wg-label">workers</span>
        <button v-for="c in concs" :key="c" type="button" class="wg-btn sm" :aria-pressed="conc === c" @click="conc = c">{{ c }}</button>
      </div>
      <label class="wg-check"><input v-model="log" type="checkbox" /> log scale</label>
    </div>

    <Takeaway :text="take" />
    <div class="bc" role="img" :aria-label="ann">
      <div v-for="l in lanes" :key="l" class="bc-lane" :data-lane="l" @mouseenter="hot = l" @mouseleave="hot = ''">
        <div class="bc-name"><LanePill :lane="l" /><span v-if="vsPhp(l)" class="wg-hint">{{ vsPhp(l) }}</span></div>
        <div v-for="v in shown" :key="v" class="bc-bar" :class="v">
          <span class="bc-tag">{{ v === 'proxy' ? 'via proxy' : 'direct' }}</span>
          <span class="bc-track"><i :style="{ width: width(val(get(l, v))) + '%' }" /></span>
          <span class="bc-val">{{ fmt(val(get(l, v))) }}<small> {{ unit }}</small></span>
        </div>
        <div v-if="via === 'both' && overhead(l)" class="wg-hint bc-oh">{{ overhead(l) }}</div>
      </div>
      <div class="bc-axis wg-hint">{{ log ? 'log scale' : 'linear scale' }} · {{ lat ? 'lower is better' : 'higher is better' }} · {{ bench.methodology.endpoint }} · closed loop, {{ conc }} worker{{ conc > 1 ? 's' : '' }}</div>
    </div>

    <div class="wg-row">
      <button type="button" class="wg-btn sm" :disabled="busy" @click="sample">{{ busy ? 'sampling…' : 'sample this stack again' }}</button>
      <span v-for="s in now" :key="s.lane" class="wg-hint"><LanePill :lane="s.lane" /> {{ s.ms }}ms median of {{ s.n }}</span>
      <span class="wg-hint">{{ now.length ? 'one browser, one request at a time: not comparable with the chart' : 'real requests to the running stack, separate from the recorded numbers' }}</span>
    </div>

    <details class="bc-meta">
      <summary>machine and methodology</summary>
      <dl class="wg-kv">
        <dt>machine</dt><dd>{{ bench.machine.cpu }} · {{ bench.machine.logical_cpus }} logical CPUs · {{ mem }} GiB · {{ bench.machine.os }}/{{ bench.machine.arch }}</dd>
        <dt>toolchains</dt><dd>{{ Object.values(bench.machine.toolchains).map((t: any) => t.replace(/ \(.*/, '').replace('go version ', '')).join(' · ') }}</dd>
        <dt>commit</dt><dd>{{ bench.commit }} · generated {{ bench.generated_at }}</dd>
        <dt>load</dt><dd>{{ bench.methodology.load_model }}; {{ bench.methodology.warmup_s }} s warmup, {{ bench.methodology.duration_s }} s measured per cell</dd>
        <dt>percentiles</dt><dd>{{ bench.methodology.percentiles }}</dd>
        <dt v-if="bench.methodology.notes">notes</dt><dd v-if="bench.methodology.notes">{{ bench.methodology.notes }}</dd>
        <dt>caveats</dt><dd><ul class="bc-cav"><li v-for="c in bench.methodology.caveats" :key="c">{{ c }}</li></ul></dd>
      </dl>
    </details>
    <CodeOut v-model="tab" :tabs="tabs" copy-label="copy" />
  </WidgetFrame>
</template>

<style scoped>
.bc { display: grid; gap: 14px; }
.bc-lane { display: grid; gap: 4px; padding: 8px 10px; border: 1px solid var(--border); background: var(--background); transition: border-color .2s, box-shadow .2s; }
.bc-lane:hover { border-color: var(--c); box-shadow: 0 0 14px color-mix(in srgb, var(--c) 25%, transparent); }
.bc-name { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.bc-bar { display: grid; grid-template-columns: 62px 1fr 96px; gap: 8px; align-items: center; }
.bc-tag { font-size: 10.5px; color: var(--muted-foreground); }
.bc-track { height: 14px; background: var(--secondary); position: relative; overflow: hidden; }
.bc-track i { position: absolute; inset: 0 auto 0 0; background: var(--c); transition: width .45s cubic-bezier(.2, .7, .2, 1); }
.bc-bar.direct .bc-track i { background: repeating-linear-gradient(135deg, var(--c) 0 3px, color-mix(in srgb, var(--c) 40%, transparent) 3px 6px); }
.bc-val { text-align: right; font-variant-numeric: tabular-nums; color: var(--foreground); } .bc-val small { color: var(--muted-foreground); font-size: 10.5px; }
.bc-oh { padding-left: 70px; }
.bc-axis { text-align: right; }
.vp-doc .wg details.bc-meta { border: 1px solid var(--border); background: var(--background); padding: 2px 10px; margin: 0; font-size: 12px; border-radius: 0; }
.bc-meta summary { cursor: pointer; color: var(--muted-foreground); min-height: 28px; display: flex; align-items: center; }
.bc-meta summary:focus-visible { outline: 2px solid var(--ring); outline-offset: 2px; }
.bc-meta .wg-kv { margin: 8px 0 4px; }
.bc-cav { margin: 0; padding-left: 16px; } .bc-cav li { margin: 0 0 2px; }
@media (max-width: 560px) {
  .bc-bar { grid-template-columns: 1fr 84px; } .bc-tag { grid-column: 1 / -1; }
  .bc-oh { padding-left: 0; }
  .wg-kv { grid-template-columns: 1fr; } .wg-kv dd { margin-bottom: 6px; }
}
@media (prefers-reduced-motion: reduce) { .bc-track i { transition: none; } }
</style>
