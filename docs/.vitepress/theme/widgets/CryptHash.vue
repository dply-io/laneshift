<script setup lang="ts">
// Illuminate\Encryption\Encrypter (CBC+HMAC / GCM), EncryptCookies prefix, and Hash anatomy (bcrypt / argon2id).
import { computed, onMounted, ref, watch } from 'vue'
import { b64, unb64 } from './lib/hash.ts'
import { useLive } from './kit/live'
import { lh } from './kit/csrf'
import { cookieValuePrefix, decrypt, encrypt, randomAppKey, type Cipher, type DecryptResult } from './lib/laravel.ts'

const mode = ref<'value' | 'cookie'>('value')
const cipher = ref<Cipher>('AES-256-CBC')
const serialize = ref(true)
const key = ref(''), other = ref('')
const plain = ref('hello from the rust lane')
const cookieName = ref('laravel_session')
const token = ref('')
const dec = ref<DecryptResult | null>(null)
const prefixNote = ref(''), plainShown = ref('')
const preset = ref(''), ready = ref(false)
// live mode: the real lanes (php / rust / go) encrypt and decrypt with the demo key derived from the stack's APP_KEY
const { st, call } = useLive()
const liveOn = computed(() => st.value.mode === 'live')
type L = 'php' | 'rust' | 'go'
const eLane = ref<L>('php'), dLane = ref<L>('rust'), hLane = ref<L>('php'), cLane = ref<L>('rust')
const eSeen = ref(''), dSeen = ref(''), eFail = ref(''), dFail = ref(''), acted = ref(false)
const lpost = async (lane: L, path: string, body: unknown) => call(`/lane/${lane}/${path}`, { json: body, headers: await lh(lane) })
let tm: number | undefined
const later = (fn: () => void) => { clearTimeout(tm); tm = window.setTimeout(fn, liveOn.value ? 300 : 0) }

async function doEncrypt() {
  const cookie = mode.value === 'cookie'
  if (liveOn.value && !cookie) {
    const h = await lpost(eLane.value, eLane.value === 'go' ? 'crypt' : 'crypt/encrypt', { text: plain.value, value: plain.value })
    eFail.value = h ? '' : 'the stack did not answer, so the browser model was used instead'
    if (h?.ok && h.json?.payload) { token.value = h.json.payload; plainShown.value = plain.value; eSeen.value = `${h.lane} · ${h.status} · ${h.json.cipher ?? 'cipher from lane config'}`; return }
    if (h) { eFail.value = `the ${h.lane} lane answered HTTP ${h.status}`; eSeen.value = `${h.lane} · ${h.status} ${h.text.slice(0, 80)}`; return }
  }
  const input = cookie ? (await cookieValuePrefix(cookieName.value, key.value)) + plain.value : plain.value
  const e = await encrypt(input, key.value, cipher.value, cookie ? false : serialize.value)
  plainShown.value = e.plaintext; token.value = e.token
}
async function doDecrypt() {
  if (!token.value || !key.value) return
  const cookie = mode.value === 'cookie'
  if (liveOn.value && !cookie) {
    const h = await lpost(dLane.value, dLane.value === 'go' ? 'crypt/decrypt' : 'crypt/decrypt', { payload: token.value.trim() })
    dFail.value = h ? '' : 'the stack did not answer, so the browser model was used instead'
    if (h) {
      dSeen.value = `${h.lane} · ${h.status}`; prefixNote.value = ''; if (!h.ok && !h.json?.error) dFail.value = `the ${h.lane} lane answered HTTP ${h.status}`
      const t = h.json?.text ?? h.json?.value
      dec.value = h.ok && t !== undefined ? ({ ok: true, plaintext: String(t), value: t } as any) : ({ ok: false, error: h.json?.error ?? h.text.slice(0, 120) } as any)
      return
    }
  }
  const r = await decrypt(token.value, key.value, cipher.value, cookie ? false : serialize.value)
  dec.value = r; prefixNote.value = ''
  if (r.ok && cookie) {
    const want = await cookieValuePrefix(cookieName.value, key.value)
    const t = String(r.value)
    prefixNote.value = t.startsWith(want) ? 'valid' : 'invalid'
  }
}
onMounted(async () => { key.value = randomAppKey(); other.value = randomAppKey(); await doEncrypt(); await doDecrypt(); ready.value = true })
watch(liveOn, (v) => v && ready.value && doEncrypt())
watch([plain, cipher, serialize, mode, cookieName, eLane], () => ready.value && later(doEncrypt))
watch(key, () => ready.value && doEncrypt())
watch([plain, cipher, serialize, mode, cookieName, eLane, dLane, key], () => { if (ready.value) acted.value = true }, { flush: 'sync' })
const take = computed(() => {
  if (!acted.value) return ''
  if (eFail.value && liveOn.value) return `The request failed: ${eFail.value}.`
  if (dFail.value && liveOn.value) return `The request failed: ${dFail.value}.`
  const d = dec.value
  if (!d) return ''
  const where = liveOn.value && mode.value !== 'cookie' ? ` on the ${dLane.value} lane` : ' in your browser'
  if (d.ok) return `Decrypted${where}: the lock check passed and the message came back as “${String(d.value)}”.` + (prefixNote.value === 'invalid' ? ' But the cookie prefix does not match this cookie name, so Laravel would throw the cookie away.' : '')
  return `Decryption failed${where}: ${String(d.error).replace(/[.\s]+$/, '')}. The data was changed or the key is wrong, so nothing was read.`
})
watch([token, cipher, serialize, mode, cookieName, dLane], () => ready.value && later(doDecrypt), { flush: 'post' })

