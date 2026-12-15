<script setup lang="ts">
// Mirrors proxy/shadow.go: sample only GET/HEAD on shadow:true routes (rand < sample), compare status,
// normalizeBody (JSON re-encoded with sorted keys) and ms; one JSON line per comparison (Report struct);
// summary = laneshift:shadow:report (per-route count, status≠, body≠, p50/p95 via Report::pct).
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { randHex, sha256hex } from './kit/util'
import { useLive } from './kit/live'
import { sleep } from './kit/util'

// live mode: real GETs to /api/v2/* (rust answers, the proxy replays to php and appends a line to shadow.jsonl); we read that very line back by request id.
const { st, call } = useLive()
const isLive = computed(() => st.value.mode === 'live')
interface LiveRow { n: number; req: string; lane: string; status: number; ms: number; rid: string; line?: any; note?: string }
const lrows = ref<LiveRow[]>([]), lview = ref<LiveRow | null>(null), lfail = ref('')
async function lsend(method: string, path: string) {
  lfail.value = ''
  const h = await call(path, { method })
  if (!h) { lfail.value = (st.value.why || 'no answer').replace(/^request failed: /, ''); return }
  const rid = (h.headers['x-laneshift-request-id'] || '').split(',')[0].trim() // the proxy and the lane both set it: fetch joins duplicates with ", "
  const row: LiveRow = { n: lrows.value.length + 1, req: `${method} ${path}`, lane: h.lane, status: h.status, ms: h.ms, rid }
  lrows.value = [row, ...lrows.value].slice(0, 30)
  if (!rid) return
  for (let i = 0; i < 8 && !row.line; i++) {  // the proxy writes the shadow line after the replay finishes
    await sleep(250)
    const r = await call('/lane/php/widgets/shadow/report?request_id=' + rid)
    row.line = r?.json?.lines?.[0]
    lrows.value = [...lrows.value]
  }
  if (!row.line) { row.note = 'not shadowed (sampling / method)'; lrows.value = [...lrows.value] }
}
const lbad = (l: any) => l && (!l.status_match || !l.body_match)
const what = (l: any) => [!l.status_match && 'status', !l.body_match && 'body'].filter(Boolean).join(' and ')
const liveTake = computed(() => {
  if (lfail.value) return `The request failed: ${lfail.value}.`
  const r = lrows.value[0]
  if (!r) return ''
  const head = `${r.req} was answered by ${r.lane} (status ${r.status}, ${r.ms}ms)`
  if (r.line) return `${head}, and the proxy quietly replayed it on ${r.line.shadow.lane} (status ${r.line.shadow.status}, ${r.line.shadow.ms}ms). ${lbad(r.line) ? `The ${what(r.line)} differed.` : 'Status and body matched.'}`
  if (r.note) return `${head}. It was not copied to php: the proxy only copies some GET and HEAD requests on shadowed routes.`
  return `${head}. Waiting to see whether php got a copy…`
})
const simTake = computed(() => {
  const r = rows.value[0]
  if (!r) return ''
  if (!r.line) return `Request ${r.id} (${r.method} ${r.path}) was not copied to php: ${r.why}.`
  const l = r.line
  return `Request ${r.id} (${r.method} ${r.path}) was answered by rust in ${l.primary.ms}ms and copied to php (${l.shadow.ms}ms). ${bad(r) ? `The ${what(l)} differed.` : 'Status and body matched.'}`
})

type Side = { lane: string; status: number; ms: number }
type Row = { id: number; method: string; path: string; sampled: boolean; why: string; line?: any; pBody?: string; sBody?: string; open?: boolean }
const sample = ref(0.5), stream = ref(false)
const div = reactive({ extra: false, status: false, slow: false })
const rows = ref<Row[]>([]), pick = ref(''), n = ref(0), fire = ref(0), lastLane = ref('rust'), ann = ref('')
let timer: number | undefined

