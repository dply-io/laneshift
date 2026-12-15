<script setup lang="ts">
// SSE flush-per-write + idle timeout, and the WebSocket upgrade tunnel, as proxy/stream.go does them.
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { b64, hex } from './lib/hash'
import { describeFrame, encodeFrame, OPCODES, tunnelDecision, wsAccept, wsKey, type LaneAnswer, type Step } from './lib/stream'

import { probe, stackBase, useLive } from './kit/live'

// ---- live: real SSE (a fetch stream, so response headers are readable) and a real WebSocket, both through the proxy
const lv = useLive()
const isLive = computed(() => lv.st.value.mode !== 'simulated')
type LEv = { dt: number; text: string }
const lsse = reactive({ open: false, status: 0, headers: [] as [string, string][], lane: '', ev: [] as LEv[], err: '', total: 0 })
const lws = reactive({ open: false, err: '', lane: '', msgs: [] as { dir: string; text: string }[], hs: '' })
const lmsg = ref('hello lane')
let ctl: AbortController | undefined, sock: WebSocket | undefined
async function liveSse() {
  if (lsse.open) { ctl?.abort(); return }
  if (!(await probe())) { lv.st.value = { ...lv.st.value, mode: 'simulated', why: 'stack offline' }; return }
  ctl = new AbortController(); Object.assign(lsse, { open: true, status: 0, headers: [], lane: '', ev: [], err: '', total: 0 })
  const path = `/lane/${lane.value}/sse?count=8&interval=600`, t0 = performance.now()
  try {
    const r = await fetch(stackBase() + path, { headers: { Accept: 'text/event-stream' }, signal: ctl.signal })
    const hs = ['content-type', 'cache-control', 'x-accel-buffering', 'transfer-encoding', 'x-laneshift-lane', 'x-laneshift-request-id']
    lsse.status = r.status; lsse.lane = r.headers.get('x-laneshift-lane') || '?'
    lsse.headers = hs.filter((h) => r.headers.has(h)).map((h) => [h, r.headers.get(h)!])
    lv.st.value = { mode: 'live', lane: lsse.lane, status: r.status, ms: Math.round(performance.now() - t0), url: 'GET ' + path, base: stackBase(), why: '' }
    const rd = r.body!.getReader(), dec = new TextDecoder(); let buf = '', last = performance.now()
    for (;;) {
      const { done, value } = await rd.read(); if (done) break
      const now = performance.now(); buf += dec.decode(value, { stream: true })
      let i: number
      while ((i = buf.indexOf('\n\n')) >= 0) { const chunk = buf.slice(0, i); buf = buf.slice(i + 2); lsse.ev.push({ dt: Math.round(now - last), text: chunk.replace(/\n/g, '  ') }); last = now; lsse.total = Math.round(now - t0) }
    }
  } catch (e: any) { if (e?.name !== 'AbortError') lsse.err = String(e?.message || e) }
  lsse.open = false
}
function liveWs() {
  if (sock && sock.readyState <= 1) { sock.close(); return }
  const base = (stackBase() || location.origin).replace(/^http/, 'ws'), path = `/lane/${lane.value}/ws`
  Object.assign(lws, { open: false, err: '', lane: '', msgs: [], hs: `GET ${path}  Upgrade: websocket` })
  sock = new WebSocket(base + path)
  sock.onopen = () => { lws.open = true; lws.hs += ' → 101 Switching Protocols (tunnelled by the proxy)' }
  sock.onmessage = (m) => { let t = String(m.data); try { const j = JSON.parse(t); if (j.lane) lws.lane = j.lane } catch { /* text */ } lws.msgs.push({ dir: '←', text: t }); lv.st.value = { ...lv.st.value, mode: 'live', lane: lws.lane || lane.value, status: 101, url: 'WS ' + path, base: stackBase() } }
  sock.onerror = () => { lws.err = `handshake failed: ${lane.value} has no WebSocket endpoint behind ${path} (the browser hides the HTTP status)` }
  sock.onclose = () => { lws.open = false }
}
function liveSend() { if (sock?.readyState === 1) { sock.send(lmsg.value); lws.msgs.push({ dir: '→', text: lmsg.value }) } }
onBeforeUnmount(() => { ctl?.abort(); sock?.close() })
const mode = ref<'sse' | 'ws'>('sse')
const lane = ref<'rust' | 'go' | 'php'>('rust')
const modes = [{ id: 'sse', label: 'SSE stream' }, { id: 'ws', label: 'WebSocket upgrade' }]
const lanesOpt = [{ id: 'rust', label: 'rust' }, { id: 'go', label: 'go' }, { id: 'php', label: 'php' }]
const reduced = typeof matchMedia !== 'undefined' && matchMedia('(prefers-reduced-motion: reduce)').matches
const announce = ref('')

