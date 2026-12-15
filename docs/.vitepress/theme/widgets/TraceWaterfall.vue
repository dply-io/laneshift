<script setup lang="ts">
// W3C traceparent handling: join valid inbound (same trace id + flags, new span id), else mint; request id kept if valid uuid.
import { computed, reactive, ref } from 'vue'
import { copy, randHex, uuid, pretty } from './kit/util'
import { useLive } from './kit/live'

// live mode: a real request with your traceparent / request id through the proxy to a lane's trace endpoint; the spans shown are the ones the stack minted.
const { st, call } = useLive()
const isLive = computed(() => st.value.mode === 'live')
const lfail = ref('')
const lLane = ref<'rust' | 'go' | 'php'>('rust')
const lRes = ref<{ lane: string; ms: number; status: number; h: Record<string, string>; body: any; sent: string } | null>(null)
const LPATH = { rust: '/lane/rust/trace', go: '/lane/go/trace', php: '/lane/php/ping' }
async function lSend() {
  const headers: Record<string, string> = {}
  if (inbound.value.trim()) headers.traceparent = inbound.value.trim()
  if (inboundRid.value.trim()) headers['X-Laneshift-Request-Id'] = inboundRid.value.trim()
  lfail.value = ''
  const h = await call(LPATH[lLane.value], { headers })
  if (!h) lfail.value = (st.value.why || 'no answer').replace(/^request failed: /, '')
  if (h) lRes.value = { lane: h.lane, ms: h.ms, status: h.status, h: h.headers, body: h.json || {}, sent: inbound.value.trim() }
}
const lChain = computed(() => {
  const r = lRes.value; if (!r) return []
  const tp = (v?: string) => parseTp(v || '')
  const out = tp(r.h.traceparent) || tp(r.body.traceparent_out) || tp(r.body.traceparent)
  const seen = tp(r.body.received?.traceparent) || tp(r.body.incoming_traceparent)
  const inb = tp(r.sent)
  const rows: { who: string; lane: string; span: string; parent: string }[] = []
  if (inb) rows.push({ who: 'your inbound traceparent', lane: 'none', span: inb.parent, parent: '' })
  if (seen) rows.push({ who: 'proxy span (what the lane received)', lane: 'proxy', span: seen.parent, parent: inb?.parent || '(root, minted)' })
  if (out) rows.push({ who: `${r.lane} span (response traceparent)`, lane: r.lane, span: out.parent, parent: seen?.parent || r.body.parent_span_id || '' })
  return rows
})

const liveTake = computed(() => {
  if (lfail.value) return `The request failed: ${lfail.value}.`
  const r = lRes.value; if (!r) return ''
  const id = r.h['x-laneshift-trace-id']
  if (!id) return `${r.lane} answered ${r.status} in ${r.ms}ms, but no trace id came back in the headers.`
  const joinedIt = r.sent && r.sent.includes(id)
  return `${r.lane} answered ${r.status} in ${r.ms}ms. ` + (joinedIt ? `The trace id ${id.slice(0, 8)}… is the one you sent, so the proxy joined your trace.` : r.sent ? `The trace id ${id.slice(0, 8)}… is not the one you sent, so your header was not usable and the proxy started a new trace.` : `You sent no trace id, so the proxy started a new trace (${id.slice(0, 8)}…).`)
})
const TP = /^([0-9a-f]{2})-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$/
const parseTp = (s: string) => { const m = TP.exec(s.trim()); if (!m || m[1] === 'ff' || /^0+$/.test(m[2]) || /^0+$/.test(m[3])) return null; return { trace: m[2], parent: m[3], flags: m[4] } }
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const scenario = ref('single'), inbound = ref(''), inboundRid = ref(''), sampled = ref(true)
const lat = reactive({ proxy: 4, php: 40, rust: 12, go: 20 }), seed = ref<string[]>([]), preset = ref(''), announce = ref(''), copied = ref('')
const fresh = () => { seed.value = Array.from({ length: 6 }, () => randHex(8)).concat([randHex(16), uuid()]) }
// fixed first ids, so the server HTML and the first client render agree
seed.value = ['32b4a4ef4c8cda29', '2d6fef724d23c2d9', '9f1c07be5a3d4e81', 'c5851d2e7b4211a8', '8a13829266c0679b', '41e6d0a97bf3c5d2', '4bf92f3577b34da6a3ce929d0e0e4736', '5e0a2c9e-7d41-4f6b-9c3a-1b8e2f74d650']
const scenarios = [
  { id: 'single', label: 'single lane (rust)', hint: '' }, { id: 'chain', label: 'rust calls go', hint: '' },
  { id: 'shadow', label: 'shadow to php', hint: '' }, { id: 'malformed', label: 'malformed traceparent', hint: '' },
]
function use(p: any) { scenario.value = p.id; preset.value = p.id; inbound.value = p.id === 'malformed' ? '00-xyz-123-01' : ''; fresh(); announce.value = `scenario ${p.label}` }
const joined = computed(() => parseTp(inbound.value))
const trace = computed(() => joined.value?.trace ?? seed.value[6].slice(0, 32))
const flags = computed(() => joined.value ? joined.value.flags : sampled.value ? '01' : '00')
const isSampled = computed(() => (parseInt(flags.value, 16) & 1) === 1)
const rid = computed(() => (UUID.test(inboundRid.value.trim()) ? inboundRid.value.trim() : seed.value[7]))
const tp = (span: string) => `00-${trace.value}-${span}-${flags.value}`

