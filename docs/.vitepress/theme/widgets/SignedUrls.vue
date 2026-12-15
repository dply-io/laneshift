<script setup lang="ts">
// hmac_sha256(url without signature param, APP_KEY), hasValidSignature semantics (current + previous keys).
import { computed, onMounted, ref, watch } from 'vue'
import { useLive } from './kit/live'
import { lh } from './kit/csrf'
import { randomAppKey, signUrl, verifyUrl, type VerifyResult } from './lib/laravel.ts'

const DEF = 'https://app.example.com/unsubscribe/42?list=news'
const key = ref(''), prevKey = ref(''), usePrev = ref(false)
const base = ref(DEF), mode = ref<'temporary' | 'permanent' | 'relative'>('temporary')
const ttl = ref(3600), clock = ref(0)
const issued = ref(0) // set on mount: a build-time clock in the server HTML would be wrong
const request = ref(''), signature = ref(''), toSign = ref('')
const res = ref<VerifyResult | null>(null)
const fire = ref(0), preset = ref('')
const now = computed(() => issued.value + clock.value)
// live mode: the real lanes sign (php temporarySignedRoute, rust Signed::make, go Signed.Make) and verify (the lane's own signed download route, or php / rust verify endpoints)
const { st, call } = useLive()
const liveOn = computed(() => st.value.mode === 'live')
type L = 'php' | 'rust' | 'go'
const lane = ref<L>('rust'), vlane = ref<'self' | L>('self')
const acted = ref(false), lerr = ref('')
const lres = ref<{ status: number; lane: string; ms: number; ok: boolean; reason: string; url: string } | null>(null)
async function liveSign() {
  const ttlS = Math.min(ttl.value, 3600)
  const path = lane.value === 'go' ? `/lane/go/signed/make?target=go&ttl=${mode.value === 'permanent' ? 0 : ttlS}` : `/lane/${lane.value}/signed/link?ttl=${ttlS}`
  const h = await call(path)
  if (!h) return false
  if (!h.json?.url) { lerr.value = `signing on the ${lane.value} lane answered HTTP ${h.status}`; return true }
  lerr.value = ''
  const u: string = h.json.url
  request.value = u; signature.value = /signature=([0-9a-f]+)/.exec(u)?.[1] ?? ''; toSign.value = u.replace(/[?&]signature=[0-9a-f]+/, '')
  fire.value++
  return true
}
async function liveCheck() {
  let h
  if (vlane.value === 'self') { let u: URL; try { u = new URL(request.value, location.origin) } catch { return }; h = await call(u.pathname + u.search) }
  else h = await call(`/lane/${vlane.value}/signed/verify`, { json: { url: request.value }, headers: await lh(vlane.value) })
  if (!h) { lerr.value = 'the stack did not answer'; return }
  lerr.value = ''
  const j = h.json ?? {}
  lres.value = { status: h.status, lane: h.lane, ms: h.ms, ok: h.ok && j.valid !== false, reason: j.reason ?? j.message ?? (h.ok ? 'hasValidSignature passed' : h.text.slice(0, 80)), url: h.url }
}