/* ---------------------------------------------------------------- SSE */
const idleLimit = ref(8)            // scaled: the real default is 5 minutes
const rate = ref(1.5)               // lane writes per second
const silent = ref(false)           // lane stops writing (hung handler)
const heartbeat = ref(false)        // lane writes `: ping` every 3 s
const buffering = ref(false)        // comparison: a proxy that buffers the body
const running = ref(false)
const shadowOn = ref(true)
type Ev = { t: number; kind: 'event' | 'comment' | 'flush' | 'close' | 'open' | 'held'; text: string }
const log = reactive<Ev[]>([])
const sse = reactive({ t: 0, sent: 0, lastByte: 0, bytes: 0, id: 0, closed: false, reconnects: 0, heldBytes: 0 })
const fireLane = ref(0), fireClient = ref(0)
let timer: number | undefined, nextWrite = 0, nextBeat = 0, reconnectAt = -1
const idleFrac = computed(() => (running.value && !sse.closed ? Math.min(1, (sse.t - sse.lastByte) / idleLimit.value) : 0))
const clock = (t: number) => t.toFixed(1) + 's'
function push(kind: Ev['kind'], text: string) { log.push({ t: sse.t, kind, text }); if (log.length > 60) log.shift(); nextTick(() => { const el = document.getElementById('sp-log'); if (el) el.scrollTop = el.scrollHeight }) }
function open(resume = false) {
  sse.closed = false; sse.lastByte = sse.t; nextWrite = sse.t + 0.2; nextBeat = sse.t + 3
  push('open', resume ? `GET /stream  Last-Event-ID: ${sse.id}  (EventSource reconnect)` : 'GET /stream  Accept: text/event-stream')
  push('open', `← 200  Content-Type: text/event-stream · X-Accel-Buffering: no · X-Laneshift-Lane: ${lane.value}`)
}
function tick() {
  sse.t += 0.1
  if (sse.closed) { if (reconnectAt >= 0 && sse.t >= reconnectAt) { reconnectAt = -1; sse.reconnects++; open(true) } return }
  if (!silent.value && sse.t >= nextWrite) {
    nextWrite = sse.t + 1 / rate.value; sse.id++; sse.sent++
    const line = `id: ${sse.id}\ndata: {"tick":${sse.id}}\n\n`
    sse.lastByte = sse.t; fireLane.value++
    if (buffering.value) { sse.heldBytes += line.length; push('held', `write #${sse.id} (${line.length} B) held in proxy buffer`) }
    else { sse.bytes += line.length; fireClient.value++; push('event', `id: ${sse.id}   data: {"tick":${sse.id}}`); push('flush', `flush → ${line.length} B to client`) }
  }
  if (heartbeat.value && sse.t >= nextBeat) { nextBeat = sse.t + 3; sse.lastByte = sse.t; fireLane.value++; if (!buffering.value) { sse.bytes += 7; fireClient.value++; push('comment', ': ping  (keeps the stream from idling out)') } }
  if (sse.t - sse.lastByte >= idleLimit.value) {
    sse.closed = true; push('close', `no bytes for ${idleLimit.value}s (real default 5m) → proxy ends the body with a clean EOF; EventSource reconnects`); announce.value = 'stream idle timeout: proxy closed the stream cleanly'
    reconnectAt = sse.t + 1.5
  }
}
function start() { stop(); Object.assign(sse, { t: 0, sent: 0, lastByte: 0, bytes: 0, id: 0, closed: false, reconnects: 0, heldBytes: 0 }); log.length = 0; reconnectAt = -1; running.value = true; open(); timer = window.setInterval(tick, reduced ? 100 : 100); announce.value = 'stream started' }
function stop() { clearInterval(timer); running.value = false }
onBeforeUnmount(() => { stop(); clearTimeout(wsTimer) })
watch(buffering, (b) => { if (!b && sse.heldBytes) { push('flush', `buffer released: ${sse.heldBytes} B arrive at once`); sse.bytes += sse.heldBytes; sse.heldBytes = 0; fireClient.value++ } })

