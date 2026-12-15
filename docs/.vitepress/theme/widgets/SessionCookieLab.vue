<script setup lang="ts">
// Real Illuminate\Encryption\Encrypter + CookieValuePrefix (Laravel 11/12) via WebCrypto; decrypt mirrors go/crypt.go + crates/laneshift/src/crypt.rs.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useLive, stackBase } from './kit/live'
import { csrf as csrfTok, post, type Lane } from './kit/lanes'
import { aes, b64, hex, hmacHex, rand, randStr, reducedMotion, unb64, unhex, utf8, unutf8 } from './kit/util'

type Step = { ok: boolean; t: string }
const GUARD = '59ba36addc2b2f9401580f014c7f58ea4e30989d' // sha1("Illuminate\Auth\SessionGuard")
const NAME = 'laravel_session', PREFIX = 'laravel_cache_'
const genKey = () => 'base64:' + b64(rand(32))
const keyCur = ref(genKey()), keyOld = ref(genKey()), keyOther = ref(genKey())
const cipher = ref<'cbc' | 'gcm'>('cbc')
const encWith = ref<'current' | 'previous'>('current')
const laneKeys = ref<'current' | 'both' | 'other'>('current')
const tamper = ref(false), loggedIn = ref(true), userId = ref(7)
const csrfSrc = ref<'X-CSRF-TOKEN' | 'X-XSRF-TOKEN' | '_token'>('X-CSRF-TOKEN')
const csrfBad = ref(false)
const sessionId = ref(randStr(40)), csrf = ref(randStr(40)), wrong = ref(randStr(40))
const preset = ref('')

// ---- live: the real shared session, read by all three lanes through the proxy
const lv = useLive()
const isLive = computed(() => lv.st.value.mode !== 'simulated')
type Row = { lane: string; sess: any; sMs: number; csrf: { status: number; ok: boolean; ms: number; lane: string } | null }
const rows = ref<Record<string, Row>>({}), liveMsg = ref(''), liveTake = ref(''), badCsrf = ref(false), busy = ref(false)
const LANES3: Lane[] = ['php', 'rust', 'go']
async function refresh() {
  busy.value = true
  try {
    for (const l of LANES3) {
      const h = await lv.call(`/lane/${l}/session`); if (!h) { liveTake.value = 'The request failed: ' + (lv.st.value.why || 'the stack did not answer') + '.'; return }
      const c = await post(lv.call, l, '/csrf', {}, badCsrf.value ? { 'X-CSRF-TOKEN': 'not-the-token' } : {})
      rows.value[l] = { lane: h.lane, sess: h.json, sMs: h.ms, csrf: c && { status: c.status, ok: c.status === 200, ms: c.ms, lane: c.lane } }
    }
    liveMsg.value ||= 'one Laravel session cookie, read by php, rust and go'
    const R = LANES3.map((l) => rows.value[l]).filter(Boolean)
    const who = (x: Row) => (x.sess?.user_id != null ? 'user ' + x.sess.user_id : 'no user (guest)')
    const ids = new Set(R.map((x) => x.sess?.session_id))
    const cs = R.map((x) => `${x.lane} ${x.csrf ? x.csrf.status : 'no answer'}`).join(', ')
    liveTake.value = `${R.map((x) => x.lane).join(', ')} read ${ids.size === 1 ? 'the same session' : 'different sessions'} (${R.map(who).filter((v, i, a) => a.indexOf(v) === i).join(' / ')}). CSRF check${badCsrf.value ? ' with a wrong token' : ''}: ${cs}.`
  } finally { busy.value = false }
}
async function liveAuth(kind: 'login' | 'logout') {
  const t = await csrfTok(lv.call, true)
  const h = await lv.call(kind === 'login' ? '/login' : '/logout', { method: 'POST', redirect: 'follow', form: kind === 'login' ? { _token: t, email: 'demo@example.com', password: 'password' } : { _token: t }, headers: { 'X-CSRF-TOKEN': t } })
  if (h) liveMsg.value = `POST /${kind} → ${h.status}, final response from ${h.lane}`
  await csrfTok(lv.call, true); await refresh()
  if (!h) liveTake.value = 'The request failed: ' + (lv.st.value.why || 'no answer') + '.'
  else if (h.status >= 400) liveTake.value = `The ${kind} request was refused (${h.status} from ${h.lane}). ` + liveTake.value
  else liveTake.value = (kind === 'login' ? 'Logged in' : 'Logged out') + ` (${h.status} from ${h.lane}). ` + liveTake.value
}
onMounted(() => { lv.call('/lane/php/session').then((h) => h && refresh()) })
const origin = typeof location === 'undefined' ? '' : location.origin // no location at build time (server HTML)
const liveCurl = computed(() => `# the same cookie jar works against every lane\ncurl -c jar -b jar ${stackBase() || origin}/lane/php/session\ncurl -b jar ${stackBase() || origin}/lane/rust/session   # same session_id, user_id, csrf_token\ncurl -b jar ${stackBase() || origin}/lane/go/session\ncurl -b jar -X POST -H "X-CSRF-TOKEN: <csrf_token>" ${stackBase() || origin}/lane/rust/csrf`)