const info = computed(() => {
  try {
    const p = JSON.parse(atob(token.value.trim()))
    const n = (s: string) => { try { return unb64(s).length } catch { return 0 } }
    return { ok: true, rows: [
      ['iv', p.iv, `${n(p.iv)} bytes`], ['value', p.value, `${n(p.value)} bytes`],
      ['mac', p.mac || '(empty, GCM)', p.mac ? `${p.mac.length / 2} bytes hmac-sha256(iv.value)` : ''], ['tag', p.tag || '(empty, CBC)', p.tag ? `${n(p.tag)} bytes GCM auth tag` : ''],
    ] as string[][] }
  } catch { return { ok: false, rows: [] as string[][] } }
})
function mut(fn: (p: any) => void) { try { const p = JSON.parse(atob(token.value.trim())); fn(p); token.value = btoa(JSON.stringify(p)) } catch { /* ignore */ } }
const flip = (s: string) => { const b = unb64(s); b[0] ^= 1; return b64(b) }
const tamperValue = () => mut((p) => (p.value = flip(p.value)))
const tamperMac = () => mut((p) => { if (p.mac) p.mac = (p.mac[0] === '0' ? '1' : '0') + p.mac.slice(1); else p.tag = flip(p.tag) })
const tamperIv = () => mut((p) => (p.iv = flip(p.iv)))
async function wrongKey() { const old = key.value; key.value = other.value; other.value = old; await new Promise((r) => setTimeout(r, 30)); token.value = token.value; await doDecrypt(); key.value = old; other.value = key.value }
async function wrongKeyDecrypt() { const e = await encrypt(plain.value, other.value, cipher.value, serialize.value); token.value = e.token }

const presets = [{ id: 'cbc', label: 'CBC + serialize' }, { id: 'gcm', label: 'GCM' }, { id: 'raw', label: 'encryptString (no serialize)' }, { id: 'cookie', label: 'session cookie' }, { id: 'tamper', label: 'tampered ciphertext' }, { id: 'key', label: 'wrong APP_KEY' }]
async function pick(p: { id: string }) {
  acted.value = true; preset.value = p.id
  if (p.id !== 'cookie') mode.value = 'value'
  if (p.id === 'cbc') { cipher.value = 'AES-256-CBC'; serialize.value = true }
  if (p.id === 'gcm') { cipher.value = 'AES-256-GCM'; serialize.value = true }
  if (p.id === 'raw') { cipher.value = 'AES-256-CBC'; serialize.value = false }
  if (p.id === 'cookie') { mode.value = 'cookie'; cipher.value = 'AES-256-CBC'; plain.value = 'Zt3k9sD0aXq7LmP2wYcVnB8uR1eHgJf4oIyTa6Ks' }
  await new Promise((r) => setTimeout(r, 60))
  await doEncrypt(); await new Promise((r) => setTimeout(r, 30))
  if (p.id === 'tamper') tamperValue()
  if (p.id === 'key') await wrongKeyDecrypt()
}
async function reset() { acted.value = false; hActed.value = false; hLive.value = ''; eFail.value = ''; dFail.value = ''; mode.value = 'value'; cipher.value = 'AES-256-CBC'; serialize.value = true; plain.value = 'hello from the rust lane'; cookieName.value = 'laravel_session'; preset.value = ''; key.value = randomAppKey(); other.value = randomAppKey() }

