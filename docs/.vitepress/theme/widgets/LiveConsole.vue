<script setup lang="ts">
// The proxy's live console, showing the proxy's own /__laneshift/stats. With no stack (static hosting) a small load
// model (load, lane capacity, cache, canary, errors) produces snapshots of the same shape instead.
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useLive } from './kit/live'

type L = 'php' | 'rust' | 'go'
const LANES: L[] = ['php', 'rust', 'go']
const BASE: Record<L, [number, number, number]> = { php: [38, 105, 190], rust: [3, 8, 15], go: [4, 10, 19] }
const CAP: Record<L, number> = { php: 160, rust: 3000, go: 2400 }
// seeded, not Math.random: the server HTML and the first client render must show the same numbers
let rs = 1
const rnd = () => (rs = (rs * 16807) % 2147483647) / 2147483647
const load = ref(240)
const cacheOn = ref(true), canaryPct = ref(20), injectRust = ref(false), injectGo = ref(false), shadowDrift = ref(false)
const paused = ref(false)
const state = reactive({ uptime: 0, canary: 'active' as 'active' | 'rolled_back', cacheHit: 0, errTicks: 0 })
const H = 60
const hist = reactive<Record<L, { rps: number[]; p95: number[] }>>({ php: { rps: [], p95: [] }, rust: { rps: [], p95: [] }, go: { rps: [], p95: [] } })
const routeHits = reactive<Record<string, number>>({ '/search*': 0, '/export/*': 0, '/checkout/*': 0, '/api/v2/*': 0, '*': 0 })
const snap = ref<any>(null)
const ann = ref('')

// live mode: the proxy's real stats, polled once a second. The model below only runs when the stack is offline.
const { st, call } = useLive()
const isLive = computed(() => st.value.mode !== 'simulated')
let es: ReturnType<typeof setInterval> | undefined
// The demo's console token (demo/config/laneshift.php). Polled, not EventSource: EventSource cannot send the header.
const stats = async () => { const h = await call('/__laneshift/stats', { headers: { Authorization: 'Bearer demo' } }); if (h?.ok && h.json && !paused.value) ingest(h.json) }
function ingest(d: any) {
  state.uptime = Math.round(d.uptime || 0)
  const lanes: Record<string, any> = {}
  for (const l of LANES) {
    const x = d.lanes?.[l] || { rps: 0, p50: 0, p95: 0, p99: 0, errors: 0, inflight: 0 }
    lanes[l] = x; hist[l].rps.push(x.rps); hist[l].p95.push(x.p95)
    if (hist[l].rps.length > H) { hist[l].rps.shift(); hist[l].p95.shift() }
  }
  snap.value = { uptime_s: state.uptime, lanes, routes: (d.routes || []).map((r: any) => ({ path: r.route + (r.methods ? ' ' + r.methods.join(',') : ''), lane: r.lane, hits: r.hits,
    canary: r.canary ? (r.canary.rolled_back ? 'rolled_back' : `${r.canary.percent}% → ${r.canary.lane}`) : null, cache_hit_rate: r.cache_hit_rate ?? null, shadow_diff_rate: r.shadow_diff_rate ?? null })) }
}
// onMounted: an immediate watcher also runs at build time, where its interval would keep node alive
onMounted(() => watch(isLive, (v) => {
  clearInterval(es); es = undefined
  if (!v) return
  for (const l of LANES) { hist[l].rps = []; hist[l].p95 = [] }
  stats(); es = setInterval(stats, 1000)
}, { immediate: true }))
const TRAFFIC = ['/lane/php/ping', '/lane/go/ping', '/lane/rust/products', '/api/v2/products', '/search?q=lamp', '/lane/go/tagged', '/demo/canary-live/hit', '/lane/php/products']
const liveTake = ref('')
async function traffic(n = 40) {
  const got: Record<string, number> = { php: 0, rust: 0, go: 0 }; let bad = 0, sent = 0, why = ''
  for (let i = 0; i < n; i++) {
    const h = await call(TRAFFIC[i % TRAFFIC.length])
    if (!h) { why = (st.value.why || 'no answer').replace(/^request failed: /, ''); break }
    sent++; if (h.status >= 500) bad++; if (h.lane in got) got[h.lane]++
  }
  await stats()
  if (why) { liveTake.value = `The request failed: ${why}.` + (sent ? ` ${sent} requests went through first.` : ''); return }
  const slow = snap.value ? LANES.slice().sort((a, b) => snap.value.lanes[b].p95 - snap.value.lanes[a].p95)[0] : ''
  liveTake.value = `Sent ${sent} requests: ${got.php} answered by php, ${got.rust} by rust, ${got.go} by go${bad ? `, ${bad} of them server errors` : ''}.` + (slow ? ` In the proxy's own numbers, ${slow} is the slowest lane right now (95% of its answers took under ${snap.value.lanes[slow].p95}ms).` : '')
}
const touched = ref(false)
watch([load, cacheOn, canaryPct, injectRust, injectGo, shadowDrift], () => (touched.value = true))
const simTake = computed(() => {
  const s = snap.value
  if (!touched.value || !s) return ''
  const busy = LANES.slice().sort((a, b) => s.lanes[b].rps - s.lanes[a].rps)[0]
  const failing = LANES.filter((l) => s.lanes[l].errors > 5)
  const drift = s.routes.some((r: any) => r.shadow_diff_rate > 0.05)
  return `With about ${load.value} requests a second coming in, ${busy} is the busiest lane.` + (failing.length ? ` ${failing.join(' and ')} ${failing.length > 1 ? 'are' : 'is'} returning errors.` : ' No lane is returning many errors.') + (state.canary === 'rolled_back' ? ' The canary was switched off automatically because its lane kept failing.' : '') + (drift ? ' The copy sent to php (shadow) now disagrees with rust on many requests.' : '')
})
const jit = (x: number, p = 0.08) => x * (1 + (rnd() * 2 - 1) * p)