const parseKey = (k: string) => unb64(k.replace(/^base64:/, ''))
async function hmacSha1(key: Uint8Array, data: string) {
  const k = await crypto.subtle.importKey('raw', key as BufferSource, { name: 'HMAC', hash: 'SHA-1' }, false, ['sign'])
  return new Uint8Array(await crypto.subtle.sign('HMAC', k, utf8(data) as BufferSource))
}
const cookiePrefix = async (name: string, key: Uint8Array) => hex(await hmacSha1(key, name + 'v2')) + '|'

async function encryptCookie(name: string, value: string, keyB64: string, c: 'cbc' | 'gcm') {
  const key = parseKey(keyB64), plain = utf8((await cookiePrefix(name, key)) + value)
  let p: Record<string, string>
  if (c === 'cbc') {
    const iv = rand(16), ct = await aes('AES-CBC', key, iv, plain, 'enc'), ivB = b64(iv), vB = b64(ct)
    p = { iv: ivB, value: vB, mac: await hmacHex(key, ivB + vB), tag: '' }
  } else {
    const iv = rand(12), full = await aes('AES-GCM', key, iv, plain, 'enc')
    p = { iv: b64(iv), value: b64(full.slice(0, -16)), mac: '', tag: b64(full.slice(-16)) }
  }
  return b64(utf8(JSON.stringify(p)))
}
const tamperCookie = (c: string) => { const p = JSON.parse(unutf8(unb64(c))); p.value = (p.value[0] === 'A' ? 'B' : 'A') + p.value.slice(1); return b64(utf8(JSON.stringify(p))) }

async function laneDecrypt(name: string, cookie: string, keys: string[]) {
  const steps: Step[] = []
  let p: any
  try { p = JSON.parse(unutf8(unb64(decodeURIComponent(cookie)))); if (!p.iv || !p.value) throw 0 } catch { steps.push({ ok: false, t: 'base64 + JSON decode failed: not an encrypted cookie' }); return { steps } }
  steps.push({ ok: true, t: `url-decode, base64-decode → JSON {iv, value, ${p.tag ? 'tag' : 'mac'}} (${p.tag ? 'GCM' : 'CBC'})` })
  let plain: Uint8Array | undefined, used = -1
  for (let i = 0; i < keys.length && !plain; i++) {
    const key = parseKey(keys[i]), lab = `key #${i + 1}${i ? ' (APP_PREVIOUS_KEYS)' : ' (APP_KEY)'}`
    try {
      if (p.tag) {
        const out = await aes('AES-GCM', key, unb64(p.iv), new Uint8Array([...unb64(p.value), ...unb64(p.tag)]), 'dec')
        plain = out; used = i; steps.push({ ok: true, t: `${lab}: AES-256-GCM open, auth tag verified` })
      } else {
        const want = await hmacHex(key, p.iv + p.value)
        const same = want === p.mac
        steps.push({ ok: same, t: `${lab}: hmac_sha256(iv‖value) ${same ? '==' : '≠'} mac (hash_equals)` })
        if (!same) continue
        plain = await aes('AES-CBC', key, unb64(p.iv), unb64(p.value), 'dec'); used = i
        steps.push({ ok: true, t: `${lab}: AES-256-CBC decrypt, PKCS7 unpad → ${plain.length} bytes` })
      }
    } catch { steps.push({ ok: false, t: `${lab}: ${p.tag ? 'GCM tag mismatch' : 'decrypt failed'}` }) }
  }
  if (!plain) { steps.push({ ok: false, t: 'no known key decrypts this cookie → treated as no session (guest)' }); return { steps } }
  const s = unutf8(plain)
  for (const k of keys) {
    const pre = await cookiePrefix(name, parseKey(k))
    if (s.startsWith(pre)) { steps.push({ ok: true, t: `value starts with hmac_sha1("${name}v2", key)| → strip 41 chars` }); return { steps, value: s.slice(41) } }
  }
  steps.push({ ok: false, t: 'HMAC cookie-value prefix does not match any key (cookie was minted for another cookie name)' })
  return { steps }
}