const code = computed(() => {
  const cookie = mode.value === 'cookie'
  return [
    { id: 'php', label: 'PHP', lane: 'php', code: cookie ? `// EncryptCookies (Laravel 11/12): value = hmac_sha1(name.'v2', key).'|'.value\n$token = Crypt::encryptString(CookieValuePrefix::create('${cookieName.value}', Crypt::getKey()).$value);` : serialize.value ? `$token = Crypt::encrypt('${plain.value.replace(/'/g, "\\'")}');   // serialize() first\n$value = Crypt::decrypt($token);` : `$token = Crypt::encryptString('${plain.value.replace(/'/g, "\\'")}');\n$value = Crypt::decryptString($token);` },
    { id: 'rust', label: 'Rust', lane: 'rust', code: `use laneshift::Crypt;\n\nlet token = Crypt::${serialize.value && !cookie ? 'encrypt' : 'encrypt_string'}(${JSON.stringify(plain.value)})?;\nlet value = Crypt::${serialize.value && !cookie ? 'decrypt' : 'decrypt_string'}(&token)?; // ${cipher.value}, APP_KEY + APP_PREVIOUS_KEYS` },
    { id: 'go', label: 'Go', lane: 'go', code: `token, err := laneshift.Crypt.${serialize.value && !cookie ? 'Encrypt' : 'EncryptString'}(${JSON.stringify(plain.value)})\nvalue, err := laneshift.Crypt.${serialize.value && !cookie ? 'Decrypt' : 'DecryptString'}(token) // ${cipher.value}` },
  ]
})
const tab = ref('php')