/* ---------------------------------------------------------------- WebSocket */
const upKind = ref<'websocket' | 'h2c' | 'none'>('websocket')
const body = ref(false)
const laneAns = ref<LaneAnswer>('ok')
const key = ref(wsKey())
const wsSteps = ref<Step[]>([])
const wsStatus = ref(0), wsOpen = ref(false), accept = ref('')
const wsShown = ref(0)
const msg = ref('hello lane')
type Fr = { dir: 'c→l' | 'l→c'; hex: string; info: string }
const frames = reactive<Fr[]>([])
const wsFire = ref(0), wsRev = ref(0)
let wsTimer: number | undefined
const mask = () => globalThis.crypto.getRandomValues(new Uint8Array(4))
const reqHeaders = computed(() => [
  'GET /ws HTTP/1.1', 'Host: app.test',
  ...(upKind.value === 'none' ? [] : [`Upgrade: ${upKind.value}`, 'Connection: Upgrade']),
  ...(upKind.value === 'websocket' ? [`Sec-WebSocket-Key: ${key.value}`, 'Sec-WebSocket-Version: 13'] : []),
  ...(body.value ? ['Content-Length: 5'] : []),
].join('\n'))
async function connect() {
  clearTimeout(wsTimer); wsOpen.value = false; frames.length = 0; accept.value = ''
  const d = tunnelDecision({ upgrade: upKind.value === 'none' ? [] : [upKind.value], connectionHasUpgrade: upKind.value !== 'none', bodyBytes: body.value ? 5 : 0 }, laneAns.value)
  wsSteps.value = d.steps; wsStatus.value = d.status; wsShown.value = 0
  if (d.established) accept.value = await wsAccept(key.value)
  const reveal = () => { if (wsShown.value < d.steps.length) { wsShown.value++; wsFire.value++; wsTimer = window.setTimeout(reveal, reduced ? 0 : 420) } else { wsOpen.value = d.established; announce.value = d.established ? 'websocket established, 101 Switching Protocols' : `handshake ended with status ${d.status}` } }
  reveal()
}
function send(text = msg.value, opcode = 1) {
  if (!wsOpen.value) return
  const p = new TextEncoder().encode(text), m = mask()
  const cf = encodeFrame(opcode, p, m)
  frames.push({ dir: 'c→l', hex: hex(cf), info: `${OPCODES[opcode]} · ${p.length} B · masked ${hex(m)}` })
  wsFire.value++
  const reply = opcode === 8 ? p : p
  const sf = encodeFrame(opcode, reply, null)
  window.setTimeout(() => { frames.push({ dir: 'l→c', hex: hex(sf), info: `${OPCODES[opcode]} · ${reply.length} B · unmasked${opcode === 1 ? ' (echo)' : ''}` }); wsRev.value++; if (opcode === 8) { wsOpen.value = false; announce.value = 'websocket closed' } }, reduced ? 0 : 350)
  const el = document.getElementById('sp-frames'); nextTick(() => el && (el.scrollTop = el.scrollHeight))
}
const decoded = computed(() => { const f = frames.find((x) => x.dir === 'c→l'); if (!f) return ''; const raw = new Uint8Array((f.hex.match(/../g) || []).map((h) => parseInt(h, 16))); const d = describeFrame(raw); return `FIN=${+d.fin} opcode=${d.opcode} (${OPCODES[d.opcode]}) MASK=${+d.masked} len=${d.length} → "${new TextDecoder().decode(d.payload)}"` })