// PHP serialize / unserialize (the subset sessions use)
const ser = (v: any): string => v === null ? 'N;' : typeof v === 'boolean' ? `b:${+v};` : typeof v === 'number' ? `i:${v};` : typeof v === 'string' ? `s:${utf8(v).length}:"${v}";`
  : `a:${Object.keys(v).length}:{${Object.entries(v).map(([k, x]) => ser(/^\d+$/.test(k) ? +k : k) + ser(x)).join('')}}`
function unser(s: string): any {
  let i = 0
  const rd = (): any => {
    const t = s[i]
    if (t === 'N') { i += 2; return null }
    if (t === 'i' || t === 'b') { const e = s.indexOf(';', i); const n = +s.slice(i + 2, e); i = e + 1; return t === 'b' ? !!n : n }
    if (t === 's') { const c = s.indexOf(':', i + 2), n = +s.slice(i + 2, c); const bytes = utf8(s.slice(c + 2)); const str = unutf8(bytes.slice(0, n)); i = c + 2 + str.length + 2; return str }
    if (t === 'a') { const c = s.indexOf(':', i + 2), n = +s.slice(i + 2, c); i = c + 2; const o: any = {}; for (let k = 0; k < n; k++) { const key = rd(); o[key] = rd() } i++; return o }
    throw new Error('bad serialize')
  }
  return rd()
}

const session = computed(() => {
  const d: any = { _token: csrf.value, _previous: { url: 'http://localhost:8080/dashboard' }, _flash: { old: {}, new: {} } }
  if (loggedIn.value) d['login_web_' + GUARD] = userId.value
  return d
})
const serialized = computed(() => ser(session.value))
const stored = computed(() => ser(serialized.value))

const result = ref<{ cookie: string; xsrf: string; steps: Step[]; sessionSteps: Step[]; csrfSteps: Step[]; status: number; user: string }>()
const shown = ref(0), fire = ref(0)
let tick: number | undefined, runId = 0
async function run() {
  const id = ++runId
  const encKey = encWith.value === 'current' ? keyCur.value : keyOld.value
  let cookie = await encryptCookie(NAME, sessionId.value, encKey, cipher.value)
  if (tamper.value) cookie = tamperCookie(cookie)
  const keys = laneKeys.value === 'current' ? [keyCur.value] : laneKeys.value === 'both' ? [keyCur.value, keyOld.value] : [keyOther.value]
  const dec = await laneDecrypt(NAME, encodeURIComponent(cookie), keys)
  const sessionSteps: Step[] = [], csrfSteps: Step[] = []
  let status = 401, user = 'guest'
  const given = csrfBad.value ? wrong.value : csrf.value
  const xsrf = csrfSrc.value === 'X-XSRF-TOKEN' ? await encryptCookie('XSRF-TOKEN', given, keyCur.value, cipher.value) : ''
  if (dec.value) {
    const rkey = PREFIX + dec.value
    sessionSteps.push({ ok: true, t: `session id "${dec.value.slice(0, 8)}…" → redis GET ${PREFIX}${dec.value.slice(0, 8)}…` })
    try {
      const once = unser(stored.value); const data = unser(once)
      sessionSteps.push({ ok: true, t: 'unserialize ×2 (the cache store serializes the already-serialized session)' })
      const uid = data['login_web_' + GUARD]
      user = uid == null ? 'guest' : String(uid)
      sessionSteps.push({ ok: uid != null, t: uid != null ? `login_web_${GUARD.slice(0, 8)}… = ${uid} → user_id ${uid}` : `no login_web_${GUARD.slice(0, 8)}… key → guest` })
      sessionSteps.push({ ok: true, t: `_token = ${data._token.slice(0, 10)}… (the CSRF token)` })
      // csrf
      let got = given
      if (csrfSrc.value === 'X-XSRF-TOKEN') {
        const x = await laneDecrypt('XSRF-TOKEN', encodeURIComponent(xsrf), keys)
        csrfSteps.push(...x.steps.map((s) => ({ ...s, t: 'XSRF cookie: ' + s.t })))
        got = x.value ?? ''
      } else csrfSteps.push({ ok: true, t: `read ${csrfSrc.value === '_token' ? '_token form field' : 'X-CSRF-TOKEN header'}` })
      const eq = got !== '' && got === data._token
      csrfSteps.push({ ok: eq, t: eq ? 'token == session _token (constant-time) → pass' : 'token ≠ session _token → 419 "CSRF token mismatch."' })
      status = eq ? 200 : 419
    } catch { sessionSteps.push({ ok: false, t: 'unserialize failed' }) }
  } else sessionSteps.push({ ok: false, t: 'no session id → Session::load returns no session; csrf check skipped' })
  if (id !== runId) return
  result.value = { cookie, xsrf, steps: dec.steps, sessionSteps, csrfSteps, status, user }
  fire.value++
  clearInterval(tick)
  const n = dec.steps.length + sessionSteps.length + csrfSteps.length
  if (reducedMotion()) shown.value = n
  else { shown.value = 0; tick = window.setInterval(() => { if (++shown.value >= n) clearInterval(tick) }, 170) }
}
watch([keyCur, keyOld, keyOther, cipher, encWith, laneKeys, tamper, loggedIn, userId, csrfSrc, csrfBad, sessionId, csrf], run)
onMounted(run); onBeforeUnmount(() => clearInterval(tick))