function tick() {
  state.uptime++
  const shares: Record<string, number> = { '/search*': 0.25, '/export/*': 0.08, '/checkout/*': 0.22, '/api/v2/*': 0.15, '*': 0.3 }
  const L0 = jit(load.value, 0.05)
  state.cacheHit = cacheOn.value ? Math.min(0.86, state.cacheHit + 0.06) : Math.max(0, state.cacheHit - 0.2)
  const cPct = state.canary === 'active' ? canaryPct.value : 0
  const lane: Record<L, number> = { php: 0, rust: 0, go: 0 }
  const rt: Record<string, any> = {}
  const add = (route: string, l: L, n: number, extra: any = {}) => { routeHits[route] += Math.round(n); rt[route] = { lane: l, hits: routeHits[route], canary: null, cache: null, diff: null, ...extra } }
  const sRps = L0 * shares['/search*']; lane.rust += sRps * (1 - state.cacheHit); add('/search*', 'rust', sRps, { cache: +state.cacheHit.toFixed(3) })
  const eRps = L0 * shares['/export/*']; lane.go += eRps; add('/export/*', 'go', eRps)
  const cRps = L0 * shares['/checkout/*']; lane.rust += cRps * (cPct / 100); lane.php += cRps * (1 - cPct / 100); add('/checkout/*', 'php', cRps, { canary: state.canary === 'rolled_back' ? 'rolled_back' : `${cPct}%` })
  const aRps = L0 * shares['/api/v2/*']; lane.rust += aRps; lane.php += aRps * 0.1; add('/api/v2/*', 'rust', aRps, { diff: +(shadowDrift.value ? 0.12 + rnd() * 0.03 : 0.004 + rnd() * 0.004).toFixed(3) })
  const oRps = L0 * shares['*']; lane.php += oRps; add('*', 'php', oRps)
  const lanes: Record<string, any> = {}
  for (const l of LANES) {
    const f = 1 + Math.pow(lane[l] / CAP[l], 2) * 3
    const inj = (l === 'rust' && injectRust.value) || (l === 'go' && injectGo.value)
    const [a, b, c] = BASE[l]
    const rps = Math.round(lane[l])
    const errors = Math.round(rps * (inj ? 0.35 : 0.0006))
    lanes[l] = { rps, p50: +jit(a * f).toFixed(1), p95: +jit(b * f, 0.12).toFixed(1), p99: +jit(c * f, 0.15).toFixed(1), errors, inflight: Math.max(0, Math.round((rps * jit(a * f)) / 1000 + (inj ? 2 : 0))) }
    hist[l].rps.push(rps); hist[l].p95.push(lanes[l].p95)
    if (hist[l].rps.length > H) { hist[l].rps.shift(); hist[l].p95.shift() }
  }
  // a sustained canary-lane 5xx rate trips the rollback (modelled: 5 consecutive bad seconds)
  if (state.canary === 'active' && canaryPct.value > 0 && injectRust.value) {
    if (++state.errTicks >= 5) { state.canary = 'rolled_back'; ann.value = 'canary auto-rolled back: rust 5xx rate over max_error_rate' }
  } else state.errTicks = 0
  snap.value = { uptime_s: state.uptime, lanes, routes: Object.entries(rt).map(([path, r]) => ({ path, lane: r.lane, hits: r.hits, canary: r.canary, cache_hit_rate: r.cache, shadow_diff_rate: r.diff })) }
}
watch(isLive, (v) => { if (!v) { for (let i = 0; i < H; i++) tick(); state.uptime = 0 } })
let timer = 0 // onMounted: setup also runs at build time, for the server HTML
onMounted(() => { timer = window.setInterval(() => { if (!paused.value && !isLive.value) tick() }, 1000) })
onBeforeUnmount(() => { clearInterval(timer); clearInterval(es) })