const wsPresets = [
  { id: 'ok', label: 'happy path' }, { id: 'h2c', label: 'Upgrade: h2c' }, { id: 'body', label: 'upgrade with body' },
  { id: 'refuse', label: 'lane says 401' }, { id: 'slow', label: 'lane hangs' }, { id: 'down', label: 'lane down' },
]
const wsPreset = ref('')
function wsPick(id: string) {
  upKind.value = id === 'h2c' ? 'h2c' : 'websocket'; body.value = id === 'body'
  laneAns.value = ({ refuse: 'refuse-401', slow: 'slow', down: 'down' } as Record<string, LaneAnswer>)[id] ?? 'ok'
  key.value = wsKey(); wsPreset.value = id; connect()
}
const ssePresets = [
  { id: 'live', label: 'healthy stream' }, { id: 'hang', label: 'lane goes silent' }, { id: 'beat', label: 'silent + heartbeat' }, { id: 'buf', label: 'buffering proxy' },
]
const ssePreset = ref('')
function ssePick(id: string) {
  ssePreset.value = id; silent.value = id === 'hang' || id === 'beat'; heartbeat.value = id === 'beat'; buffering.value = id === 'buf'; rate.value = 1.5; idleLimit.value = 8
  start()
  if (id === 'hang' || id === 'beat') window.setTimeout(() => { silent.value = true }, 0)
}
function reset() { stop(); log.length = 0; Object.assign(sse, { t: 0, sent: 0, lastByte: 0, bytes: 0, id: 0, closed: false, reconnects: 0, heldBytes: 0 }); silent.value = false; heartbeat.value = false; buffering.value = false; rate.value = 1.5; idleLimit.value = 8; ssePreset.value = ''
  clearTimeout(wsTimer); wsSteps.value = []; wsShown.value = 0; wsOpen.value = false; frames.length = 0; upKind.value = 'websocket'; body.value = false; laneAns.value = 'ok'; wsPreset.value = ''; key.value = wsKey(); wsStatus.value = 0 }