const all = computed(() => result.value ? [...result.value.steps, ...result.value.sessionSteps, ...result.value.csrfSteps] : [])
const vis = (a: Step[], off: number) => a.map((s, i) => ({ ...s, on: shown.value > off + i }))
const groups = computed(() => {
  const r = result.value; if (!r) return []
  return [['cookie', vis(r.steps, 0)], ['session store', vis(r.sessionSteps, r.steps.length)], ['csrf', vis(r.csrfSteps, r.steps.length + r.sessionSteps.length)]] as [string, (Step & { on: boolean })[]][]
})
const statusText = computed(() => !result.value ? '…' : result.value.status === 200 ? '200 OK · user ' + result.value.user : result.value.status === 419 ? '419 CSRF token mismatch' : 'no session (guest)')
const take = computed(() => {
  const r = result.value; if (!r) return ''
  const bad = r.steps.find((x) => !x.ok), cs = r.csrfSteps[r.csrfSteps.length - 1]
  if (r.status === 200) return `Rust and Go opened the cookie and found ${r.user === 'guest' ? 'a guest session' : 'user ' + r.user}; the CSRF token matched, so the request went through (200).`
  if (r.status === 419) return 'Rust and Go opened the cookie, but the CSRF token did not match the one in the session, so the request was refused (419).'
  return 'Rust and Go could not use the cookie, so they treated the visitor as a guest: ' + (bad ? bad.t : cs?.t ?? 'no session found') + '.'
})
const ann = computed(() => 'Rust and Go: ' + statusText.value)