/* ---------------- Hash anatomy ---------------- */
const HASHES: Record<string, string> = {
  b12: '$2y$12$q9tV3n8s0Xk1Zl2mYh7uPeJb6W4aR5cD8fGoH1iK3lM9nO0pQ2rS6',
  b10: '$2y$10$Yb3kP9xW1sQ7vN5mC2aZ8uLd4EoH6tR0jF3gB1iKyM7nV9pA5cXq2',
  b2a: '$2a$12$Yb3kP9xW1sQ7vN5mC2aZ8uLd4EoH6tR0jF3gB1iKyM7nV9pA5cXq2',
  argon: '$argon2id$v=19$m=65536,t=4,p=1$c29tZXNhbHRzb21l$Rk9RbWt6N0g0cE5sWXZ3dEJxM1pLUnNhOGNEZjJHaEk',
  argonOld: '$argon2id$v=19$m=19456,t=2,p=1$c29tZXNhbHRzb21l$Rk9RbWt6N0g0cE5sWXZ3dEJxM1pLUnNhOGNEZjJHaEk',
}
const hash = ref(HASHES.b12), cost = ref(12), hPreset = ref('b12')
const aMem = ref(65536), aTime = ref(4), aThr = ref(1)
const BC = /^\$(2[aby])\$(\d{2})\$([./A-Za-z0-9]{22})([./A-Za-z0-9]{31})$/
const ph = computed(() => {
  const h = hash.value.trim()
  const m = BC.exec(h)
  if (m) { const c = Number(m[2]); return { kind: 'bcrypt' as const, parts: [['$' + m[1] + '$', 'algo', 'a'], [m[2], 'cost', 'c'], ['$', '', ''], [m[3], 'salt (22)', 's'], [m[4], 'hash (31)', 'h']], rehash: c !== cost.value, note: `${2 ** c} rounds (2^${c}); HASH_COST=${cost.value}`, ok: c >= 4 && c <= 31 } }
  const a = /^\$argon2(id|i|d)\$v=(\d+)\$m=(\d+),t=(\d+),p=(\d+)\$([A-Za-z0-9+/]+)\$([A-Za-z0-9+/]+)$/.exec(h)
  if (a) { const mem = +a[3], t = +a[4], p = +a[5]; return { kind: 'argon2' as const, parts: [['$argon2' + a[1] + '$', 'algo', 'a'], ['v=' + a[2], 'version', 'c'], ['m=' + mem + ',t=' + t + ',p=' + p, 'memory KiB, passes, lanes', 'n'], ['$' + a[6], 'salt', 's'], ['$' + a[7], 'hash', 'h']], rehash: a[1] !== 'id' || mem !== aMem.value || t !== aTime.value || p !== aThr.value, note: `${(mem / 1024).toFixed(0)} MiB, ${t} passes, ${p} lane(s)`, ok: a[1] === 'id' } }
  return null
})
function pickHash(id: string) { hPreset.value = id; hash.value = HASHES[id]; hActed.value = true; hLive.value = '' }
const hOut = ref(''), hMs = ref(''), hSeen = ref(''), hLive = ref(''), hActed = ref(false)
async function liveMake() {
  const h = await lpost(hLane.value, hLane.value === 'go' ? 'hash' : 'hash/make', { plain: plain.value })
  if (!h) { hLive.value = 'The request failed: the stack did not answer.'; return }
  hLive.value = h.json?.hash ? `The ${h.lane} lane made a new hash from the plaintext above in ${Math.round(h.json.ms ?? h.ms)}ms; it is in the box below.` : `The request failed: the ${h.lane} lane answered HTTP ${h.status}.`
  hSeen.value = `make on ${h.lane} · ${h.status}`; if (h.json?.hash) { hash.value = h.json.hash; hPreset.value = ''; hMs.value = h.json.ms ? ` · ${Math.round(h.json.ms)}ms` : ` · ${h.ms}ms` } else hMs.value = ' ' + h.text.slice(0, 100)
}
async function liveCheck() {
  const h = await lpost(cLane.value, cLane.value === 'go' ? 'hash/check' : 'hash/check', { plain: plain.value, hash: hash.value, hashed: hash.value })
  if (!h) { hLive.value = 'The request failed: the stack did not answer.'; return }
  const j = h.json ?? {}
  const m = j.check ?? j.match
  hLive.value = h.ok ? `The ${h.lane} lane says the plaintext ${m ? 'matches' : 'does not match'} this hash; needs_rehash is ${j.needs_rehash}.` : `The request failed: the ${h.lane} lane answered HTTP ${h.status}.`
  hOut.value = h.ok ? `${h.lane}: Hash::check → ${j.check ?? j.match}, needs_rehash → ${j.needs_rehash}` : `${h.lane}: ${h.status} ${j.error ?? h.text.slice(0, 100)}`
}
const hTake = computed(() => hLive.value || (!hActed.value ? '' : ph.value ? `This is a ${ph.value.kind} hash (${ph.value.note}). needs_rehash is ${ph.value.rehash}: ${ph.value.rehash ? 'Laravel would want to hash it again with the current settings.' : 'its settings already match the current ones.'}` : 'This text is not a bcrypt or argon2id hash, so there is nothing to take apart.'))
const hAnn = computed(() => (ph.value ? `${ph.value.kind} hash, needs_rehash ${ph.value.rehash}` : 'not a recognised hash'))
const ann = computed(() => (dec.value ? (dec.value.ok ? 'Decrypted' : 'Decrypt failed: ' + dec.value.error) : '') + '. ' + hAnn.value)
</script>