const codeTab = ref('curl')
const tabs = computed(() => [
  { id: 'curl', label: 'curl', code: mode.value === 'sse' ? `# -N turns off curl's own buffering\ncurl -N -H 'Accept: text/event-stream' https://app.test/stream\n` : `curl -i -N https://app.test/ws \\\n  -H 'Connection: Upgrade' -H 'Upgrade: websocket' \\\n  -H 'Sec-WebSocket-Key: ${key.value}' -H 'Sec-WebSocket-Version: 13'\n` },
  { id: 'go', label: 'go', lane: 'go', code: `// lane: flush every write, the proxy relays it immediately\nfunc stream(w http.ResponseWriter, r *http.Request) {\n\tw.Header().Set("Content-Type", "text/event-stream")\n\tfl := w.(http.Flusher)\n\tfor i := 1; ; i++ {\n\t\tfmt.Fprintf(w, "id: %d\\ndata: {\\"tick\\":%d}\\n\\n", i, i)\n\t\tfl.Flush()\n\t\tselect { case <-r.Context().Done(): return; case <-time.After(time.Second): }\n\t}\n}\n` },
  { id: 'rust', label: 'rust', lane: 'rust', code: `// lane: write + flush per event (std only)\nuse std::{io::Write, net::TcpStream, thread, time::Duration};\nfn stream(mut s: TcpStream) -> std::io::Result<()> {\n    s.write_all(b"HTTP/1.1 200 OK\\r\\nContent-Type: text/event-stream\\r\\nCache-Control: no-cache\\r\\nTransfer-Encoding: chunked\\r\\n\\r\\n")?;\n    for i in 1.. {\n        let ev = format!("id: {i}\\ndata: {{\\"tick\\":{i}}}\\n\\n");\n        write!(s, "{:x}\\r\\n{}\\r\\n", ev.len(), ev)?;\n        s.flush()?; // the proxy flushes per write too\n        thread::sleep(Duration::from_secs(1));\n    }\n    Ok(())\n}\n` },
  { id: 'php', label: 'php', lane: 'php', code: `// routes/web.php\nRoute::get('/stream', fn () => response()->stream(function () {\n    foreach (range(1, 60) as $i) {\n        echo "id: $i\\ndata: {\\"tick\\":$i}\\n\\n";\n        ob_flush(); flush();\n        sleep(1);\n    }\n}, 200, ['Content-Type' => 'text/event-stream', 'Cache-Control' => 'no-cache']));\n` },
  { id: 'flags', label: 'proxy flags', lane: 'proxy', code: `laneshift-proxy \\\n  --dial-timeout 5s \\\n  --header-timeout 60s \\\n  --ws-handshake-timeout 10s \\\n  --stream-idle-timeout 5m   # no server read/write timeout: streams may live for hours\n` },
])
const ann = computed(() => announce.value)
const take = computed(() => {
  if (isLive.value) {
    if (mode.value === 'sse') {
      if (lsse.err) return `The request failed: ${lsse.err}.`
      if (lsse.open || !lsse.status) return ''
      if (lsse.status >= 400) return `${lsse.lane} answered ${lsse.status}, so no stream was opened.`
      const n = lsse.ev.length
      if (!n) return `${lsse.lane} answered ${lsse.status} but sent no events.`
      const first = lsse.ev[0].dt, spread = n > 1 && first < lsse.total / 2
      return `${lsse.lane} sent ${n} event${n > 1 ? 's' : ''} over ${lsse.total}ms.` + (spread ? ` The first arrived after ${first}ms, long before the last, so the proxy passed each one on as it was written instead of holding them back.` : '')
    }
    if (lws.err) return `The request failed: ${lws.err}.`
    const out = lws.msgs.filter((m) => m.dir === '→').length, inn = lws.msgs.filter((m) => m.dir === '←').length
    if (lws.open) return `Connected through the proxy to ${lws.lane || lane.value}. You have sent ${out} message${out === 1 ? '' : 's'} and received ${inn}.`
    return inn || out ? `The connection is closed. It carried ${out} message${out === 1 ? '' : 's'} from you and ${inn} back.` : ''
  }
  if (mode.value === 'sse') {
    if (sse.closed) return `No bytes arrived for ${idleLimit.value} seconds, so the proxy ended the stream cleanly (the real limit is 5 minutes). The browser reconnects by itself; reconnects so far: ${sse.reconnects}.`
    if (running.value && buffering.value && sse.heldBytes) return `The buffering proxy is holding ${sse.heldBytes} bytes back, so the browser has received only ${sse.bytes} bytes so far. Untick it to release them.`
    if (running.value && silent.value) return heartbeat.value ? 'The lane has nothing to say but sends a ping every 3 seconds, so the stream never looks idle and stays open.' : `The lane has gone quiet. The idle timer is counting up and will end the stream at ${idleLimit.value} seconds.`
    if (running.value) return 'Each lane write reaches the browser as soon as it is written, with no waiting.'
    return log.length ? `The stream was stopped after ${sse.sent} events.` : ''
  }
  if (!wsSteps.value.length || wsShown.value < wsSteps.value.length) return ''
  if (wsOpen.value || wsStatus.value === 101) return `The handshake was accepted (101 Switching Protocols), so the proxy now passes bytes straight through.${frames.length ? ` Frames sent or received so far: ${frames.length}.` : ' Send a frame to see it pass.'}`
  const f = wsSteps.value.find((x) => !x.ok)
  return `The handshake failed and the client sees ${wsStatus.value}${f ? `. The step that stopped it: ${f.label} (${f.detail})` : ''}.`
})
</script>