const spark = (v: number[], w = 120, h = 30) => {
  const max = Math.max(...v, 1), min = Math.min(...v), span = Math.max(max - min, max * 0.2, 1)
  return v.map((y, i) => `${((i / (H - 1)) * w).toFixed(1)},${(h - 2 - ((y - min) / span) * (h - 4)).toFixed(1)}`).join(' ')
}
const hms = (s: number) => [Math.floor(s / 3600), Math.floor((s % 3600) / 60), s % 60].map((x) => String(x).padStart(2, '0')).join(':')
const totalRps = computed(() => LANES.reduce((a, l) => a + (snap.value?.lanes[l].rps ?? 0), 0))
const presets = [{ id: 'quiet', label: 'quiet' }, { id: 'peak', label: 'peak load' }, { id: 'cache', label: 'cache cold → warm' }, { id: 'rust', label: 'rust 5xx + canary' }, { id: 'drift', label: 'shadow drift' }]
function preset(id: string) {
  load.value = 240; cacheOn.value = true; canaryPct.value = 20; injectRust.value = false; injectGo.value = false; shadowDrift.value = false; state.canary = 'active'; state.errTicks = 0
  if (id === 'quiet') load.value = 40
  if (id === 'peak') load.value = 1200
  if (id === 'cache') state.cacheHit = 0
  if (id === 'rust') { injectRust.value = true; canaryPct.value = 30 }
  if (id === 'drift') shadowDrift.value = true
  ann.value = 'scenario ' + id
}
function reset() { liveTake.value = ''; preset('default'); paused.value = false; ann.value = 'reset' }
const json = computed(() => JSON.stringify(snap.value, null, 2))
const code = computed(() => [
  { id: 'curl', label: 'curl', lane: 'proxy', code: `curl -N http://127.0.0.1:8080/__laneshift/stream\n# one JSON snapshot per second (SSE)\n# with a token (config console.token):\ncurl -N -H "Authorization: Bearer $LANESHIFT_CONSOLE_TOKEN" http://127.0.0.1:8080/__laneshift/stream` },
  { id: 'cfg', label: 'config', lane: 'php', code: `// config/laneshift.php\n'console' => ['token' => env('LANESHIFT_CONSOLE_TOKEN')],` },
  { id: 'json', label: 'stream JSON', lane: 'proxy', code: `data: ${JSON.stringify(snap.value)}\n\n# pretty:\n${json.value}` },
])
const fmt = (n: number) => n.toLocaleString('en-US')
</script>