async function sign() {
  if (liveOn.value && (await liveSign())) return
  const rel = mode.value === 'relative'
  let u: URL
  try { u = new URL(rel ? new URL(base.value, 'https://x.invalid').pathname + new URL(base.value, 'https://x.invalid').search : base.value, 'https://x.invalid') } catch { return }
  const target = rel ? u.pathname + u.search : base.value
  const s = await signUrl(rel ? 'https://x.invalid' + target : target, key.value, mode.value === 'temporary' ? issued.value + ttl.value : undefined)
  const strip = (x: string) => (rel ? x.replace('https://x.invalid', '') : x)
  request.value = strip(s.signed); toSign.value = strip(s.toSign); signature.value = s.signature
  fire.value++
}
async function check() {
  if (!request.value) return
  if (liveOn.value) { await liveCheck(); if (st.value.mode === 'live') return }
  const keys = [key.value, ...(usePrev.value && prevKey.value ? [prevKey.value] : [])]
  res.value = await verifyUrl(request.value, keys, now.value)
}
const ready = ref(false)
onMounted(async () => { issued.value = Math.floor(Date.now() / 1000); key.value = randomAppKey(); prevKey.value = randomAppKey(); await sign(); ready.value = true })
watch([base, mode, ttl, key, issued, lane], () => ready.value && sign())
watch(vlane, () => ready.value && check())
watch(liveOn, (v) => { if (v && mode.value === 'relative') mode.value = 'temporary'; if (v && ready.value) sign() })
watch(lane, (l) => { if (l !== 'go' && mode.value === 'permanent') mode.value = 'temporary' })
watch([request, clock, usePrev, prevKey, key], () => ready.value && check(), { flush: 'post' })
watch(ready, check)
watch([lane, vlane, ttl, clock, usePrev, mode], () => { if (ready.value) acted.value = true }, { flush: 'sync' })
const take = computed(() => {
  if (!acted.value) return ''
  if (liveOn.value) {
    if (lerr.value) return `The request failed: ${lerr.value}.`
    if (!lres.value) return ''
    return lres.value.ok ? `The ${lres.value.lane} lane accepted the link (HTTP ${lres.value.status}, ${lres.value.ms}ms): ${lres.value.reason}.` : `The ${lres.value.lane} lane refused the link (HTTP ${lres.value.status}): ${lres.value.reason}.`
  }
  const r = res.value
  if (!r) return ''
  if (r.valid) return `The link is accepted: the signature matches${mode.value === 'temporary' ? ' and the time limit has not passed' : ''} (checked in your browser, offline simulation).`
  const bad = r.steps.find((x) => !x.ok)
  return `The link is refused (${r.error}): ${bad ? `the “${bad.name}” check failed${bad.detail ? ', ' + bad.detail : ''}` : 'the signature does not match'} (checked in your browser, offline simulation).`
})

const tamper = {
  param: () => { const u = request.value; request.value = /user|list=/.test(u) ? u.replace(/list=\w+/, 'list=admin') : u.replace('?', '?x=1&') },
  path: () => { request.value = request.value.replace(/(\/[^/?]+)(\?)/, '$1-evil$2') },
  expires: () => { request.value = request.value.replace(/expires=(\d+)/, (_m, n) => 'expires=' + (Number(n) + 86400 * 365)) },
  sig: () => { request.value = request.value.replace(/signature=([0-9a-f])/, (_m, c) => 'signature=' + (c === '0' ? '1' : '0')) },
  drop: () => { request.value = request.value.replace(/[?&]signature=[0-9a-f]+/, '') },
  reorder: () => { const [b, q] = request.value.split('?'); const p = q.split('&'); const s = p.filter((x) => x.startsWith('signature=')); request.value = b + '?' + [...p.filter((x) => !x.startsWith('signature=')).reverse(), ...s].join('&') },
}
async function rotate() { const old = key.value; const signed = request.value; key.value = randomAppKey(); prevKey.value = old; usePrev.value = true; await new Promise((r) => setTimeout(r)); request.value = signed; await check() }
const presets = [
  { id: 'temp', label: 'temporary 1h' }, { id: 'perm', label: 'permanent' }, { id: 'rel', label: 'relative' },
  { id: 'expired', label: 'expired link' }, { id: 'tamper', label: 'tampered param' }, { id: 'rotate', label: 'APP_KEY rotated' },
]
async function pick(p: { id: string }) {
  preset.value = p.id; usePrev.value = false; acted.value = true
  if (p.id === 'temp') { mode.value = 'temporary'; ttl.value = 3600; clock.value = 0 }
  if (p.id === 'perm') { mode.value = 'permanent'; clock.value = 0 }
  if (p.id === 'rel') { mode.value = 'relative'; ttl.value = 3600; clock.value = 0 }
  await sign(); await new Promise((r) => setTimeout(r, 20))
  if (p.id === 'expired') { mode.value = 'temporary'; ttl.value = 60; await sign(); clock.value = 120 }
  if (p.id === 'tamper') { clock.value = 0; tamper.param() }
  if (p.id === 'rotate') { clock.value = 0; await rotate() }
}
function reset() { acted.value = false; lerr.value = ''; base.value = DEF; mode.value = 'temporary'; ttl.value = 3600; clock.value = 0; usePrev.value = false; preset.value = ''; issued.value = Math.floor(Date.now() / 1000); key.value = randomAppKey(); prevKey.value = randomAppKey() }