type Span = { name: string; svc: string; lane: string; id: string; parent: string; start: number; dur: number; kind: number; depth: number }
const spans = computed<Span[]>(() => {
  const s = seed.value, L = lat, out: Span[] = []
  const lane = scenario.value === 'chain' || scenario.value !== 'shadow' ? 'rust' : 'rust'
  const rustWork = L.rust + (scenario.value === 'chain' ? L.go + 4 : 0)
  const total = L.proxy + rustWork + 2
  const pId = s[0], parent0 = joined.value?.parent ?? ''
  out.push({ name: 'proxy GET /search', svc: 'laneshift-proxy', lane: 'proxy', id: pId, parent: parent0, start: 0, dur: total, kind: 2, depth: 0 })
  out.push({ name: `${lane} GET /search`, svc: lane, lane, id: s[1], parent: pId, start: L.proxy / 2, dur: rustWork, kind: 2, depth: 1 })
  if (scenario.value === 'chain') {
    out.push({ name: 'rust → go GET /export', svc: 'rust', lane: 'rust', id: s[2], parent: s[1], start: L.proxy / 2 + L.rust / 2, dur: L.go + 4, kind: 3, depth: 2 })
    out.push({ name: 'go GET /export', svc: 'go', lane: 'go', id: s[3], parent: s[2], start: L.proxy / 2 + L.rust / 2 + 2, dur: L.go, kind: 2, depth: 3 })
  }
  if (scenario.value === 'shadow') {
    out.push({ name: 'shadow php GET /search', svc: 'php', lane: 'php', id: s[4], parent: pId, start: L.proxy / 2 + rustWork, dur: L.php, kind: 2, depth: 1 })
    out[0].dur = Math.max(total, L.proxy / 2 + rustWork + L.php)
  }
  return out
})
const T = computed(() => Math.max(...spans.value.map((x) => x.start + x.dur)))
const logs = computed(() => spans.value.map((x) => JSON.stringify({ time: new Date(0).toISOString().slice(0, 19) + 'Z', level: 'info', msg: `${x.kind === 3 ? 'client call' : 'request'} ${x.name}`, lane: x.lane, request_id: rid.value, trace_id: trace.value, span_id: x.id })))
const otlp = computed(() => {
  const base = 1_700_000_000_000n * 1_000_000n, by: Record<string, any[]> = {}
  spans.value.forEach((x) => (by[x.svc] ||= []).push({ traceId: trace.value, spanId: x.id, parentSpanId: x.parent, name: x.name, kind: x.kind, startTimeUnixNano: String(base + BigInt(Math.round(x.start * 1e6))), endTimeUnixNano: String(base + BigInt(Math.round((x.start + x.dur) * 1e6))) }))
  return { resourceSpans: Object.entries(by).map(([svc, spans]) => ({ resource: { attributes: [{ key: 'service.name', value: { stringValue: svc } }] }, scopeSpans: [{ spans }] })) }
})
const otlpText = computed(() => (isSampled.value ? pretty(otlp.value) : '// flags bit 0 clear: unsampled spans are not exported ')) 
const status = computed(() => !inbound.value.trim() ? 'no inbound traceparent: proxy mints a trace' : joined.value ? 'valid inbound: joined (same trace id and flags, new span id)' : 'malformed / ff / all-zero: treated as absent, a new trace is minted')
const simTake = computed(() => {
  if (!preset.value && !inbound.value.trim() && !inboundRid.value.trim()) return ''
  const total = `The request touched ${spans.value.length} span${spans.value.length > 1 ? 's' : ''} and took ${T.value.toFixed(0)}ms in total`
  const t = !inbound.value.trim() ? 'No trace id came in, so the proxy made a new one.' : joined.value ? `Your trace id ${trace.value.slice(0, 8)}… was valid, so every span joined it.` : 'The traceparent you typed is not valid, so it was ignored and a new trace was made.'
  const rq = inboundRid.value.trim() ? (UUID.test(inboundRid.value.trim()) ? ' Your request id was kept.' : ' Your request id is not a valid uuid, so a new one was made.') : ''
  return `${t}${rq} ${total}.`
})
const reset = () => { scenario.value = 'single'; inbound.value = ''; inboundRid.value = ''; sampled.value = true; Object.assign(lat, { proxy: 4, php: 40, rust: 12, go: 20 }); preset.value = ''; fresh() }
async function cp(t: string, w: string) { await copy(t); copied.value = w; setTimeout(() => (copied.value = ''), 1500) }
const hdrs = computed(() => `X-Laneshift-Request-Id: ${rid.value}\ntraceparent: ${tp(spans.value[1]?.id ?? '')}\nX-Laneshift-Trace-Id: ${trace.value}\nX-Laneshift-Lane: rust`)
</script>