// scripted endpoints: what Rust answers vs what Laravel answers (key order differs on purpose: normalization must hide it)
const ENDPOINTS = [
  { m: 'GET', p: '/api/v2/products', q: '', php: { status: 200, ms: 84, body: '{"data":[{"id":1,"name":"Mug","price":"9.50"}],"total":1}' }, lane: { status: 200, ms: 9, body: '{"total":1,"data":[{"price":"9.50","name":"Mug","id":1}]}' } },
  { m: 'GET', p: '/api/v2/orders/42', q: '', php: { status: 200, ms: 61, body: '{"id":42,"status":"paid"}' }, lane: { status: 200, ms: 7, body: '{"status":"paid","id":42}' } },
  { m: 'GET', p: '/api/v2/search', q: 'q=lamp', php: { status: 200, ms: 120, body: '{"hits":3}' }, lane: { status: 200, ms: 11, body: '{"hits":3}' } },
  { m: 'HEAD', p: '/api/v2/products', q: '', php: { status: 200, ms: 40, body: '' }, lane: { status: 200, ms: 4, body: '' } },
  { m: 'POST', p: '/api/v2/orders', q: '', php: { status: 201, ms: 90, body: '{"id":43}' }, lane: { status: 201, ms: 10, body: '{"id":43}' } },
  { m: 'GET', p: '/dashboard', q: '', php: { status: 200, ms: 70, body: '<html>' }, lane: { status: 200, ms: 70, body: '<html>' }, noshadow: true },
]
function sortKeys(v: any): any { return Array.isArray(v) ? v.map(sortKeys) : v && typeof v === 'object' ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, sortKeys(v[k])])) : v }
const normalize = (b: string) => { try { return JSON.stringify(sortKeys(JSON.parse(b))) } catch { return b.trim() } }
const redactQuery = async (q: string) => (await Promise.all(q.split('&').filter(Boolean).map(async (kv) => { const [k, v = ''] = kv.split('='); return `${k}=${(await sha256hex(v)).slice(0, 8)}` }))).join('&')