<template>
  <WidgetFrame title="Keep a live connection open" goal="Open a stream or a WebSocket and watch messages pass through the proxy as they happen. Then make the lane go quiet or fail and see what the proxy does." :announce="ann" :note="isLive ? '' : 'timers scaled: the 5 min idle timeout is shown as seconds'" :live="lv.st.value" @reset="reset">
    <div class="wg-row">
      <Presets v-model="mode" :items="modes" label="mode" />
      <Presets v-model="lane" :items="lanesOpt" label="lane" />
    </div>
    <Takeaway :text="take" />

    <template v-if="isLive">
      <template v-if="mode === 'sse'">
        <div class="wg-row"><button type="button" class="wg-btn primary" @click="liveSse">{{ lsse.open ? '■ close stream' : '▶ GET /lane/' + lane + '/sse (8 events, 600ms apart)' }}</button><span v-if="lsse.status" class="wg-hint">HTTP {{ lsse.status }} answered by <LanePill :lane="lsse.lane as any" /></span></div>
        <dl v-if="lsse.headers.length" class="wg-kv"><template v-for="[k, v] in lsse.headers" :key="k"><dt>{{ k }}</dt><dd>{{ v }}</dd></template></dl>
        <div class="wg-log" role="log" aria-label="SSE events as they arrived" style="max-height:220px">
          <div v-for="(e, i) in lsse.ev" :key="i"><span class="wg-dim">+{{ e.dt }}ms</span> <Hl :text="e.text" /></div>
          <span v-if="!lsse.ev.length" class="wg-dim">open the stream: each event arrives ~600ms after the last, one flush per write (a buffering proxy would deliver them all at the end, after ~5s).</span>
          <div v-if="lsse.err" class="wg-bad">{{ lsse.err }}</div>
        </div>
        <p v-if="lsse.total" class="wg-hint">{{ lsse.ev.length }} events over {{ lsse.total }}ms, <code>X-Accel-Buffering: no</code> added by the proxy.</p>
      </template>
      <template v-else>
        <div class="wg-row"><button type="button" class="wg-btn primary" @click="liveWs">{{ lws.open ? '■ close' : '▶ new WebSocket(/lane/' + lane + '/ws)' }}</button><input v-model="lmsg" class="wg-input grow" aria-label="message" :disabled="!lws.open" @keyup.enter="liveSend" /><button type="button" class="wg-btn" :disabled="!lws.open" @click="liveSend">send</button><span v-if="lws.lane" class="wg-hint">messages come from <LanePill :lane="lws.lane as any" /></span></div>
        <div class="wg-log" role="log" aria-label="WebSocket messages" style="max-height:220px"><div class="wg-dim">{{ lws.hs }}</div><div v-for="(m, i) in lws.msgs" :key="i"><span class="wg-dim">{{ m.dir }}</span> <Hl :text="m.text" /></div><div v-if="lws.err" class="wg-bad">{{ lws.err }}</div></div>
      </template>
    </template>
    <template v-else>

    <div class="wg-flow stack">
      <LaneBox lane="none" title="browser" :sub="mode === 'sse' ? 'EventSource' : 'new WebSocket()'" on />
      <PacketLine lane="proxy" :on="running || wsOpen" :fire="mode === 'sse' ? fireClient : wsFire" rev :label="mode === 'sse' ? 'flush' : 'frames'" />
      <LaneBox lane="proxy" title="laneshift-proxy" :sub="mode === 'sse' ? (buffering ? 'BUFFERING (comparison)' : 'flush per write') : (wsOpen ? 'tunnel: bytes piped' : 'upgrade gate')" :on="running || wsOpen" />
      <PacketLine :lane="lane" :on="running || wsOpen" :fire="mode === 'sse' ? fireLane : wsRev" rev />
      <LaneBox :lane="lane" :sub="mode === 'sse' ? (silent ? 'hung: writes nothing' : `${rate} writes/s`) : 'echo server'" :on="running || wsOpen" />
    </div>

    <!-- ------------------------------------------------ SSE -->
    <template v-if="mode === 'sse'">
      <Presets v-model="ssePreset" :items="ssePresets" label="try" @pick="ssePick($event.id)" />
      <div class="wg-row" style="gap:10px 22px">
        <button type="button" class="wg-btn primary" @click="running ? stop() : start()">{{ running ? '■ stop' : '▶ open stream' }}</button>
        <label class="wg-check">rate <input v-model.number="rate" class="wg-range" type="range" min="0.5" max="5" step="0.5" aria-label="Lane writes per second" /> {{ rate }}/s</label>
        <label class="wg-check">idle timeout <input v-model.number="idleLimit" class="wg-range" type="range" min="3" max="20" step="1" aria-label="Stream idle timeout in seconds (scaled)" /> {{ idleLimit }}s <span class="wg-dim">(real 5m)</span></label>
      </div>
      <div class="wg-row" style="gap:6px 18px">
        <label class="wg-check"><input v-model="silent" type="checkbox" /> lane goes silent</label>
        <label class="wg-check"><input v-model="heartbeat" type="checkbox" /> lane sends <code>: ping</code> heartbeat</label>
        <label class="wg-check"><input v-model="buffering" type="checkbox" /> buffering proxy (comparison)</label>
        <label class="wg-check"><input v-model="shadowOn" type="checkbox" /> route has <code>shadow: true</code></label>
      </div>
      <div class="sp-idle" role="progressbar" aria-label="Idle time since last byte" :aria-valuenow="Math.round(idleFrac * 100)" aria-valuemin="0" aria-valuemax="100">
        <i :style="{ width: idleFrac * 100 + '%' }" :class="{ hot: idleFrac > 0.7 }" />
        <span>idle {{ running && !sse.closed ? clock(sse.t - sse.lastByte) : '—' }} / {{ idleLimit }}s</span>
      </div>
      <div id="sp-log" class="wg-log sp-log" role="log" aria-label="Events the browser received">
        <div v-if="!log.length" class="wg-dim">press “open stream”. Every lane write is a flush marker; try “lane goes silent” and watch the idle timer.</div>
        <div v-for="(e, i) in log" :key="i" class="sp-ev" :class="e.kind"><span class="wg-dim">{{ clock(e.t) }}</span><span>{{ e.kind === 'flush' ? '↯' : e.kind === 'close' ? '✕' : e.kind === 'held' ? '⏸' : e.kind === 'open' ? '›' : '·' }}</span><span>{{ e.text }}</span></div>
      </div>
      <dl class="wg-kv">
        <dt>client received</dt><dd>{{ sse.bytes }} B in {{ sse.sent - (buffering ? Math.round(sse.heldBytes / 28) : 0) }} events<template v-if="sse.heldBytes"> · <span class="wg-warn">{{ sse.heldBytes }} B stuck in a buffer</span></template></dd>
        <dt>reconnects</dt><dd>{{ sse.reconnects }}</dd>
        <dt>shadowing</dt><dd :class="shadowOn ? 'wg-ok' : 'wg-dim'">{{ shadowOn ? 'skipped for SSE (a stream cannot be replayed to php and diffed)' : 'route is not shadowed' }}</dd>
      </dl>
    </template>

    <!-- ------------------------------------------------ WebSocket -->
    <template v-else>
      <Presets v-model="wsPreset" :items="wsPresets" label="try" @pick="wsPick($event.id)" />
      <div class="wg-two">
        <div>
          <span class="wg-label">client handshake</span>
          <div class="wg-row" style="margin:6px 0">
            <label class="wg-sr" for="sp-up">Upgrade header</label>
            <Select id="sp-up" v-model="upKind"><option value="websocket">Upgrade: websocket</option><option value="h2c">Upgrade: h2c</option><option value="none">no Upgrade</option></Select>
            <label class="wg-check"><input v-model="body" type="checkbox" /> has body</label>
          </div>
          <Hl block class="sp-req" tabindex="0" lang="http" :text="reqHeaders" />
          <div class="wg-row" style="margin-top:6px"><label class="wg-label" for="sp-lane">lane answers</label>
            <Select id="sp-lane" v-model="laneAns"><option value="ok">101 Switching Protocols</option><option value="refuse-401">401 (refuses)</option><option value="wrong-protocol">101 without Upgrade: websocket</option><option value="slow">no answer (hangs)</option><option value="down">connection refused</option></Select>
            <button type="button" class="wg-btn primary" @click="key = wsKey(); connect()">connect</button></div>
        </div>
        <div>
          <span class="wg-label">proxy decision · tunnel()</span>
          <ol class="sp-steps" aria-label="Handshake steps">
            <li v-if="!wsSteps.length" class="wg-dim">press “connect”.</li>
            <li v-for="(s, i) in wsSteps.slice(0, wsShown)" :key="s.id" class="wg-step" :class="s.ok ? 'ok' : 'bad'"><span class="ic">{{ s.ok ? '✓' : '✕' }}</span><span><b>{{ s.label }}</b><br><span class="wg-dim">{{ s.detail }}</span></span></li>
          </ol>
          <p v-if="wsStatus && wsShown === wsSteps.length" class="wg-row" style="margin:6px 0 0">client sees <LanePill :lane="wsStatus === 101 ? 'proxy' : 'none'">{{ wsStatus }}</LanePill><span class="wg-dim">{{ wsStatus === 101 ? 'Switching Protocols' : '' }}</span></p>
        </div>
      </div>
      <dl v-if="accept" class="wg-kv">
        <dt>Sec-WebSocket-Accept</dt><dd><code>{{ accept }}</code> = base64(sha1(<code>{{ key }}</code> + GUID)), computed with WebCrypto</dd>
      </dl>
      <form class="wg-row" @submit.prevent="send()">
        <label class="wg-sr" for="sp-msg">Message</label>
        <input id="sp-msg" v-model="msg" class="wg-input grow" :disabled="!wsOpen" spellcheck="false" autocomplete="off" />
        <button type="submit" class="wg-btn" :disabled="!wsOpen">send text frame</button>
        <button type="button" class="wg-btn" :disabled="!wsOpen" @click="send('', 9)">ping</button>
        <button type="button" class="wg-btn" :disabled="!wsOpen" @click="send('', 8)">close</button>
      </form>
      <div id="sp-frames" class="wg-log sp-log" role="log" aria-label="WebSocket frames">
        <div v-if="!frames.length" class="wg-dim">{{ wsOpen ? 'tunnel is open: send a frame. The proxy pipes the bytes and never parses them.' : 'frames appear once the upgrade succeeds.' }}</div>
        <div v-for="(f, i) in frames" :key="i" class="sp-fr"><span :class="f.dir === 'c→l' ? 'wg-ok' : ''">{{ f.dir }}</span><code>{{ f.hex }}</code><span class="wg-dim">{{ f.info }}</span></div>
      </div>
      <p v-if="decoded" class="wg-hint">RFC 6455 decode of the first frame: {{ decoded }}</p>
    </template>

    <CodeOut v-model="codeTab" :tabs="tabs" copy-label="copy" />
    </template>
  </WidgetFrame>