const code = computed(() => {
  const exp = mode.value === 'temporary'
  const rel = mode.value === 'relative'
  return [
    { id: 'php', label: 'PHP', lane: 'php', code: `// Laravel (the lanes accept exactly this)\n${exp ? `URL::temporarySignedRoute('unsubscribe', now()->addSeconds(${ttl.value}), ['user' => 42, 'list' => 'news']${rel ? ', absolute: false' : ''});` : `URL::signedRoute('unsubscribe', ['user' => 42, 'list' => 'news']${rel ? ', absolute: false' : ''});`}\n\n// validate\nroute('unsubscribe')->middleware('signed${rel ? ':relative' : ''}');` },
    { id: 'rust', label: 'Rust', lane: 'rust', code: `use laneshift::Signed;\n\nlet signed = Signed::make("${base.value}", ${exp ? `Some(now + ${ttl.value})` : 'None'}${rel ? ' /* relative */' : ''})?;\nmatch Signed::verify(&request_url, &[]) {\n    Ok(()) => { /* serve */ }\n    Err(SignedError::Expired) => { /* 403 */ }\n    Err(SignedError::Invalid) => { /* 403 */ }\n}` },
    { id: 'go', label: 'Go', lane: 'go', code: `signed, err := laneshift.Signed.Make("${base.value}", ${exp ? `time.Now().Add(${ttl.value}*time.Second)` : 'nil'}${rel ? ' /* relative */' : ''})\nerr = laneshift.Signed.Verify(requestURL, nil)\nswitch {\ncase errors.Is(err, laneshift.ErrExpired): // 403\ncase err != nil: // ErrInvalid: 403\n}` },
  ]
})
const tab = ref('php')
const ann = computed(() => (res.value ? (res.value.valid ? 'Signature valid' : `Signature ${res.value.error}`) : ''))
const fmt = (t: number) => !issued.value ? '…' : new Date(t * 1000).toISOString().replace('T', ' ').slice(0, 19) + 'Z'
</script>