<template>
  <WidgetFrame title="Watch the lanes work" goal="See how many requests each lane is handling and how fast it answers. Press send, or turn on a problem, and watch the numbers move." :announce="ann"
    :live="st" :note="isLive ? 'snapshots from the proxy\'s /__laneshift/stats' : ''" @reset="reset">
    <Presets v-if="!isLive" :items="presets" label="scenario" @pick="preset($event.id)" />
    <div v-else class="wg-row">
      <button type="button" class="wg-btn primary" @click="traffic(40)">send 40 real requests</button>
      <span class="wg-hint">through the proxy to php, rust and go; the cards below are the proxy's own measurements (rolling window), not a model</span>
    </div>
    <div class="lc">
      <div class="lc-top">
        <span><b>{{ fmt(totalRps) }}</b> req/s</span><span class="wg-dim">uptime {{ hms(state.uptime) }}</span>
        <span class="lc-stream" :class="{ off: paused }"><i />{{ paused ? 'paused' : isLive ? 'proxy stats · polled 1/s' : 'load model · 1/s' }}</span>
      </div>
      <div class="wg-lanes lc-lanes">
        <div v-for="l in LANES" :key="l" class="lc-card" :data-lane="l">
          <div class="lc-h"><LanePill :lane="l" /><b class="lc-big">{{ snap?.lanes[l].rps }}</b><span class="wg-dim">rps</span></div>
          <svg viewBox="0 0 120 30" preserveAspectRatio="none" class="lc-spark" role="img" :aria-label="`${l} requests per second, last 60 seconds`"><polyline :points="spark(hist[l].rps)" fill="none" stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke" /></svg>
          <svg viewBox="0 0 120 30" preserveAspectRatio="none" class="lc-spark dim" role="img" :aria-label="`${l} p95 latency, last 60 seconds`"><polyline :points="spark(hist[l].p95)" fill="none" stroke="currentColor" stroke-width="1" vector-effect="non-scaling-stroke" /></svg>
          <dl class="lc-kv">
            <dt>p50</dt><dd>{{ snap?.lanes[l].p50 }}ms</dd><dt>p95</dt><dd>{{ snap?.lanes[l].p95 }}ms</dd><dt>p99</dt><dd>{{ snap?.lanes[l].p99 }}ms</dd>
            <dt>errors</dt><dd :class="snap?.lanes[l].errors > 5 ? 'wg-bad' : ''">{{ snap?.lanes[l].errors }}/s</dd><dt>inflight</dt><dd>{{ snap?.lanes[l].inflight }}</dd>
          </dl>
        </div>
      </div>
      <div class="lc-scroll">
        <table class="lc-t">
          <thead><tr><th>route</th><th>lane</th><th>hits</th><th>canary</th><th>cache hit</th><th>shadow diff</th></tr></thead>
          <tbody>
            <tr v-for="r in snap?.routes" :key="r.path">
              <td><code>{{ r.path }}</code></td><td><LanePill :lane="r.lane" /></td><td>{{ fmt(r.hits) }}</td>
              <td :class="r.canary === 'rolled_back' ? 'wg-bad' : ''">{{ r.canary ?? '·' }}</td>
              <td>{{ r.cache_hit_rate !== null ? (r.cache_hit_rate * 100).toFixed(0) + '%' : '·' }}</td>
              <td :class="r.shadow_diff_rate > 0.05 ? 'wg-bad' : ''">{{ r.shadow_diff_rate !== null ? (r.shadow_diff_rate * 100).toFixed(1) + '%' : '·' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
    <div v-if="!isLive" class="wg-row">
      <label class="wg-label" for="lc-load">load</label><input id="lc-load" v-model.number="load" type="range" min="20" max="2000" step="20" class="wg-range" style="flex:1;min-width:100px" /><b>{{ load }} rps</b>
      <label class="wg-label" for="lc-can">canary</label><input id="lc-can" v-model.number="canaryPct" type="range" min="0" max="100" class="wg-range" style="width:100px" @input="state.canary = 'active'" /><b>{{ canaryPct }}%</b>
    </div>
    <div v-if="!isLive" class="wg-row">
      <label class="wg-check"><input v-model="cacheOn" type="checkbox" /> cache /search*</label>
      <label class="wg-check"><input v-model="injectRust" type="checkbox" /> rust 5xx</label>
      <label class="wg-check"><input v-model="injectGo" type="checkbox" /> go 5xx</label>
      <label class="wg-check"><input v-model="shadowDrift" type="checkbox" /> shadow drift</label>
      <button type="button" class="wg-btn sm" :aria-pressed="paused" @click="paused = !paused">{{ paused ? '▶ resume' : '❚❚ pause' }}</button>
      <button v-if="state.canary === 'rolled_back'" type="button" class="wg-btn sm" @click="state.canary = 'active'">re-arm canary</button>
    </div>
    <Takeaway :text="isLive || liveTake ? liveTake : simTake" />
    <CodeOut :tabs="code" copy-label="copy as curl" />
  </WidgetFrame>
</template>

<style scoped>
.lc { border: 1px solid var(--border); background: var(--background); min-width: 0; }
.lc-top { display: flex; flex-wrap: wrap; gap: 6px 18px; align-items: center; padding: 8px 12px; border-bottom: 1px solid var(--border); font-size: 12px; }
.lc-top b { font-size: 15px; }
.lc-stream { margin-left: auto; display: inline-flex; gap: 6px; align-items: center; font-size: 11px; }
.lc-stream i { width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.lc-stream.off { opacity: .6; }
.lc-lanes { display: grid; grid-template-columns: repeat(3, 1fr); gap: 1px; background: var(--border); }
.lc-card { background: var(--background); padding: 10px 12px; min-width: 0; }
.lc-h { display: flex; align-items: baseline; gap: 8px; }
.lc-big { font-size: 22px; margin-left: auto; line-height: 1; }
.lc-spark { width: 100%; height: 30px; display: block; margin-top: 6px; color: var(--signal-ink, currentColor); }
.lc-spark.dim { height: 18px; opacity: .6; }
.lc-kv { display: grid; grid-template-columns: 1fr auto; gap: 1px 8px; margin: 6px 0 0; font-size: 11.5px; }
.lc-kv dt { opacity: .65; } .lc-kv dd { margin: 0; text-align: right; }
.lc-scroll { overflow-x: auto; border-top: 1px solid var(--border); }
.lc-t { width: 100%; border-collapse: collapse; font-size: 11.5px; white-space: nowrap; margin: 0; display: table; }
.lc-t th { text-align: left; font-weight: 400; font-size: 10px; letter-spacing: .08em; text-transform: uppercase; opacity: .65; padding: 5px 10px; border: 0; background: none; }
.lc-t td { padding: 5px 10px; border: 0; border-top: 1px dashed var(--border); }
.lc-t tr { background: none; }
@media (max-width: 640px) { .lc-lanes { grid-template-columns: 1fr; } }
</style>
