<script setup lang="ts">
// laneshift:dev. Supervisor prefixes every line of every process with `[name] ` (src/Dev/Supervisor.php).
// Online: sends real requests on load, then tails the proxy access log and the lanes' own logs for those request ids.
// The scripted session below is only for static hosting.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useLive } from './kit/live'

type L = { lane: 'php' | 'rust' | 'go' | 'proxy'; t: string }
const rid = (n: number) => `0194f2c${n}-7b1e-7a3d-9c20-5e8d1f0a44b${n}`
const acc = (lane: string, method: string, path: string, status: number, ms: number, n: number, extra = '') =>
  `{"request_id":"${rid(n)}","method":"${method}","path":"${path}","status":${status},"duration_ms":${ms},"lane":"${lane}","route":"${extra}"}`
const SCRIPT: L[] = [
  { lane: 'php', t: 'INFO  Server running on [http://127.0.0.1:8000].' },
  { lane: 'rust', t: '   Compiling laneshift v0.1.0' },
  { lane: 'go', t: 'laneshift go lane listening on 127.0.0.1:7002' },
  { lane: 'rust', t: '    Finished dev [unoptimized] target(s) in 4.21s' },
  { lane: 'rust', t: '{"level":"info","msg":"listening","lane":"rust","addr":"127.0.0.1:7001"}' },
  { lane: 'proxy', t: 'laneshift-proxy listening on 127.0.0.1:8080 (3 routes, php http://127.0.0.1:8000)' },
  { lane: 'proxy', t: acc('rust', 'GET', '/search', 200, 3, 1, '/search*') },
  { lane: 'rust', t: `{"level":"info","msg":"request","lane":"rust","request_id":"${rid(1)}","path":"/search","status":200}` },
  { lane: 'proxy', t: acc('php', 'GET', '/dashboard', 200, 41, 2) },
  { lane: 'php', t: `127.0.0.1 [200]: GET /dashboard  (${rid(2).slice(0, 8)}…)` },
  { lane: 'proxy', t: acc('go', 'POST', '/export/orders.csv', 200, 18, 3, '/export/*') },
  { lane: 'go', t: `{"level":"info","msg":"export done","lane":"go","request_id":"${rid(3)}","rows":1280}` },
  { lane: 'proxy', t: acc('rust', 'GET', '/api/v2/products', 200, 4, 4, '/api/v2/*') },
  { lane: 'proxy', t: `{"request_id":"${rid(4)}","shadow":true,"lane":"php","status":200,"duration_ms":57,"diff":false}` },
  { lane: 'php', t: `127.0.0.1 [200]: GET /api/v2/products  (shadow ${rid(4).slice(0, 8)}…)` },
  { lane: 'go', t: `{"level":"error","msg":"s3 timeout","lane":"go","request_id":"${rid(5)}"}` },
  { lane: 'proxy', t: acc('go', 'POST', '/export/big.csv', 502, 5003, 5, '/export/*') },
  { lane: 'php', t: 'ERROR Illuminate\\Database\\QueryException: SQLSTATE[HY000] (users)' },
  { lane: 'proxy', t: acc('rust', 'GET', '/search', 200, 2, 6, '/search*') },
]
const COLORS = { php: 'php', rust: 'rust', go: 'go', proxy: 'proxy' } as const
const { st, call } = useLive()
const real = ref<L[] | null>(null), busy = ref(false), failed = ref(''), sent = ref(0)
const offline = computed(() => st.value.mode === 'simulated')
const script = computed(() => real.value ?? (offline.value ? SCRIPT : []))
async function tail() {
  busy.value = true; stop()
  const ids = new Set<string>(); failed.value = ''
  for (const p of ['/search?q=a', '/api/v2/products', '/lane/rust/products', '/lane/go/products', '/lane/php/products', '/demo/session']) {
    const h = await call(p, { redirect: 'follow' })
    if (h?.headers['x-laneshift-request-id']) ids.add(h.headers['x-laneshift-request-id'].split(',')[0])
  }
  sent.value = ids.size
  if (ids.size) {
    await new Promise((r) => setTimeout(r, 500)) // let the proxy and lanes write their lines
    const rows: { ts: number; lane: L['lane']; row: any }[] = []
    const add = (lane: L['lane'], list: any[] = []) => list.forEach((row) => ids.has(row.request_id) && rows.push({ ts: Date.parse(row.ts ?? row.time), lane, row }))
    add('proxy', (await call('/demo/edge/log'))?.json?.rows)
    add('rust', (await call('/lane/rust/logs'))?.json?.logs)
    add('go', (await call('/lane/go/logs'))?.json?.lines)
    real.value = rows.sort((a, b) => a.ts - b.ts).map(({ lane, row: r }) => ({ lane, t: JSON.stringify({ request_id: r.request_id, msg: r.msg, method: r.method, path: r.path, status: r.status, ms: r.duration_ms ?? r.ms, lane: r.lane }) }))
    hl.value = ''; shown.value = real.value.length // real lines show at once; replay animates them
  }
  else if (!offline.value) failed.value = 'none of the test requests got an answer'
  busy.value = false
}
const shown = ref(0), playing = ref(false), speed = ref(1), on = ref({ php: true, rust: true, go: true, proxy: true }), hl = ref('')
const log = ref<HTMLElement>()
let timer: number | undefined
const lines = computed(() => script.value.slice(0, shown.value).filter((l) => on.value[l.lane]))
const reqId = (t: string) => t.match(/request_id":"([0-9a-f-]{32,36})"/)?.[1] || ''
function tick() { if (shown.value >= script.value.length) return stop(); shown.value++ }
function start() { if (shown.value >= script.value.length) shown.value = 0; playing.value = true; clearInterval(timer); timer = window.setInterval(tick, 900 / speed.value) }
function stop() { playing.value = false; clearInterval(timer) }
const isErr = (t: string) => /"status":5|"level":"error"|ERROR/.test(t)
const toggle = () => (playing.value ? stop() : start())
const step = () => { stop(); tick() }
onMounted(tail)
const reset = () => { if (!offline.value) tail(); stop(); real.value = null; shown.value = 0; hl.value = ''; speed.value = 1; on.value = { php: true, rust: true, go: true, proxy: true } }
watch(speed, () => playing.value && start())
watch(shown, () => nextTick(() => log.value && (log.value.scrollTop = log.value.scrollHeight)))
onBeforeUnmount(() => clearInterval(timer))
const presets = [{ id: 'proxy-only', label: 'proxy only' }, { id: 'lanes', label: 'rust + go' }, { id: 'all', label: 'all' }, { id: 'errors', label: 'jump to the 502' }]
function pick(p: any) {
  if (p.id === 'errors') { stop(); real.value = null; shown.value = 17; hl.value = rid(5); on.value = { php: true, rust: true, go: true, proxy: true }; return }
  on.value = { php: p.id === 'all', rust: p.id !== 'proxy-only', go: p.id !== 'proxy-only', proxy: p.id !== 'lanes' }
  if (p.id === 'proxy-only') on.value.proxy = true
  if (!playing.value && !shown.value) start()
}
const out = `# config/laneshift.php\n'dev' => [\n    'lanes' => [\n        'rust' => ['command' => 'cargo run', 'cwd' => base_path('lanes/rust')],\n        'go' => ['command' => 'go run .', 'cwd' => base_path('lanes/go')],\n    ],\n    'proxy' => ['command' => 'laneshift-proxy -config {config} -listen {listen} -php {php}', 'cwd' => base_path()],\n],\n\n$ php artisan laneshift:dev`
const tip = computed(() => {
  const n = script.value.length
  if (hl.value) {
    const m = script.value.slice(0, shown.value).filter((l) => reqId(l.t) === hl.value)
    return `Following request ${hl.value.slice(0, 8)}: ${m.length} log line${m.length === 1 ? '' : 's'} from ${[...new Set(m.map((l) => l.lane))].join(' and ')}; the other requests are dimmed.`
  }
  if (failed.value) return `The request failed: ${failed.value}.`
  if (!shown.value) return ''
  const hid = shown.value - lines.value.length
  const base = `Showing ${shown.value} of ${n} log lines` + (hid ? `; ${hid} hidden by your lane filter` : '') + '.'
  return real.value ? `Sent ${sent.value} real requests. ${base}` : `${base} This is a recorded sample, not your stack.`
})
const ann = computed(() => `${shown.value} of ${script.value.length} log lines`)
</script>

<template>
  <WidgetFrame title="Follow one request through the logs" goal="Each line is tagged with the part of the app that wrote it. Press play, hide lanes you do not care about, then click a ⌖ id to follow a single request from the proxy to the lane that answered."  :live="st" note="log lines from real requests, prefixed like laneshift:dev does" :announce="ann" @reset="reset">
    <Presets :items="offline ? presets : presets.filter((p) => p.id !== 'errors')" label="view" @pick="pick" />
    <div class="wg-row">
      <button v-if="!offline" type="button" class="wg-btn primary" :disabled="busy" @click="tail">{{ busy ? 'sending…' : 'send more requests and tail the logs' }}</button>
      <button type="button" class="wg-btn" @click="toggle">{{ playing ? '❚❚ pause' : shown >= script.length ? '↺ replay' : '▶ play' }}</button>
      <button type="button" class="wg-btn" :disabled="shown >= script.length" @click="step">step ›</button>
      <label class="wg-check">speed <input v-model.number="speed" class="wg-range" type="range" min="0.5" max="4" step="0.5" aria-label="Speed" /> {{ speed }}×</label>
      <span class="wg-presets" role="group" aria-label="Lane filter">
        <label v-for="(c, l) in COLORS" :key="l" class="wg-check"><input v-model="on[l]" type="checkbox" /><LanePill :lane="c" /></label>
      </span>
    </div>
    <div ref="log" class="wg-log" role="log" tabindex="0" aria-label="Multiplexed log" style="height:260px">
      <div v-if="!lines.length" class="wg-dim">{{ offline ? 'press play for a sample session: laneshift:dev starts php, the lanes and the proxy and prefixes every line with [name].' : busy ? 'sending requests and reading the logs…' : 'no log lines yet: send requests' }}</div>
      <div v-for="(l, i) in lines" :key="i" :style="hl && reqId(l.t) === hl ? 'background:color-mix(in srgb,var(--signal) 14%,transparent)' : hl && reqId(l.t) ? 'opacity:.45' : ''" style="white-space:pre-wrap;overflow-wrap:anywhere">
        <span :data-lane="l.lane" style="color:var(--c)">[{{ l.lane }}]</span>
        <template v-if="reqId(l.t)"> <button type="button" class="wg-btn sm ghost" :aria-pressed="hl === reqId(l.t)" :title="'highlight request ' + reqId(l.t)" @click="hl = hl === reqId(l.t) ? '' : reqId(l.t)">⌖ {{ reqId(l.t).slice(0, 8) }}</button></template>
        <span :class="isErr(l.t) ? 'wg-bad' : ''"> {{ l.t }}</span>
      </div>
    </div>
    <Takeaway :text="tip" />
    <p class="wg-hint" style="margin:0">Click a ⌖ id to follow one request through proxy → lane (the proxy sets <code>X-Laneshift-Request-Id</code>, lanes log it).</p>
    <CodeOut :code="out" file="config/laneshift.php" copy-label="copy config" />
  </WidgetFrame>
</template>