async function sendOne(i?: number) {
  const e = ENDPOINTS[i ?? Math.floor(Math.random() * ENDPOINTS.length)]
  const primary = { ...e.lane }
  // scripted divergences (only on the shadowed JSON routes)
  if (e.p.startsWith('/api/v2') && e.lane.body.startsWith('{')) {
    if (div.extra) primary.body = primary.body.replace(/^\{/, '{"cached":true,')
    if (div.status && e.m === 'GET') primary.status = 500
    if (div.slow) primary.ms = e.php.ms * 4
  }
  const id = ++n.value, shadowRoute = e.p.startsWith('/api/v2/') && !e.noshadow
  const isSafe = e.m === 'GET' || e.m === 'HEAD'
  const roll = Math.random()
  let why = '', sampled = false
  if (!shadowRoute) why = 'route has no shadow:true'
  else if (!isSafe) why = `${e.m} is never replayed`
  else if (!(roll < sample.value)) why = `not sampled (rand ${roll.toFixed(2)} ≥ ${sample.value})`
  else sampled = true
  const row: Row = { id, method: e.m, path: e.p + (e.q ? '?' + e.q : ''), sampled, why }
  lastLane.value = shadowRoute ? 'rust' : 'php'; fire.value++
  if (sampled) {
    const pn = normalize(primary.body), sn = normalize(e.php.body)
    row.line = {
      ts: new Date().toISOString(), request_id: crypto.randomUUID(), method: e.m, path: e.p,
      ...(e.q ? { query: await redactQuery(e.q) } : {}), route: '/api/v2/*',
      primary: { lane: 'rust', status: primary.status, ms: primary.ms } as Side, shadow: { lane: 'php', status: e.php.status, ms: e.php.ms } as Side,
      status_match: primary.status === e.php.status, body_match: pn === sn, latency_delta_ms: primary.ms - e.php.ms,
    }
    row.pBody = pn; row.sBody = sn
  }
  rows.value = [row, ...rows.value].slice(0, 40)
  ann.value = `request ${id}: ${row.method} ${row.path}, ${sampled ? (row.line.status_match && row.line.body_match ? 'shadowed, match' : 'shadowed, DIFF') : 'not shadowed'}`
}
function toggleStream() { stream.value = !stream.value; clearInterval(timer); if (stream.value) timer = window.setInterval(() => sendOne(), 800) }
onBeforeUnmount(() => clearInterval(timer))
function reset() { clearInterval(timer); stream.value = false; rows.value = []; n.value = 0; sample.value = 0.5; Object.assign(div, { extra: false, status: false, slow: false }); pick.value = ''; ann.value = 'reset' }
const presets = [{ id: 'clean', label: 'identical (key order differs)' }, { id: 'extra', label: 'extra field' }, { id: 'status', label: 'status 500' }, { id: 'slow', label: 'slow lane' }, { id: 'all', label: 'everything' }]
function preset(p: { id: string }) { Object.assign(div, { extra: p.id === 'extra' || p.id === 'all', status: p.id === 'status' || p.id === 'all', slow: p.id === 'slow' || p.id === 'all' }); pick.value = p.id; sample.value = 1 }

const shadowed = computed(() => rows.value.filter((r) => r.line))
const pct = (v: number[], p: number) => { if (!v.length) return '–'; const s = [...v].sort((a, b) => a - b); return s[Math.max(0, Math.ceil(p * s.length) - 1)] }
const sum = computed(() => {
  const L = shadowed.value.map((r) => r.line)
  return { n: L.length, st: L.filter((l) => !l.status_match).length, bd: L.filter((l) => !l.body_match).length, l50: pct(L.map((l) => l.primary.ms), .5), l95: pct(L.map((l) => l.primary.ms), .95), p50: pct(L.map((l) => l.shadow.ms), .5), p95: pct(L.map((l) => l.shadow.ms), .95) }
})
const jsonl = computed(() => shadowed.value.slice().reverse().map((r) => JSON.stringify(r.line)).join('\n'))
const cfg = computed(() => `['path' => '/api/v2/*', 'lane' => 'rust', 'shadow' => true],\n// ...\n'shadow' => ['sample' => ${sample.value}, 'report' => storage_path('laneshift/shadow.jsonl')],`)
const report = computed(() => `route        n  status≠ body≠ lane p50 p95 | php p50 p95\n/api/v2/*   ${sum.value.n}  ${sum.value.st}  ${sum.value.bd}  ${sum.value.l50} ${sum.value.l95} | ${sum.value.p50} ${sum.value.p95}\n${sum.value.st + sum.value.bd} diff(s)`)
const view = ref<Row | null>(null)
const bad = (r: Row) => r.line && (!r.line.status_match || !r.line.body_match)
</script>

<template>
  <WidgetFrame title="Compare a new lane with the old one" goal="Send a request: rust answers you, while a hidden copy goes to php. Look for match or diff beside each request." :announce="ann" :live="st" @reset="isLive ? (lrows = [], lview = null, lfail = '') : reset()">
    <template v-if="isLive">
      <div class="wg-row">
        <button class="wg-btn primary" type="button" @click="lsend('GET', '/api/v2/products')">GET /api/v2/products</button>
        <button class="wg-btn" type="button" @click="lsend('GET', '/api/v2/products?tag=home')">GET …?tag=home</button>
        <button class="wg-btn" type="button" @click="lsend('HEAD', '/api/v2/products')">HEAD</button>
        <button class="wg-btn" type="button" @click="lsend('GET', '/lane/rust/ping')">GET /lane/rust/ping (not shadowed)</button>
      </div>
      <div class="wg-flow stack">
        <LaneBox lane="proxy" title="proxy" sub="answers from the primary lane" on />
        <PacketLine lane="rust" on :fire="lrows.length" />
        <LaneBox lane="rust" title="rust" sub="primary, the client sees this" :on="lrows.length > 0" />
        <PacketLine lane="php" :fire="lrows.filter((r) => r.line).length" dash label="replay" />
        <LaneBox lane="php" title="php" sub="shadow, the client never sees it" :on="false" />
      </div>
      <Takeaway :text="liveTake" />
      <p class="wg-hint" style="margin:0">Each row is a real request; the shadow side is read back from the proxy's own <code>shadow.jsonl</code> by <code>X-Laneshift-Request-Id</code>. Click a row for the raw line.</p>
      <div class="wg-log" role="log" aria-label="Request stream" style="min-height:120px">
        <p v-if="!lrows.length" class="wg-dim">no requests yet</p>
        <button v-for="r in lrows" :key="r.n + r.rid" type="button" class="wg-btn ghost" style="display:flex;width:100%;gap:10px;text-align:left;border:0;border-bottom:1px dashed var(--border);min-height:24px;align-items:baseline" @click="lview = lview === r ? null : r">
          <span class="wg-dim">#{{ r.n }}</span><LanePill :lane="r.lane as any" /><span>{{ r.req }}</span><span class="wg-dim">{{ r.status }}</span>
          <span v-if="r.line" :class="lbad(r.line) ? 'wg-bad' : 'wg-ok'" style="margin-left:auto">{{ lbad(r.line) ? '≠ diff' : '✔ match' }} · {{ r.line.primary.lane }} {{ r.line.primary.ms }}ms vs {{ r.line.shadow.lane }} {{ r.line.shadow.ms }}ms</span>
          <span v-else class="wg-dim" style="margin-left:auto">{{ r.note || 'waiting for the shadow line…' }}</span>
        </button>
      </div>
      <CodeOut v-if="lview && lview.line" lang="json" :code="JSON.stringify(lview.line, null, 2)" />
      <CodeOut lang="shell" code="curl -si localhost:8080/api/v2/products | grep -iE 'x-laneshift-(lane|request-id)'
php artisan laneshift:shadow:report" />
    </template>
    <template v-else>
    <Presets v-model="pick" :items="presets" label="diverge" @pick="preset" />
    <div class="wg-row">
      <label class="wg-check"><input v-model="div.extra" type="checkbox" /> extra field</label>
      <label class="wg-check"><input v-model="div.status" type="checkbox" /> status 500</label>
      <label class="wg-check"><input v-model="div.slow" type="checkbox" /> slow lane (4×)</label>
      <label class="wg-check"><span class="wg-label">sample</span><input v-model.number="sample" class="wg-range" type="range" min="0" max="1" step="0.05" aria-label="Sample rate" /><b>{{ sample }}</b></label>
    </div>
    <div class="wg-flow stack">
      <LaneBox lane="proxy" title="proxy" sub="answers from the lane" on />
      <PacketLine :lane="lastLane as any" on :fire="fire" />
      <LaneBox lane="rust" title="rust" sub="primary, user sees this" :on="lastLane === 'rust'" />
      <PacketLine lane="php" :fire="shadowed.length ? fire : 0" dash label="replay" />
      <LaneBox lane="php" title="php" sub="shadow, user never sees it" :on="false" />
    </div>
    <div class="wg-row">
      <button class="wg-btn primary" type="button" @click="sendOne()">send request</button>
      <button class="wg-btn" type="button" :aria-pressed="stream" @click="toggleStream">{{ stream ? '■ stop stream' : '▶ stream' }}</button>
      <span class="wg-hint">GET and HEAD on a shadow:true route only, sampled with rand &lt; sample. Click a row to diff.</span>
    </div>
    <Takeaway :text="lfail ? liveTake : simTake" />
    <div class="wg-log" role="log" aria-label="Request stream">
      <p v-if="!rows.length" class="wg-dim">no requests yet</p>
      <button v-for="r in rows" :key="r.id" type="button" class="wg-btn ghost" style="display:flex;width:100%;gap:10px;text-align:left;border:0;border-bottom:1px dashed var(--border);min-height:24px;align-items:baseline" :disabled="!r.line" @click="view = view === r ? null : r">
        <span class="wg-dim">#{{ r.id }}</span><span>{{ r.method }} {{ r.path }}</span>
        <span v-if="r.line" :class="bad(r) ? 'wg-bad' : 'wg-ok'" style="margin-left:auto">{{ bad(r) ? '≠ ' + [!r.line.status_match && 'status', !r.line.body_match && 'body'].filter(Boolean).join('+') : '✔ match' }} · {{ r.line.primary.ms }}ms vs {{ r.line.shadow.ms }}ms</span>
        <span v-else class="wg-dim" style="margin-left:auto">{{ r.why }}</span>
      </button>
    </div>
    <div v-if="view && view.line" class="wg-two" aria-label="Diff viewer">
      <div class="wg-box" data-lane="rust"><b>primary · rust · {{ view.line.primary.status }} · {{ view.line.primary.ms }}ms</b><code style="overflow-wrap:anywhere"><Hl :text="view.pBody || '(empty)'" /></code></div>
      <div class="wg-box" data-lane="php"><b>shadow · php · {{ view.line.shadow.status }} · {{ view.line.shadow.ms }}ms</b><code style="overflow-wrap:anywhere"><Hl :text="view.sBody || '(empty)'" /></code></div>
      <p class="wg-hint" style="grid-column:1/-1;margin:0">Bodies shown after normalization (JSON keys sorted), exactly what is compared. Latency delta {{ view.line.latency_delta_ms }}ms (primary − shadow).</p>
    </div>
    <CodeOut :tabs="[{ id: 'r', label: 'laneshift:shadow:report', code: report }, { id: 'j', label: 'shadow.jsonl', code: jsonl || '(no sampled requests yet)' }, { id: 'c', label: 'config', code: cfg }]" copy-label="copy" />
    </template>
  </WidgetFrame>
</template>

<style scoped>
:deep(.wg-code-bar), :deep(.wg-code-bar [role="tablist"]) { flex-wrap: wrap; }
</style>