const P = [
  { id: 'ok', label: 'happy path' }, { id: 'gcm', label: 'AES-GCM' }, { id: 'rot', label: 'rotated key ✓' }, { id: 'rot-bad', label: 'rotated, lane lacks old key' },
  { id: 'tamper', label: 'tampered cookie' }, { id: 'wrong', label: 'wrong APP_KEY' }, { id: 'csrf', label: 'CSRF mismatch' }, { id: 'xsrf', label: 'X-XSRF-TOKEN' }, { id: 'guest', label: 'guest' },
]
function apply(id: string) {
  reset(true)
  if (id === 'gcm') cipher.value = 'gcm'
  if (id === 'rot') { encWith.value = 'previous'; laneKeys.value = 'both' }
  if (id === 'rot-bad') { encWith.value = 'previous'; laneKeys.value = 'current' }
  if (id === 'tamper') tamper.value = true
  if (id === 'wrong') laneKeys.value = 'other'
  if (id === 'csrf') csrfBad.value = true
  if (id === 'xsrf') csrfSrc.value = 'X-XSRF-TOKEN'
  if (id === 'guest') loggedIn.value = false
  preset.value = id
}
function reset(keep = false) {
  cipher.value = 'cbc'; encWith.value = 'current'; laneKeys.value = 'current'; tamper.value = false; loggedIn.value = true; csrfSrc.value = 'X-CSRF-TOKEN'; csrfBad.value = false
  if (!keep) { preset.value = ''; keyCur.value = genKey(); keyOld.value = genKey(); keyOther.value = genKey(); sessionId.value = randStr(40); csrf.value = randStr(40) }
}
const tabs = computed(() => {
  const r = result.value, c = r?.cookie ?? ''
  const hdr = csrfSrc.value === 'X-XSRF-TOKEN' ? `-H 'X-XSRF-TOKEN: ${encodeURIComponent(r?.xsrf ?? '')}'` : csrfSrc.value === '_token' ? `-d '_token=${csrfBad.value ? wrong.value : csrf.value}'` : `-H 'X-CSRF-TOKEN: ${csrfBad.value ? wrong.value : csrf.value}'`
  return [
    { id: 'env', label: '.env', code: `APP_KEY=${keyCur.value}\n${laneKeys.value === 'both' || encWith.value === 'previous' ? `APP_PREVIOUS_KEYS=${keyOld.value}\n` : ''}SESSION_DRIVER=redis\nSESSION_COOKIE=${NAME}\n` },
    { id: 'curl', label: 'curl', code: `curl -X POST http://localhost:8080/search \\\n  -b '${NAME}=${encodeURIComponent(c)}' \\\n  ${hdr}\n` },
    { id: 'rust', label: 'rust', lane: 'rust', code: `let session = Session::load(&request).await?;   // decrypts cookie, reads ${PREFIX}<id>\nlet ok = verify_csrf(&request, &session);       // ${csrfSrc.value}\n` },
    { id: 'go', label: 'go', lane: 'go', code: `session, err := laneshift.LoadSession(r)\nok := laneshift.VerifyCSRF(r, session)          // ${csrfSrc.value}\n` },
  ]
})
</script>