<template>
  <WidgetFrame title="Follow one request across the lanes" goal="Send or type a trace id and see how the proxy and each lane join it, span by span, with how long each took." :announce="announce || status" :live="st" @reset="reset(); lRes = null; lfail = ''">
    <template v-if="isLive">
      <div class="wg-two">
        <div><label class="wg-label" for="tl-tp">inbound traceparent</label><input id="tl-tp" v-model="inbound" class="wg-input" style="width:100%" placeholder="00-<32 hex>-<16 hex>-01 (empty = none)" spellcheck="false" /></div>
        <div><label class="wg-label" for="tl-rid">inbound X-Laneshift-Request-Id</label><input id="tl-rid" v-model="inboundRid" class="wg-input" style="width:100%" placeholder="uuid (invalid → the stack mints one)" spellcheck="false" /></div>
      </div>
      <div class="wg-row">
        <button v-for="l in (['rust', 'go', 'php'] as const)" :key="l" type="button" class="wg-btn" :data-lane="l" :aria-pressed="lLane === l" @click="lLane = l">via <LanePill :lane="l" /></button>
        <button type="button" class="wg-btn primary" @click="lSend">send</button>
        <button type="button" class="wg-btn sm" @click="inbound = `00-${randHex(16)}-${randHex(8)}-01`; inboundRid = uuid()">fill a valid pair</button>
        <button type="button" class="wg-btn sm" @click="inbound = '00-xyz-123-01'">malformed</button>
      </div>
      <Takeaway :text="liveTake" />
      <template v-if="lRes">
        <p class="wg-hint" style="margin:0"><LanePill :lane="lRes.lane as any" /> answered {{ lRes.status }} in {{ lRes.ms }}ms. Trace id {{ lRes.h['x-laneshift-trace-id'] }}{{ inbound && lRes.h['x-laneshift-trace-id'] && inbound.includes(lRes.h['x-laneshift-trace-id']) ? ' = yours: joined' : ' was minted by the proxy' }}.</p>
        <dl class="wg-kv"><template v-for="r in lChain" :key="r.span"><dt><LanePill :lane="r.lane as any" /></dt><dd>{{ r.who }}: span <code>{{ r.span }}</code> <span class="wg-dim">parent {{ r.parent || 'none' }}</span></dd></template></dl>
        <CodeOut :tabs="[{ id: 'h', label: 'response headers', code: Object.entries(lRes.h).filter(([k]) => /^(x-laneshift|traceparent|tracestate)/.test(k)).map(([k, v]) => `${k}: ${v}`).join('\n') }, { id: 'j', label: 'lane JSON', code: pretty(lRes.body) }]" />
      </template>
      <p v-else class="wg-hint">press send: the request really goes client → proxy → lane.</p>
    </template>
    <template v-else>
    <Presets v-model="preset" :items="scenarios" label="scenario" @pick="use($event as any)"><button class="wg-btn sm" @click="fresh">new ids</button></Presets>
    <div class="wg-two">
      <div><label class="wg-label" for="tw-tp">inbound traceparent</label><input id="tw-tp" v-model="inbound" class="wg-input" style="width:100%" placeholder="00-<32 hex>-<16 hex>-01 (empty = none)" spellcheck="false" /></div>
      <div><label class="wg-label" for="tw-rid">inbound X-Laneshift-Request-Id</label><input id="tw-rid" v-model="inboundRid" class="wg-input" style="width:100%" placeholder="uuid (invalid → minted)" spellcheck="false" /></div>
    </div>
    <Takeaway :text="lfail ? liveTake : simTake" />
    <div class="wg-hint" :class="inbound && !joined ? 'wg-warn' : ''">{{ status }}</div>
    <div class="wg-row"><label class="wg-check"><input v-model="sampled" type="checkbox" :disabled="!!joined" />sampled (flags 01)</label>
      <label v-for="k in (['proxy', 'php', 'rust', 'go'] as const)" :key="k" class="wg-check" :data-lane="k === 'proxy' ? 'proxy' : k"><LanePill :lane="k" /> {{ lat[k] }}ms <input v-model.number="lat[k]" type="range" min="1" max="120" class="wg-range" :aria-label="`${k} latency`" /></label></div>
    <div role="img" :aria-label="`Waterfall of ${spans.length} spans, total ${T.toFixed(0)} ms`" style="border:1px solid var(--border);background:var(--background);padding:8px 10px;display:grid;gap:4px">
      <div v-for="s in spans" :key="s.id" :data-lane="s.lane" style="display:grid;grid-template-columns:minmax(110px,34%) 1fr;gap:8px;align-items:center;font-size:11px">
        <span :style="{ paddingLeft: s.depth * 10 + 'px' }" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap"><span style="color:var(--c)">●</span> {{ s.name }}</span>
        <div style="position:relative;height:16px;background:color-mix(in srgb,var(--edge) 25%,transparent)"><div :title="`span ${s.id} parent ${s.parent || '-'}`" :style="{ position: 'absolute', left: (s.start / T) * 100 + '%', width: Math.max(1.5, (s.dur / T) * 100) + '%', top: 0, bottom: 0, background: 'color-mix(in srgb,var(--c) 55%,transparent)', borderLeft: '2px solid var(--c)', transition: 'all .3s' }"><span style="padding:0 4px;white-space:nowrap">{{ s.dur.toFixed(0) }}ms</span></div></div>
      </div>
      <div class="wg-hint">total {{ T.toFixed(0) }}ms · {{ spans.length }} spans · {{ isSampled ? 'sampled' : 'unsampled, not exported' }}</div>
    </div>
    <dl class="wg-kv"><template v-for="s in spans" :key="s.id"><dt><LanePill :lane="(s.lane as any)" /></dt><dd><code>{{ tp(s.id) }}</code> <span class="wg-dim">parent {{ s.parent || 'none (root)' }}</span></dd></template></dl>
    <CodeOut :tabs="[{ id: 'h', label: 'response headers', code: hdrs }, { id: 'l', label: 'json logs', code: logs.join('\n') }, { id: 'o', label: 'OTLP JSON', code: otlpText }]" />
    </template>
  </WidgetFrame>
</template>