</template>

<style scoped>
:deep(.wg-code-bar), :deep(.wg-code-bar [role="tablist"]) { flex-wrap: wrap; }
.sp-log { min-height: 120px; max-height: 220px; font-size: 11.5px; }
.sp-ev { display: grid; grid-template-columns: 44px 16px 1fr; gap: 6px; } .sp-ev > span:last-child { overflow-wrap: anywhere; }
.sp-ev.flush { color: var(--signal-ink); } .sp-ev.close { color: var(--destructive); } .sp-ev.held { color: var(--warn); } .sp-ev.comment { color: var(--muted-foreground); } .sp-ev.open { color: var(--muted-foreground); }
.sp-idle { position: relative; height: 18px; background: var(--secondary); border: 1px solid var(--border); overflow: hidden; }
.sp-idle i { position: absolute; inset: 0 auto 0 0; background: color-mix(in srgb, var(--signal) 55%, transparent); transition: width .1s linear; } .sp-idle i.hot { background: color-mix(in srgb, var(--destructive) 70%, transparent); }
.sp-idle span { position: absolute; inset: 0 8px; display: flex; align-items: center; font-size: 10.5px; }
.sp-req { margin: 0; padding: 8px 10px; background: var(--background); border: 1px solid var(--border); font: 11.5px/1.5 var(--font-mono); overflow: auto; white-space: pre; }
.sp-steps { list-style: none; margin: 6px 0 0; padding: 0; min-height: 60px; }
.sp-fr { display: grid; grid-template-columns: 34px minmax(0, 1fr); gap: 2px 8px; padding: 3px 0; border-bottom: 1px dashed var(--border); } .sp-fr code { overflow-wrap: anywhere; } .sp-fr .wg-dim { grid-column: 2; font-size: 10.5px; }
@media (prefers-reduced-motion: reduce) { .sp-idle i { transition: none; } }
</style>