<template>
  <WidgetFrame title="Send a login cookie to Rust and Go" goal="Change a setting below (a wrong key, a tampered cookie, a bad CSRF token) and watch whether Rust and Go still accept the login cookie PHP made. When the demo is running, press the buttons to read one real session from all three languages." :announce="ann" :live="lv.st.value" @reset="reset()">
    <template v-if="isLive">
      <div class="wg-row">
        <button type="button" class="wg-btn primary" :disabled="busy" @click="liveAuth('login')">log in as demo@example.com (php)</button>
        <button type="button" class="wg-btn" :disabled="busy" @click="liveAuth('logout')">log out</button>
        <button type="button" class="wg-btn" :disabled="busy" @click="refresh">re-read session</button>
        <label class="wg-check"><input v-model="badCsrf" type="checkbox" @change="refresh" /> send a wrong CSRF token</label>
      </div>
      <p class="wg-hint">{{ liveMsg || 'reading the session…' }}</p>
      <Takeaway :text="liveTake" />
      <div class="wg-lanes">
        <div v-for="l in LANES3" :key="l" class="wg-box on" :data-lane="l" style="display:block">
          <LanePill :lane="(rows[l]?.lane || l) as any" /> <span class="wg-dim">GET /lane/{{ l }}/session {{ rows[l] ? rows[l].sMs + 'ms' : '' }}</span>
          <dl v-if="rows[l]" class="wg-kv">
            <dt>session_id</dt><dd>{{ rows[l].sess?.session_id ? String(rows[l].sess.session_id).slice(0, 12) + '…' : '(none)' }}</dd>
            <dt>user_id</dt><dd :class="rows[l].sess?.user_id ? 'wg-ok' : 'wg-dim'">{{ rows[l].sess?.user_id ?? 'guest' }}</dd>
            <dt>csrf_token</dt><dd>{{ rows[l].sess?.csrf_token ? String(rows[l].sess.csrf_token).slice(0, 12) + '…' : '(none)' }}</dd>
            <dt>POST /csrf</dt><dd v-if="rows[l].csrf"><b :class="rows[l].csrf.ok ? 'wg-ok' : 'wg-bad'">{{ rows[l].csrf.status }} {{ rows[l].csrf.ok ? 'valid' : 'mismatch' }}</b> <LanePill :lane="rows[l].csrf.lane as any" /></dd>
          </dl>
        </div>
      </div>
      <CodeOut :code="liveCurl" file="terminal" lang="shell" copy-label="copy" />
    </template>
    <template v-else>
    <Presets v-model="preset" :items="P" label="try" @pick="apply($event.id)" />
    <div class="wg-row">
      <label class="wg-check"><span class="wg-label">cipher</span>
        <Select v-model="cipher"><option value="cbc">AES-256-CBC + HMAC</option><option value="gcm">AES-256-GCM</option></Select></label>
      <label class="wg-check"><span class="wg-label">cookie made with</span>
        <Select v-model="encWith"><option value="current">APP_KEY</option><option value="previous">previous key</option></Select></label>
      <label class="wg-check"><span class="wg-label">lane knows</span>
        <Select v-model="laneKeys"><option value="current">APP_KEY only</option><option value="both">APP_KEY + APP_PREVIOUS_KEYS</option><option value="other">a different key</option></Select></label>
    </div>
    <div class="wg-row">
      <label class="wg-check"><input v-model="tamper" type="checkbox" /> tamper cookie</label>
      <label class="wg-check"><input v-model="loggedIn" type="checkbox" /> logged in (user {{ userId }})</label>
      <label class="wg-check"><span class="wg-label">csrf via</span>
        <Select v-model="csrfSrc"><option>X-CSRF-TOKEN</option><option>X-XSRF-TOKEN</option><option>_token</option></Select></label>
      <label class="wg-check"><input v-model="csrfBad" type="checkbox" /> CSRF mismatch</label>
      <button type="button" class="wg-btn sm" @click="sessionId = randStr(40); csrf = randStr(40); wrong = randStr(40)">new session</button>
      <button type="button" class="wg-btn sm" @click="keyCur = genKey()">new APP_KEY</button>
    </div>
    <dl class="wg-kv">
      <dt>APP_KEY</dt><dd><code>{{ keyCur }}</code></dd>
      <dt>session.php</dt><dd><code>{{ serialized.length > 90 ? serialized.slice(0, 90) + '…' : serialized }}</code></dd>
      <dt>Cookie</dt><dd><code>{{ NAME }}={{ result ? encodeURIComponent(result.cookie).slice(0, 72) + '…' : '' }}</code></dd>
    </dl>
    <div class="wg-two">
      <div v-for="lane in (['rust', 'go'] as const)" :key="lane">
        <div class="wg-flow">
          <LaneBox lane="php" title="php" sub="Set-Cookie" on />
          <PacketLine :lane="lane" :fire="fire" :on="!!result" label="cookie" />
          <LaneBox :lane="lane" :title="lane" :sub="statusText" :on="result?.status === 200" />
        </div>
        <ol class="wg-log" style="margin:8px 0 0;padding:8px 10px;list-style:none;max-height:none" :aria-label="lane + ' decrypt steps'">
          <template v-for="[g, ss] in groups" :key="g">
            <li class="wg-label" style="padding-top:4px">{{ g }}</li>
            <li v-for="(s, i) in ss.filter((x) => x.on)" :key="g + i" class="wg-step" :class="s.ok ? 'ok' : 'bad'"><span class="ic">{{ s.ok ? '✓' : '✗' }}</span><span>{{ s.t }}</span></li>
          </template>
        </ol>
      </div>
    </div>
    <p class="wg-hint">Both lanes run the same routine (<code>Encrypter::decrypt</code> + <code>CookieValuePrefix</code>, ported from Laravel). Result: <b :class="result?.status === 200 ? 'wg-ok' : 'wg-bad'">{{ statusText }}</b></p>
    <Takeaway :text="take" />
    <CodeOut :tabs="tabs" copy-label="copy" />
    </template>
  </WidgetFrame>
</template>

<style>
/* the frame body is a grid with an auto column: one long code line would stretch the whole widget */
.wg[aria-label="Send a login cookie to Rust and Go"] > .wg-body { grid-template-columns: minmax(0, 1fr); }
.wg[aria-label="Send a login cookie to Rust and Go"] .wg-kv dd, .wg[aria-label="Send a login cookie to Rust and Go"] .wg-kv code { min-width: 0; overflow-wrap: anywhere; white-space: normal; }
</style>