<template>
  <WidgetFrame title="Lock a message, then break the lock" goal="Type a message: it is locked (encrypted) below. Press a “flip” button to damage the locked text and see that opening it now fails. The lower half shows how a password hash is put together." :announce="ann" :live="st" @reset="reset">
    <Presets v-model="preset" :items="presets" label="encrypt" @pick="pick" />
    <div v-if="liveOn" class="wg-row">
      <label class="wg-check"><span class="wg-label">encrypt on</span><Select v-model="eLane" aria-label="encrypt lane"><option>php</option><option>rust</option><option>go</option></Select></label>
      <label class="wg-check"><span class="wg-label">decrypt on</span><Select v-model="dLane" aria-label="decrypt lane"><option>php</option><option>rust</option><option>go</option></Select></label>
      <span v-if="eSeen" class="wg-dim">encrypt: <LanePill :lane="(eSeen.split(' ')[0] as any)" /> {{ eSeen.split(' · ').slice(1).join(' · ') }}</span>
      <span v-if="dSeen" class="wg-dim">decrypt: <LanePill :lane="(dSeen.split(' ')[0] as any)" /> {{ dSeen.split(' · ').slice(1).join(' · ') }}</span>
      <span v-if="mode === 'cookie'" class="wg-hint">cookie mode has no endpoint: it runs in the browser model</span>
    </div>
    <div class="wg-two">
      <div style="display:grid;gap:8px;align-content:start">
        <label class="wg-label" for="ch-pl">{{ mode === 'cookie' ? 'cookie value (session id)' : 'plaintext' }}</label>
        <input id="ch-pl" v-model="plain" class="wg-input" spellcheck="false" autocomplete="off" />
        <label v-if="mode === 'cookie'" class="wg-label" for="ch-cn">cookie name (part of the HMAC prefix)</label>
        <input v-if="mode === 'cookie'" id="ch-cn" v-model="cookieName" class="wg-input" spellcheck="false" />
        <div class="wg-row">
          <label class="wg-sr" for="ch-ci">Cipher</label>
          <Select id="ch-ci" v-model="cipher"><option>AES-256-CBC</option><option>AES-128-CBC</option><option>AES-256-GCM</option><option>AES-128-GCM</option></Select>
          <label v-if="mode === 'value'" class="wg-check"><input v-model="serialize" type="checkbox" /> serialize (encrypt vs encryptString)</label>
          <label class="wg-check"><input v-model="mode" type="checkbox" true-value="cookie" false-value="value" /> Laravel cookie</label>
        </div>
        <label v-if="!liveOn || mode === 'cookie'" class="wg-label" for="ch-key">APP_KEY{{ liveOn ? ' (browser model)' : '' }}</label>
        <input v-if="!liveOn || mode === 'cookie'" id="ch-key" v-model="key" class="wg-input" spellcheck="false" style="font-size:11px" />
        <span v-else class="wg-hint">the key is the stack's APP_KEY (HMAC-derived for this open demo endpoint, never the real key)</span>
        <span class="wg-label">serialized plaintext fed to AES</span>
        <code class="wg-hint" style="overflow-wrap:anywhere">{{ plainShown }}</code>
      </div>
      <div style="display:grid;gap:8px;align-content:start">
        <label class="wg-label" for="ch-tok">payload (base64 of {iv,value,mac,tag}), editable</label>
        <textarea id="ch-tok" v-model="token" class="wg-text" @input="acted = true" rows="5" spellcheck="false" style="font-size:11px;overflow-wrap:anywhere" />
        <div class="wg-row">
          <button class="wg-btn sm" @click="acted = true; doEncrypt()">new IV</button>
          <button class="wg-btn sm" @click="acted = true; tamperValue()">flip a ciphertext bit</button>
          <button class="wg-btn sm" @click="acted = true; tamperIv()">flip an IV bit</button>
          <button class="wg-btn sm" @click="acted = true; tamperMac()">{{ cipher.endsWith('GCM') ? 'flip tag' : 'flip mac' }}</button>
          <button class="wg-btn sm" @click="acted = true; wrongKeyDecrypt()">encrypt with another key</button>
        </div>
      </div>
    </div>
    <div class="wg-flow stack">
      <LaneBox :lane="liveOn ? eLane : 'php'" :title="liveOn ? eLane : 'laravel'" sub="Crypt::encrypt" :on="!!dec?.ok" />
      <PacketLine lane="proxy" :on="!!dec?.ok" :fire="token.length" />
      <LaneBox :lane="liveOn ? dLane : 'rust'" :title="liveOn ? dLane : 'lane'" :on="!!dec?.ok" :off="!dec?.ok" :sub="dec ? (dec.ok ? 'decrypted' : dec.error) : '…'" />
    </div>
    <div class="wg-two">
      <div class="wg-log" aria-label="Payload breakdown">
        <dl class="wg-kv"><template v-for="r in info.rows" :key="r[0]"><dt>{{ r[0] }}</dt><dd><code style="font-size:11px"><Hl :text="r[1]" /></code><br /><span class="wg-dim">{{ r[2] }}</span></dd></template></dl>
        <span v-if="!info.ok" class="wg-bad">payload is not base64 JSON</span>
      </div>
      <div class="wg-log" aria-label="Decrypt result">
        <template v-if="dec">
          <p v-if="dec.ok" class="wg-ok" style="margin:0">✓ MAC / tag verified, decrypted</p>
          <p v-else class="wg-bad" style="margin:0">✗ DecryptException: {{ dec.error }}</p>
          <dl v-if="dec.ok" class="wg-kv" style="margin-top:6px"><dt>plaintext</dt><dd><code><Hl lang="php" :text="dec.plaintext" /></code></dd><dt>value</dt><dd><code><Hl lang="json" :text="JSON.stringify(dec.value)" /></code></dd>
            <template v-if="prefixNote"><dt>cookie prefix</dt><dd :class="prefixNote === 'valid' ? 'wg-ok' : 'wg-bad'">{{ prefixNote === 'valid' ? 'hmac_sha1(name+v2) matches, cookie accepted' : 'prefix does not match this cookie name: cookie is discarded' }}</dd></template></dl>
        </template>
      </div>
    </div>
    <Takeaway :text="take" />
    <CodeOut v-model="tab" :tabs="code" copy-label="copy as code" />

    <hr style="border:0;border-top:1px solid var(--border);margin:6px 0" />
    <Presets v-model="hPreset" :items="[{ id: 'b12', label: 'bcrypt cost 12' }, { id: 'b10', label: 'bcrypt cost 10' }, { id: 'b2a', label: '$2a$ legacy' }, { id: 'argon', label: 'argon2id default' }, { id: 'argonOld', label: 'argon2id weaker' }]" label="hash" @pick="pickHash($event.id)" />
    <div v-if="liveOn" class="wg-row">
      <label class="wg-check"><span class="wg-label">Hash::make on</span><Select v-model="hLane" aria-label="hash make lane"><option>php</option><option>rust</option><option>go</option></Select></label>
      <button type="button" class="wg-btn sm" @click="liveMake">make (plaintext above)</button>
      <label class="wg-check"><span class="wg-label">Hash::check on</span><Select v-model="cLane" aria-label="hash check lane"><option>php</option><option>rust</option><option>go</option></Select></label>
      <button type="button" class="wg-btn sm" @click="liveCheck">check</button>
      <span class="wg-dim">{{ hSeen }}{{ hMs }}</span>
      <span v-if="hOut" class="wg-ok">{{ hOut }}</span>
    </div>
    <label class="wg-label" for="ch-h">Hash::check anatomy (paste a hash)</label>
    <input id="ch-h" v-model="hash" class="wg-input" spellcheck="false" style="font-size:11.5px" @input="hActed = true; hLive = ''" />
    <Takeaway :text="hTake" />
    <div v-if="ph" class="wg-log">
      <div style="display:flex;flex-wrap:wrap;gap:2px 0;overflow-wrap:anywhere">
        <span v-for="(p, i) in ph.parts" :key="i" :style="{ color: { a: 'var(--signal-ink)', c: 'var(--warn)', s: 'var(--lane-go)', h: 'var(--lane-php)', n: 'var(--warn)', '': 'var(--muted-foreground)' }[p[2]] }" :title="p[1]">{{ p[0] }}</span>
      </div>
      <div class="wg-hint" style="margin-top:4px"><template v-for="p in ph.parts.filter((x) => x[1])" :key="p[1]">{{ p[1] }} · </template></div>
      <div class="wg-row" style="margin-top:6px">
        <span v-if="ph.kind === 'bcrypt'" class="wg-row"><label class="wg-label" for="ch-cost">HASH_COST</label><input id="ch-cost" v-model.number="cost" type="number" min="4" max="31" class="wg-input" style="width:72px" /></span>
        <span v-else class="wg-row"><label class="wg-label" for="ch-am">m</label><input id="ch-am" v-model.number="aMem" type="number" class="wg-input" style="width:90px" /><label class="wg-label" for="ch-at">t</label><input id="ch-at" v-model.number="aTime" type="number" class="wg-input" style="width:60px" /><label class="wg-label" for="ch-ap">p</label><input id="ch-ap" v-model.number="aThr" type="number" class="wg-input" style="width:60px" /></span>
        <span class="wg-dim">{{ ph.note }}</span>
        <span :class="ph.rehash ? 'wg-warn' : 'wg-ok'">needs_rehash → {{ ph.rehash }}</span>
      </div>
      <p class="wg-hint" style="margin:6px 0 0">Honest note: bcrypt and argon2id are deliberately slow KDFs, so this panel only parses the hash. <code>Hash::check</code> runs in the lane ({{ ph.kind === 'bcrypt' ? '$2y$, $2a$, $2b$ accepted' : 'argon2id accepted' }}); <code>Hash::make</code> emits <code>$2y$</code> at HASH_COST.</p>
    </div>
    <p v-else class="wg-bad wg-hint">Not a bcrypt ($2y$/$2a$/$2b$ + cost + 53 chars) or argon2id hash.</p>
  </WidgetFrame>
</template>
