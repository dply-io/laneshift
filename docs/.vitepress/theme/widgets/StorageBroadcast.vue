<script setup lang="ts">
// S3 SigV4 query presign (Storage::temporary_url) and Pusher/Reverb signing (Broadcast::event / Broadcast::auth).
import { computed, onMounted, ref, watch } from 'vue'
import { md5 } from './lib/hash.ts'
import { channelBare, channelKind, channelPatternMatch, presignS3, pusherAuth, pusherEvent } from './lib/laravel.ts'

import { useLive } from './kit/live'
import { csrf, login, post } from './kit/lanes'

// ---- live: the real lanes sign and send through the proxy
const lv = useLive()
const isLive = computed(() => lv.st.value.mode !== 'simulated')
const lr = ref<{ lane: string; req: string; status: number; ms: number; body: string } | null>(null), who = ref('')
const liveTake = ref(''), touched = ref(false)
const show = (h: any, body?: string, ok?: string) => {
  liveTake.value = !h ? 'The request failed: the stack did not answer.' : h.status >= 400 ? `The request failed: the ${h.lane} lane answered HTTP ${h.status}.` : (ok ?? `The ${h.lane} lane answered HTTP ${h.status}.`)
  if (h) lr.value = { lane: h.lane, req: `${h.method} ${h.url}`, status: h.status, ms: h.ms, body: (body ?? (h.json ? JSON.stringify(h.json, null, 2) : h.text)).slice(0, 1400) }
}
const bare = () => pu.value.channels.split(',')[0].trim() || 'demo-room'
const rustChan = () => 'demo.' + bare().replace(/^(private|presence)-/, '').replace(/[^A-Za-z0-9_-]/g, '-')
const goChan = () => 'demo-' + bare().replace(/^(private|presence)-/, '').replace(/[^A-Za-z0-9._-]/g, '-')
async function liveS3() { show(await lv.call('/lane/rust/s3/presign?path=' + encodeURIComponent(s3.value.key)), undefined, `The rust lane signed a temporary link for “${s3.value.key}”; the link is in the response below.`) }
async function liveUpload() {
  const t = await csrf(lv.call), fd = new FormData(); fd.append('file', new Blob([Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=='), (c) => c.charCodeAt(0))], { type: 'image/png' }), 'widget.png')
  show(await lv.call('/lane/rust/upload', { method: 'POST', body: fd, headers: { 'X-CSRF-TOKEN': t, 'X-Laneshift-Demo': '1' } }), undefined, 'The rust lane stored the 1×1 image you uploaded; the response below describes the stored file.')
}
async function liveList() { show(await lv.call('/lane/rust/uploads?ttl=60'), undefined, 'The rust lane listed the uploads, each with a signed link that works for 60 seconds.') }
async function liveSend(l: 'rust' | 'go') {
  let data: unknown = pu.value.data; try { data = JSON.parse(pu.value.data) } catch { /* string */ }
  const h = l === 'rust' ? await post(lv.call, 'rust', '/broadcast', { channel: rustChan(), event: pu.value.event, message: pu.value.data, socket_id: pu.value.socket || null })
    : await post(lv.call, 'go', '/broadcast/event', { channel: goChan(), event: pu.value.event, data })
  show(h, undefined, `The ${l} lane sent “${pu.value.event}” to the channel ${l === 'rust' ? rustChan() : goChan()}.`)
  const rx = await lv.call(l === 'rust' ? '/lane/rust/broadcast/log' : '/lane/go/broadcast/received')
  if (h && h.status < 400) liveTake.value += rx ? ` Reading the receiver log back answered HTTP ${rx.status}.` : ' The receiver log could not be read back.'
  if (rx && lr.value) lr.value.body += `\n\n# receiver, GET ${rx.url} → ${rx.status} (${rx.lane})\n` + JSON.stringify(rx.json, null, 2).slice(0, 900)
}
async function liveAuthCall(l: 'rust' | 'go') {
  const t = await csrf(lv.call)
  const h = await lv.call(`/lane/${l}/broadcast/auth`, { method: 'POST', form: { channel_name: channel.value, socket_id: socketId.value }, headers: { 'X-CSRF-TOKEN': t, 'X-Laneshift-Demo': '1' } })
  show(h, h && (h.json ? JSON.stringify(h.json, null, 2) : h.text.trim()), `The ${l} lane signed access to the channel ${channel.value} (HTTP ${h?.status}); the signed answer is below.`)
}
async function liveLogin() { const h = await login(lv.call); const me = await lv.call('/lane/rust/session'); who.value = me?.json?.user_id ? `logged in as user ${me.json.user_id}: private-orders.${me.json.user_id} is allowed, other ids get 403` : `login → ${h?.status}`; liveTake.value = h ? (me?.json?.user_id ? `Logged in as demo user ${me.json.user_id}.` : `The request failed: login answered HTTP ${h.status} and no user is signed in.`) : 'The request failed: the stack did not answer.' }

const section = ref<'s3' | 'event' | 'auth'>('s3')
const preset = ref('')
const fire = ref(0)

/* ---- S3 ---- */
const AWS = { bucket: 'examplebucket', key: 'test.txt', region: 'us-east-1', accessKey: 'AKIAIOSFODNN7EXAMPLE', secret: 'wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY', expires: 86400, endpoint: 'https://s3.amazonaws.com', pathStyle: false, date: '2013-05-24T00:00:00Z' }
const s3 = ref({ ...AWS })
const s3res = ref<Awaited<ReturnType<typeof presignS3>> | null>(null), s3err = ref('')
async function runS3() {
  const v = s3.value; const d = new Date(v.date)
  if (isNaN(+d)) { s3err.value = 'date must be ISO 8601, e.g. 2013-05-24T00:00:00Z'; return }
  try { s3err.value = ''; s3res.value = await presignS3({ bucket: v.bucket, key: v.key, region: v.region, accessKey: v.accessKey, secret: v.secret, expires: v.expires, date: d, endpoint: v.endpoint || undefined, pathStyle: v.pathStyle }); fire.value++ } catch (e: any) { s3err.value = String(e.message || e) }
}
const isAwsVector = computed(() => s3res.value?.signature === 'aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404')

/* ---- Pusher event ---- */
const P0 = { appId: '3', key: '278d425bdf160c739803', secret: '7ad3773142a6692b25b8', event: 'order.shipped', channels: 'private-orders.7', data: '{"order_id":7,"status":"shipped"}', ts: 1353088179, socket: '' }
const pu = ref({ ...P0 })
const ev = ref<Awaited<ReturnType<typeof pusherEvent>> | null>(null), body = ref('')
async function runEvent() {
  const v = pu.value
  let data: unknown = v.data; try { data = JSON.parse(v.data) } catch { /* keep string */ }
  const b: any = { name: v.event, data: JSON.stringify(data), channels: v.channels.split(',').map((s) => s.trim()).filter(Boolean) }
  if (v.socket) b.socket_id = v.socket
  body.value = JSON.stringify(b)
  ev.value = await pusherEvent({ appId: v.appId, key: v.key, secret: v.secret, body: body.value, timestamp: Number(v.ts) }); fire.value++
}

/* ---- channel auth ---- */
const channel = ref('private-orders.7'), socketId = ref('1234.5678'), userId = ref('42'), userName = ref('Ada')
const patterns = ref('orders.{id}\nchat.{room}\nusers.{id}')
const allow = ref(true)
const au = ref<any>(null)
const kind = computed(() => channelKind(channel.value))
const matched = computed(() => {
  for (const p of patterns.value.split('\n').map((x) => x.trim()).filter(Boolean)) { const m = channelPatternMatch(p, channel.value); if (m) return { p, params: m } }
  return null
})
async function runAuth() {
  const v = pu.value
  au.value = await pusherAuth({ key: v.key, secret: v.secret, socketId: socketId.value, channel: channel.value, user: { id: userId.value, info: { name: userName.value } } })
  fire.value++
}
const decision = computed(() => {
  if (kind.value === 'public') return { code: 200, msg: 'no auth round trip: public channel' }
  if (!matched.value) return { code: 403, msg: 'no channel callback matches ' + channelBare(channel.value) }
  if (!allow.value) return { code: 403, msg: 'callback for ' + matched.value.p + ' returned false' }
  return { code: 200, msg: 'callback ' + matched.value.p + ' passed' + (matched.value.params.length ? ' (' + matched.value.params.join(', ') + ')' : '') }
})

const presets = computed(() => section.value === 's3'
  ? [{ id: 'aws', label: 'AWS docs vector' }, { id: 'eu', label: 'eu-west-1 virtual host' }, { id: 'minio', label: 'MinIO path-style' }, { id: 'unicode', label: 'key with spaces + unicode' }]
  : section.value === 'event' ? [{ id: 'pusher', label: 'Pusher docs vector' }, { id: 'public', label: 'public channel' }, { id: 'multi', label: 'two channels + socket_id' }]
  : [{ id: 'priv', label: 'private-orders.7' }, { id: 'pres', label: 'presence-chat.lobby' }, { id: 'pub', label: 'public news' }, { id: 'nomatch', label: 'no callback' }])
async function pick(p: { id: string }) {
  preset.value = p.id
  if (p.id === 'aws') s3.value = { ...AWS }
  if (p.id === 'eu') s3.value = { ...AWS, bucket: 'my-app-uploads', key: 'avatars/42.png', region: 'eu-west-1', endpoint: '', expires: 900, date: new Date().toISOString().replace(/\.\d+Z/, 'Z') }
  if (p.id === 'minio') s3.value = { ...AWS, bucket: 'uploads', key: 'report.pdf', region: 'us-east-1', endpoint: 'http://127.0.0.1:9000', pathStyle: true, expires: 600, date: new Date().toISOString().replace(/\.\d+Z/, 'Z') }
  if (p.id === 'unicode') s3.value = { ...AWS, key: 'reports/Q4 résumé (final).pdf', endpoint: '', expires: 3600, date: new Date().toISOString().replace(/\.\d+Z/, 'Z') }
  if (p.id === 'pusher') pu.value = { ...P0 }
  if (p.id === 'public') pu.value = { ...P0, channels: 'news', event: 'headline', data: '{"title":"hi"}' }
  if (p.id === 'multi') pu.value = { ...P0, channels: 'private-orders.7, presence-chat.lobby', socket: '1234.5678' }
  if (p.id === 'priv') { channel.value = 'private-orders.7'; allow.value = true }
  if (p.id === 'pres') { channel.value = 'presence-chat.lobby'; allow.value = true }
  if (p.id === 'pub') channel.value = 'news'
  if (p.id === 'nomatch') channel.value = 'private-secret.area'
}
function reset() { liveTake.value = ''; touched.value = false; s3.value = { ...AWS }; pu.value = { ...P0 }; channel.value = 'private-orders.7'; socketId.value = '1234.5678'; userId.value = '42'; userName.value = 'Ada'; patterns.value = 'orders.{id}\nchat.{room}\nusers.{id}'; allow.value = true; preset.value = '' }
watch(s3, runS3, { deep: true }); watch(pu, () => { runEvent(); runAuth() }, { deep: true })
watch([channel, socketId, userId, userName], runAuth)
onMounted(() => { runS3(); runEvent(); runAuth() })
watch(section, () => (preset.value = ''))

const code = computed(() => {
  if (section.value === 's3') return [
    { id: 'php', label: 'PHP', lane: 'php', code: `Storage::disk('s3')->temporaryUrl('${s3.value.key}', now()->addSeconds(${s3.value.expires}));` },
    { id: 'rust', label: 'Rust', lane: 'rust', code: `let url = Storage::disk("s3")?.temporary_url("${s3.value.key}", Duration::from_secs(${s3.value.expires}))?;` },
    { id: 'go', label: 'Go', lane: 'go', code: `url, err := laneshift.Storage.Disk("s3").TemporaryURL("${s3.value.key}", ${s3.value.expires}*time.Second)` },
  ]
  if (section.value === 'event') return [
    { id: 'php', label: 'PHP', lane: 'php', code: `broadcast(new OrderShipped($order))->toOthers();   // PusherBroadcaster -> POST /apps/${pu.value.appId}/events` },
    { id: 'rust', label: 'Rust', lane: 'rust', code: `Broadcast::event(&[${pu.value.channels.split(',').map((c) => JSON.stringify(c.trim())).join(', ')}], ${JSON.stringify(pu.value.event)}, json!(${pu.value.data}), ${pu.value.socket ? `Some(${JSON.stringify(pu.value.socket)})` : 'None'}).await?;` },
    { id: 'go', label: 'Go', lane: 'go', code: `err := laneshift.Broadcast.Event([]string{${pu.value.channels.split(',').map((c) => JSON.stringify(c.trim())).join(', ')}}, ${JSON.stringify(pu.value.event)}, data, ${pu.value.socket ? JSON.stringify(pu.value.socket) : '""'})` },
  ]
  return [
    { id: 'php', label: 'PHP', lane: 'php', code: `// routes/channels.php\nBroadcast::channel('${(matched.value?.p ?? 'orders.{id}')}', fn ($user, $id) => (int) $user->id === (int) $id);` },
    { id: 'rust', label: 'Rust', lane: 'rust', code: `let resp = Broadcast::auth(${JSON.stringify(channel.value)}, ${JSON.stringify(socketId.value)}, ${kind.value === 'presence' ? `Some(User { id: ${JSON.stringify(userId.value)}, info: json!({"name": ${JSON.stringify(userName.value)}}) })` : 'None'})?;\n// => {"auth": "<key>:<sig>"${kind.value === 'presence' ? ', "channel_data": "..."' : ''}}` },
    { id: 'go', label: 'Go', lane: 'go', code: `resp, err := laneshift.Broadcast.Auth(${JSON.stringify(channel.value)}, ${JSON.stringify(socketId.value)}, ${kind.value === 'presence' ? `&laneshift.User{ID: ${JSON.stringify(userId.value)}, Info: map[string]any{"name": ${JSON.stringify(userName.value)}}}` : 'nil'})` },
  ]
})
watch([section, s3, pu, channel, socketId, userId, userName, patterns, allow], () => { touched.value = true; liveTake.value = '' }, { deep: true, flush: 'sync' })
const take = computed(() => {
  if (liveTake.value) return liveTake.value
  if (!touched.value) return ''
  if (section.value === 's3') return s3err.value ? `The request failed: ${s3err.value}` : s3res.value ? `Built a temporary download link for “${s3.value.key}” on ${s3res.value.host}, valid for ${s3.value.expires}s. Its signature starts ${s3res.value.signature.slice(0, 12)}…${isAwsVector.value ? ' and equals the example AWS publishes, so the maths is right' : ''}.` : ''
  if (section.value === 'event') return ev.value ? `Signed the message “${pu.value.event}” for ${pu.value.channels}. The signature starts ${ev.value.auth_signature.slice(0, 12)}…${ev.value.auth_signature === 'da454824c97ba181a32ccc17a72625ba02771f50b50e1e7430e47a1f3f457e6c' ? " and equals the example Pusher documents" : ''}.` : ''
  return `“${channel.value}” is a ${kind.value} channel: ` + (decision.value.code === 200 ? `a browser would be allowed in and ${kind.value === 'public' ? 'needs no signature' : 'get a signed answer'} (${decision.value.msg}).` : `a browser would be refused with ${decision.value.code} (${decision.value.msg}).`)
})
const tab = ref('php')
const ann = computed(() => section.value === 's3' ? (s3res.value ? 'Presigned URL computed' : '') : section.value === 'event' ? (ev.value ? 'Event signature computed' : '') : `Channel is ${kind.value}, ${decision.value.code}`)
const sec = [['s3', 'S3 presign'], ['event', 'Broadcast::event'], ['auth', 'Broadcast::auth']] as const
const trunc = (h: string) => h.slice(0, 16) + '…'
</script>

<template>
  <WidgetFrame title="Sign a download link or a live message" :goal="section === 's3' ? 'Change the bucket or file name and watch the temporary download link and its signature get rebuilt, step by step.' : section === 'event' ? 'Change the event name or message and watch the signature that proves the message came from the server.' : 'Type a channel name and see whether a browser would be let in, and the signed answer it would get.'" :announce="ann" :live="lv.st.value" @reset="reset">
    <div class="wg-row" role="tablist" aria-label="Section">
      <button v-for="s in sec" :key="s[0]" type="button" role="tab" class="wg-btn" :aria-selected="section === s[0]" :aria-pressed="section === s[0]" @click="section = s[0]">{{ s[1] }}</button>
    </div>
    <Presets :key="section" v-model="preset" :items="presets" label="try" @pick="pick" />

    <div v-if="isLive" class="wg-row" aria-label="real calls">
      <span class="wg-label">real call</span>
      <template v-if="section === 's3'"><button type="button" class="wg-btn primary" @click="liveS3">presign on rust: /s3/presign?path={{ s3.key }}</button><button type="button" class="wg-btn" @click="liveUpload">upload a 1×1 png (rust)</button><button type="button" class="wg-btn" @click="liveList">list uploads + signed urls</button></template>
      <template v-else-if="section === 'event'"><button type="button" class="wg-btn primary" data-lane="rust" @click="liveSend('rust')">Broadcast::event from rust → {{ rustChan() }}</button><button type="button" class="wg-btn" data-lane="go" @click="liveSend('go')">from go → {{ goChan() }}</button></template>
      <template v-else><button type="button" class="wg-btn" @click="liveLogin">log in as demo user</button><button type="button" class="wg-btn primary" data-lane="rust" @click="liveAuthCall('rust')">Broadcast::auth on rust</button><button type="button" class="wg-btn" data-lane="go" @click="liveAuthCall('go')">on go</button><span v-if="who" class="wg-hint">{{ who }}</span></template>
    </div>
    <div v-if="isLive && lr" class="wg-log" style="max-height:none" aria-label="real response"><div><LanePill :lane="lr.lane as any" /> {{ lr.req }} → <b :class="lr.status < 400 ? 'wg-ok' : 'wg-bad'">{{ lr.status }}</b> <span class="wg-dim">{{ lr.ms }}ms · X-Laneshift-Lane: {{ lr.lane }}</span></div><Hl block :text="lr.body" style="margin:4px 0 0;font-size:11px" /></div>
    <p v-if="isLive" class="wg-hint">The buttons above call the real lanes, which sign with the demo's configured keys. Below is the same signature worked step by step for the inputs and example keys in the fields.</p>

    <template v-if="section === 's3'">
      <div class="wg-two">
        <div style="display:grid;gap:6px;align-content:start">
          <label class="wg-label" for="sb-b">bucket</label><input id="sb-b" v-model="s3.bucket" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-k">object key</label><input id="sb-k" v-model="s3.key" class="wg-input" spellcheck="false" />
          <div class="wg-row"><label class="wg-label" for="sb-r">region</label><input id="sb-r" v-model="s3.region" class="wg-input grow" spellcheck="false" /></div>
          <label class="wg-label" for="sb-e">endpoint (blank = AWS regional)</label><input id="sb-e" v-model="s3.endpoint" class="wg-input" spellcheck="false" placeholder="https://s3.amazonaws.com" />
          <label class="wg-check"><input v-model="s3.pathStyle" type="checkbox" /> use_path_style_endpoint</label>
        </div>
        <div style="display:grid;gap:6px;align-content:start">
          <label class="wg-label" for="sb-ak">access key</label><input id="sb-ak" v-model="s3.accessKey" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-sk">secret</label><input id="sb-sk" v-model="s3.secret" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-d">signing date (UTC)</label><input id="sb-d" v-model="s3.date" class="wg-input" spellcheck="false" />
          <div class="wg-row"><label class="wg-label" for="sb-x">expires</label><input id="sb-x" v-model.number="s3.expires" type="range" min="1" max="604800" class="wg-range" /><span>{{ s3.expires }}s</span></div>
        </div>
      </div>
      <p v-if="s3err" class="wg-bad">{{ s3err }}</p>
      <template v-if="s3res">
        <div class="wg-log" style="max-height:none" role="list" aria-label="SigV4 steps">
          <div class="wg-step ok" role="listitem"><span class="ic">1</span><span><b>canonical request</b><Hl block lang="http" :text="s3res.canonicalRequest" style="margin:2px 0 0;white-space:pre-wrap;overflow-wrap:anywhere;font-size:11px" /></span></div>
          <div class="wg-step ok" role="listitem"><span class="ic">2</span><span><b>string to sign</b> <span class="wg-dim">AWS4-HMAC-SHA256 · date · scope · sha256(canonical)</span><Hl block lang="log" :text="s3res.stringToSign" style="margin:2px 0 0;white-space:pre-wrap;overflow-wrap:anywhere;font-size:11px" /></span></div>
          <div class="wg-step ok" role="listitem"><span class="ic">3</span><span><b>signing key</b> <span class="wg-dim">HMAC chain: "AWS4"+secret → date → region → s3 → aws4_request</span><br /><code style="font-size:11px">{{ trunc(s3res.kDate) }} → {{ trunc(s3res.kRegion) }} → {{ trunc(s3res.kService) }} → {{ trunc(s3res.kSigning) }}</code></span></div>
          <div class="wg-step ok" role="listitem"><span class="ic">4</span><span><b>signature</b> <span class="wg-dim">hex(hmac(signing key, string to sign))</span><br /><code class="wg-ok" style="overflow-wrap:anywhere;font-size:11px">{{ s3res.signature }}</code><span v-if="isAwsVector" class="wg-ok"> ✓ equals AWS's published example</span></span></div>
        </div>
        <div class="wg-flow stack"><LaneBox lane="rust" title="lane" sub="temporary_url" on /><PacketLine lane="rust" on :fire="fire" /><LaneBox lane="none" title="S3 / MinIO" :sub="s3res.host" on /></div>
        <div class="wg-code"><div class="wg-code-bar"><span class="wg-file">presigned url</span></div><pre tabindex="0" style="white-space:pre-wrap;overflow-wrap:anywhere;padding:10px 12px"><code><Hl lang="query" :text="s3res.url" /></code></pre></div>
      </template>
    </template>

    <template v-if="section === 'event'">
      <div class="wg-two">
        <div style="display:grid;gap:6px;align-content:start">
          <div class="wg-row"><label class="wg-label" for="sb-ai">app_id</label><input id="sb-ai" v-model="pu.appId" class="wg-input grow" /></div>
          <label class="wg-label" for="sb-pk">key</label><input id="sb-pk" v-model="pu.key" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-ps">secret</label><input id="sb-ps" v-model="pu.secret" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-ts">auth_timestamp</label><input id="sb-ts" v-model.number="pu.ts" type="number" class="wg-input" />
        </div>
        <div style="display:grid;gap:6px;align-content:start">
          <label class="wg-label" for="sb-en">event name</label><input id="sb-en" v-model="pu.event" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-ch">channels (comma separated)</label><input id="sb-ch" v-model="pu.channels" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-da">data (JSON)</label><input id="sb-da" v-model="pu.data" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-so">socket_id (toOthers)</label><input id="sb-so" v-model="pu.socket" class="wg-input" spellcheck="false" placeholder="optional" />
        </div>
      </div>
      <div v-if="ev" class="wg-log" role="list" aria-label="Pusher signing steps">
        <div class="wg-step ok" role="listitem"><span class="ic">1</span><span><b>body</b> <span class="wg-dim">json: name, data (as a string), channels</span><br /><code style="overflow-wrap:anywhere;font-size:11px">{{ body }}</code></span></div>
        <div class="wg-step ok" role="listitem"><span class="ic">2</span><span><b>body_md5</b> <span class="wg-dim">md5(body), {{ body.length }} bytes</span><br /><code class="wg-ok">{{ ev.body_md5 }}</code></span></div>
        <div class="wg-step ok" role="listitem"><span class="ic">3</span><span><b>string to sign</b> <span class="wg-dim">POST \n path \n sorted query</span><Hl block lang="log" :text="ev.stringToSign" style="margin:2px 0 0;white-space:pre-wrap;overflow-wrap:anywhere;font-size:11px" /></span></div>
        <div class="wg-step ok" role="listitem"><span class="ic">4</span><span><b>auth_signature</b> <span class="wg-dim">hmac_sha256(string to sign, secret)</span><br /><code class="wg-ok" style="overflow-wrap:anywhere;font-size:11px">{{ ev.auth_signature }}</code><span v-if="ev.auth_signature === 'da454824c97ba181a32ccc17a72625ba02771f50b50e1e7430e47a1f3f457e6c'" class="wg-ok"> ✓ equals Pusher's documented example</span></span></div>
      </div>
      <div v-if="ev" class="wg-flow stack"><LaneBox lane="go" title="lane" sub="Broadcast::event" on /><PacketLine lane="go" on :fire="fire" label="POST" /><LaneBox lane="none" title="Reverb / Pusher" :sub="ev.url.split('?')[0]" on /></div>
      <div v-if="ev" class="wg-code"><div class="wg-code-bar"><span class="wg-file">POST {{ ev.path }}</span></div><pre tabindex="0" style="white-space:pre-wrap;overflow-wrap:anywhere;padding:10px 12px"><code><Hl lang="query" :text="ev.url" /></code></pre></div>
    </template>

    <template v-if="section === 'auth'">
      <div class="wg-two">
        <div style="display:grid;gap:6px;align-content:start">
          <label class="wg-label" for="sb-cn">channel name</label><input id="sb-cn" v-model="channel" class="wg-input" spellcheck="false" />
          <label class="wg-label" for="sb-si">socket_id (from the client)</label><input id="sb-si" v-model="socketId" class="wg-input" spellcheck="false" />
          <template v-if="kind === 'presence'"><div class="wg-row"><label class="wg-label" for="sb-ui">user id</label><input id="sb-ui" v-model="userId" class="wg-input" style="width:80px" /><label class="wg-label" for="sb-un">name</label><input id="sb-un" v-model="userName" class="wg-input grow" /></div></template>
          <label class="wg-label" for="sb-ks">key / secret (shared with the event panel)</label>
          <div class="wg-row"><input id="sb-ks" v-model="pu.key" class="wg-input grow" spellcheck="false" aria-label="key" /><input v-model="pu.secret" class="wg-input grow" spellcheck="false" aria-label="secret" /></div>
        </div>
        <div style="display:grid;gap:6px;align-content:start">
          <label class="wg-label" for="sb-pt">routes/channels.php patterns</label>
          <CodeEdit id="sb-pt" v-model="patterns" lang="conf" rows="3" />
          <label class="wg-check"><input v-model="allow" type="checkbox" /> callback returns truthy for this user</label>
        </div>
      </div>
      <dl class="wg-kv wg-log" style="max-height:none">
        <dt>type</dt><dd><LanePill :lane="kind === 'public' ? 'none' : kind === 'presence' ? 'php' : 'rust'">{{ kind }}</LanePill> <span class="wg-dim">{{ kind === 'public' ? 'no prefix → no /broadcasting/auth' : 'prefix ' + channel.slice(0, channel.indexOf('-', kind === 'private-encrypted' ? 8 : 0) + 1) + ' is stripped before matching' }}</span></dd>
        <dt>matched</dt><dd>{{ kind === 'public' ? 'n/a' : channelBare(channel) }} → <span :class="matched ? 'wg-ok' : 'wg-bad'">{{ matched ? matched.p + (matched.params.length ? '  {' + matched.params.join(', ') + '}' : '') : 'no pattern' }}</span></dd>
        <dt>response</dt><dd :class="decision.code === 200 ? 'wg-ok' : 'wg-bad'">{{ decision.code }} · {{ decision.msg }}</dd>
      </dl>
      <div v-if="au && !au.error && decision.code === 200" class="wg-log" role="list" aria-label="Channel auth steps">
        <div class="wg-step ok" role="listitem"><span class="ic">1</span><span><b>string to sign</b> <span class="wg-dim">socket_id:channel{{ kind === 'presence' ? ':channel_data' : '' }}</span><br /><code style="overflow-wrap:anywhere;font-size:11px">{{ au.toSign }}</code></span></div>
        <div class="wg-step ok" role="listitem"><span class="ic">2</span><span><b>response body</b><Hl block lang="json" :text="JSON.stringify(au.body, null, 2)" style="margin:2px 0 0;white-space:pre-wrap;overflow-wrap:anywhere;font-size:11px" /></span></div>
      </div>
      <p v-else-if="au?.error" class="wg-hint">{{ au.error }}</p>
      <div class="wg-flow stack"><LaneBox lane="proxy" title="browser" sub="POST /broadcasting/auth" on /><PacketLine :lane="decision.code === 200 ? 'go' : 'none'" :on="decision.code === 200" :fire="fire" /><LaneBox lane="go" title="lane" :on="decision.code === 200" :off="decision.code !== 200" :sub="decision.code + ''" /></div>
    </template>
    <Takeaway :text="take" />
    <CodeOut v-model="tab" :tabs="code" copy-label="copy as code" />
  </WidgetFrame>
</template>