<template>
  <WidgetFrame title="Sign a link, then try to cheat it" goal="Press one of the “change” buttons to tamper with the signed link, then read below whether the server would still accept it. Press “re-sign” to start over with a fresh signature." :announce="ann" :live="st" @reset="reset">
    <Presets v-model="preset" :items="presets" label="try" @pick="pick" />
    <div class="wg-two">
      <div style="display:grid;gap:8px">
        <div v-if="liveOn" class="wg-row">
          <label class="wg-check"><span class="wg-label">sign on</span><Select v-model="lane" aria-label="sign lane"><option>php</option><option>rust</option><option>go</option></Select></label>
          <label class="wg-check"><span class="wg-label">verify via</span><Select v-model="vlane" aria-label="verify via"><option value="self">its own download route</option><option value="php">php /signed/verify</option><option value="rust">rust /signed/verify</option></Select></label>
        </div>
        <label v-if="!liveOn" class="wg-label" for="su-url">url to sign</label>
        <input v-if="!liveOn" id="su-url" v-model="base" class="wg-input" spellcheck="false" autocomplete="off" />
        <div class="wg-row">
          <label class="wg-check"><input v-model="mode" type="radio" value="temporary" /> temporary</label>
          <label class="wg-check"><input v-model="mode" type="radio" value="permanent" :disabled="liveOn && lane !== 'go'" /> permanent</label>
          <label v-if="!liveOn" class="wg-check"><input v-model="mode" type="radio" value="relative" /> relative (path + query)</label>
        </div>
        <div v-if="mode === 'temporary'" class="wg-row"><label class="wg-label" for="su-ttl">valid for</label><input id="su-ttl" v-model.number="ttl" type="range" min="10" max="86400" step="10" class="wg-range" /><span>{{ ttl }}s{{ liveOn && ttl > 3600 ? ' (lane caps at 3600)' : '' }}</span></div>
        <div v-if="!liveOn" class="wg-row"><label class="wg-label" for="su-clk">clock</label><input id="su-clk" v-model.number="clock" type="range" min="0" max="90000" step="10" class="wg-range" /><span :class="res && res.steps[2] && !res.steps[2].ok && res.steps[1].ok ? 'wg-bad' : 'wg-dim'">now = issue +{{ clock }}s</span></div>
        <label v-if="!liveOn" class="wg-label" for="su-key">APP_KEY</label>
        <input v-if="!liveOn" id="su-key" v-model="key" class="wg-input" spellcheck="false" style="font-size:11px" />
        <label v-if="!liveOn" class="wg-check"><input v-model="usePrev" type="checkbox" /> APP_PREVIOUS_KEYS also accepted</label>
        <span v-else class="wg-hint">all three lanes sign with the stack's APP_KEY; edit the URL below (or tamper) and it is verified for real</span>
        <input v-if="usePrev && !liveOn" v-model="prevKey" class="wg-input" aria-label="APP_PREVIOUS_KEYS" spellcheck="false" style="font-size:11px" />
      </div>
      <div style="display:grid;gap:8px;align-content:start">
        <span class="wg-label">hmac_sha256 over</span>
        <code class="wg-hint" style="overflow-wrap:anywhere">{{ toSign }}</code>
        <span class="wg-label">signature</span>
        <code class="wg-ok" style="overflow-wrap:anywhere;font-size:11px">{{ signature }}</code>
      </div>
    </div>
    <div style="display:grid;gap:6px">
      <label class="wg-label" for="su-req">incoming request URL (edit it, or tamper)</label>
      <CodeEdit id="su-req" v-model="request" lang="query" rows="3" wrap @input="acted = true" />
      <div class="wg-row">
        <button class="wg-btn sm" @click="acted = true; tamper.param()">change a param</button>
        <button class="wg-btn sm" @click="acted = true; tamper.path()">change the path</button>
        <button v-if="mode === 'temporary'" class="wg-btn sm" @click="acted = true; tamper.expires()">extend expires</button>
        <button class="wg-btn sm" @click="acted = true; tamper.sig()">flip a signature digit</button>
        <button class="wg-btn sm" @click="acted = true; tamper.reorder()">reorder query</button>
        <button class="wg-btn sm" @click="acted = true; tamper.drop()">drop signature</button>
        <button class="wg-btn sm ghost" @click="acted = true; sign()">re-sign</button>
      </div>
    </div>
    <div class="wg-flow stack">
      <LaneBox lane="proxy" title="client" :sub="mode === 'temporary' ? 'expires ' + fmt(issued + ttl) : 'no expiry'" on />
      <PacketLine :lane="(liveOn ? lres?.ok : res?.valid) ? 'rust' : 'none'" :on="!!(liveOn ? lres?.ok : res?.valid)" :fire="fire" />
      <LaneBox :lane="liveOn && lres ? (lres.lane as any) : 'rust'" title="lane" :on="liveOn ? !!lres?.ok : !!res?.valid" :off="liveOn ? !lres?.ok : !res?.valid" :sub="liveOn ? (lres ? lres.status + ' · ' + lres.reason : '…') : res ? (res.valid ? '200 · hasValidSignature' : '403 · ' + res.error) : '…'" />
    </div>
    <div v-if="liveOn && lres" class="wg-log" aria-label="Verification result">
      <p style="margin:0"><b :class="lres.ok ? 'wg-ok' : 'wg-bad'">HTTP {{ lres.status }}</b> <LanePill :lane="(lres.lane as any)" /> <span class="wg-dim">{{ lres.ms }}ms · {{ lres.reason }}</span></p>
    </div>
    <div v-else-if="res" class="wg-log" role="list" aria-label="Verification steps">
      <div v-for="s in res.steps" :key="s.name" role="listitem" class="wg-step" :class="s.ok ? 'ok' : 'bad'"><span class="ic">{{ s.ok ? '✓' : '✗' }}</span><span><b>{{ s.name }}</b> <span class="wg-dim">{{ s.detail }}</span></span></div>
      <div class="wg-step" :class="res.valid ? 'ok' : 'bad'"><span class="ic">→</span><b>{{ res.valid ? 'valid' : 'SignedError::' + res.error }}</b></div>
      <div v-if="!res.valid && res.given" class="wg-hint" style="margin-top:6px">server computed over <code>{{ res.original }}</code><br />expected {{ res.expected.slice(0, 24) }}… got {{ res.given.slice(0, 24) }}…</div>
    </div>
    <Takeaway :text="take" />
    <CodeOut v-model="tab" :tabs="code" copy-label="copy as code" />
  </WidgetFrame>
</template>
