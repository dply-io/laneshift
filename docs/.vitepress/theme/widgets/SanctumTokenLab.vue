<script setup lang="ts">
// PersonalAccessToken::findToken + Sanctum guard rules (go/sanctum.go, crates/laneshift/src/sanctum.rs).
import { computed, onMounted, ref, watch } from 'vue'
import { useLive } from './kit/live'
import { lh } from './kit/csrf'
import { crc32, hashEquals, randStr, sha256hex } from './kit/util'

type Step = { ok: boolean; t: string }
const USER_MODEL = 'App\\Models\\User'
const mint = () => { const e = randStr(40); return { id: 1 + Math.floor(Math.random() * 90), entropy: e, crc: crc32(e).toString(16).padStart(8, '0') } }
// fixed first token, so the server HTML and the first client render agree; the buttons mint random ones
const first = 'kXVnzlhiWcryAeJDB9TQbqAhAr2eG043y16uiKEG'
const tok = ref({ id: 15, entropy: first, crc: crc32(first).toString(16).padStart(8, '0') })
const secret = computed(() => tok.value.entropy + tok.value.crc)
const plain = computed(() => `${tok.value.id}|${secret.value}`)
const rowHash = ref('')
const mode = ref<'valid' | 'tampered' | 'bare' | 'wrong-id' | 'none' | 'custom'>('valid')
const custom = ref('')
const abilities = ref<string[]>(['orders:read'])
const ALL = ['orders:read', 'orders:write', 'admin', 'export']
const wildcard = ref(false)
const need = ref('orders:read')
const expiration = ref(0)        // sanctum.expiration minutes (0 = null)
const ageMin = ref(5)            // created_at age
const expiresAt = ref<'none' | 'future' | 'past'>('none')
const rowType = ref(USER_MODEL)
const preset = ref('')
const fire = ref(0)
const res = ref<{ status: number; body: string; steps: Step[] }>({ status: 0, body: '', steps: [] })
// live mode: PHP mints a real row in personal_access_tokens (the demo app has no Sanctum), then the rust / go lane verifies the Bearer token for real
const { st, call } = useLive()
const liveOn = computed(() => st.value.mode === 'live')
const lane = ref<'rust' | 'go'>('rust')
const mintedBy = ref(''), needLogin = ref(false) // minting needs a signed-in visitor
const seen = ref(''), src = ref<'live' | 'browser'>('browser'), liveErr = ref('')
let seq = 0, eseq = 0
let minting: Promise<void> | undefined
const mintLive = () => (minting = doMint())
async function doMint() {
  const my = ++seq
  const h = await call('/lane/php/widgets/sanctum/mint', { json: { abilities: rowAbilities.value, tokenable_type: rowType.value, expires_minutes: expiresAt.value === 'none' ? null : expiresAt.value === 'future' ? 1440 : -60 }, headers: await lh('php') })
  needLogin.value = h?.status === 401
  const t: string | undefined = h?.json?.token
  if (!t || my !== seq) return
  const [id, sec] = [t.slice(0, t.indexOf('|')), t.slice(t.indexOf('|') + 1)]
  mintedBy.value = `${h!.lane} · ${h!.status} · id ${id}`
  tok.value = { id: +id, entropy: sec.slice(0, 40), crc: sec.slice(40) }
  rowHash.value = await sha256hex(sec)
}
async function evaluateLive() {
  const me = ++eseq
  await minting
  const s = sent.value.trim()
  const path = lane.value === 'rust' ? `/lane/rust/protected${need.value ? '?ability=' + encodeURIComponent(need.value) : ''}` : need.value === 'export' ? '/lane/go/me/export' : '/lane/go/me'
  const h = await call(path, { headers: s ? { Authorization: 'Bearer ' + s } : {} })
  if (!h) { liveErr.value = st.value.why; return false }
  if (me !== eseq) return true // a newer evaluation owns the result
  const keep = ['x-laneshift-lane', 'x-laneshift-request-id', 'www-authenticate']
  res.value = { status: h.status, body: h.text.trim().slice(0, 400), steps: [
    { ok: h.status < 400, t: `GET ${path}  ${s ? 'Authorization: Bearer ' + s.slice(0, 12) + '…' : '(no Authorization header)'}` },
    { ok: true, t: `answered by the ${h.lane} lane in ${h.ms}ms (X-Laneshift-Lane: ${h.lane})` },
    ...keep.filter((k) => h.headers[k] && k !== 'x-laneshift-lane').map((k) => ({ ok: true, t: `${k}: ${h.headers[k]}` })),
    ...(lane.value === 'go' && need.value && need.value !== 'export' ? [{ ok: true, t: `note: the go demo route only checks ability "export"; "${need.value}" is not enforced there` }] : []),
  ] }
  seen.value = h.lane; src.value = 'live'; liveErr.value = ''; fire.value++
  return true
}

const sent = computed(() => {
  switch (mode.value) {
    case 'valid': return plain.value
    case 'tampered': return `${tok.value.id}|${secret.value.slice(0, -1)}${secret.value.endsWith('0') ? '1' : '0'}`
    case 'bare': return secret.value
    case 'wrong-id': return `${tok.value.id + 1}|${secret.value}`
    case 'none': return ''
    default: return custom.value
  }
})
const sentInput = computed({ get: () => sent.value, set: (v: string) => { custom.value = v; mode.value = 'custom' } })
const rowAbilities = computed(() => (wildcard.value ? ['*'] : abilities.value))
const now = Date.now()
const iso = (ms: number) => new Date(ms).toISOString().slice(0, 19).replace('T', ' ')
const row = computed(() => ({
  id: tok.value.id, tokenable_type: rowType.value, tokenable_id: 7, name: 'cli', token: rowHash.value,
  abilities: JSON.stringify(rowAbilities.value), last_used_at: null as string | null,
  expires_at: expiresAt.value === 'none' ? null : iso(now + (expiresAt.value === 'future' ? 86400e3 : -3600e3)), created_at: iso(now - ageMin.value * 60e3),
}))

async function evaluate() {
  if (liveOn.value && (await evaluateLive())) return
  const steps: Step[] = [], s = sent.value.trim()
  const done = (status: number, body: string) => { src.value = 'browser'; res.value = { status, body, steps }; fire.value++ }
  const bad = (t: string) => { steps.push({ ok: false, t }); return done(401, '{"message":"Unauthenticated."}') }
  if (!s) return bad('no Authorization: Bearer header → no token, no session → guest')
  steps.push({ ok: true, t: `bearer token: ${s.length} chars` })
  let want: string, matched = true
  const i = s.indexOf('|')
  if (i >= 0) {
    const id = s.slice(0, i), sec = s.slice(i + 1)
    if (!/^\d+$/.test(id)) return bad(`id "${id}" is not digits → rejected`)
    if (!sec) return bad('empty secret → rejected')
    steps.push({ ok: true, t: `split at "|": id=${id}, secret=${sec.length} chars` })
    want = await sha256hex(sec)
    steps.push({ ok: true, t: `sha256(secret) = ${want.slice(0, 16)}…` })
    matched = +id === row.value.id
    steps.push({ ok: matched, t: matched ? `SELECT … FROM personal_access_tokens WHERE id = ${id} → 1 row` : `SELECT … WHERE id = ${id} → no rows` })
    if (!matched) return bad('token not found')
    const eq = hashEquals(row.value.token, want)
    steps.push({ ok: eq, t: `hash_equals(row.token, sha256(secret)) → ${eq}` })
    if (!eq) return bad('hash mismatch → rejected')
  } else {
    want = await sha256hex(s)
    steps.push({ ok: true, t: `no "|": look up by hash, sha256(token) = ${want.slice(0, 16)}…` })
    const eq = hashEquals(row.value.token, want)
    steps.push({ ok: eq, t: `SELECT … WHERE token = '${want.slice(0, 12)}…' → ${eq ? '1 row' : 'no rows'}` })
    if (!eq) return bad('token not found')
  }
  const r = row.value
  if (expiration.value > 0) {
    const old = ageMin.value >= expiration.value
    steps.push({ ok: !old, t: `sanctum.expiration = ${expiration.value} min; created ${ageMin.value} min ago → ${old ? 'too old' : 'fresh'}` })
    if (old) return bad('expired by sanctum.expiration')
  }
  if (r.expires_at) {
    const past = expiresAt.value === 'past'
    steps.push({ ok: !past, t: `expires_at ${r.expires_at} → ${past ? 'isPast()' : 'in the future'}` })
    if (past) return bad('token expired')
  }
  const typeOk = r.tokenable_type === USER_MODEL
  steps.push({ ok: typeOk, t: `tokenable_type ${r.tokenable_type} ${typeOk ? '==' : '≠'} sanctum.user_model` })
  if (!typeOk) return bad('wrong tokenable_type → rejected')
  steps.push({ ok: true, t: 'authenticated; UPDATE last_used_at = now()' })
  const ab = rowAbilities.value
  if (need.value) {
    const can = ab.includes('*') || ab.includes(need.value)
    steps.push({ ok: can, t: `middleware abilities:${need.value} — token abilities ${JSON.stringify(ab)} → ${can ? 'allowed' : 'denied'}` })
    if (!can) return done(403, '{"message":"Invalid ability provided."}')
  }
  done(200, `{"user_id":${r.tokenable_id}}`)
}
watch([rowHash, sent, abilities, wildcard, need, expiration, ageMin, expiresAt, rowType, lane], evaluate, { deep: true })
watch([abilities, wildcard, expiresAt, rowType, liveOn], () => liveOn.value && mintLive(), { deep: true })
watch(secret, async () => { rowHash.value = await sha256hex(secret.value) }, { immediate: false })
onMounted(async () => { rowHash.value = await sha256hex(secret.value) })

const P = [
  { id: 'valid', label: 'valid token' }, { id: 'tampered', label: 'tampered secret' }, { id: 'bare', label: 'bare token (by hash)' }, { id: 'wrong-id', label: 'wrong id' },
  { id: 'none', label: 'no header' }, { id: 'expired', label: 'expires_at past' }, { id: 'aged', label: 'sanctum.expiration' }, { id: 'type', label: 'other tokenable_type' },
  { id: 'ability', label: 'missing ability (403)' }, { id: 'star', label: 'ability *' },
]
function apply(id: string) {
  reset(true); preset.value = id
  if (['tampered', 'bare', 'wrong-id', 'none'].includes(id)) mode.value = id as any
  if (id === 'expired') expiresAt.value = 'past'
  if (id === 'aged') { expiration.value = 60; ageMin.value = 4320 }
  if (id === 'type') rowType.value = 'App\\Models\\Admin'
  if (id === 'ability') need.value = 'orders:write'
  if (id === 'star') { wildcard.value = true; need.value = 'admin' }
}
async function reset(keep = false) {
  mode.value = 'valid'; custom.value = ''; abilities.value = ['orders:read']; wildcard.value = false; need.value = 'orders:read'
  expiration.value = 0; ageMin.value = 5; expiresAt.value = 'none'; rowType.value = USER_MODEL
  if (!keep) { preset.value = ''; tok.value = mint(); rowHash.value = await sha256hex(secret.value) }
}
const remint = async () => { if (liveOn.value) { mode.value = 'valid'; return mintLive() } tok.value = mint(); mode.value = 'valid'; rowHash.value = await sha256hex(secret.value) }
const code = computed(() => [
  { id: 'curl', label: 'curl', code: `curl -i http://localhost:8080/api/orders \\\n  -H 'Authorization: Bearer ${sent.value}'\n` },
  { id: 'sql', label: 'row', code: `INSERT INTO personal_access_tokens\n  (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at)\nVALUES\n  (${row.value.id}, '${row.value.tokenable_type.replace(/\\/g, '\\\\')}', 7, 'cli',\n   '${row.value.token}',\n   '${row.value.abilities}', ${row.value.expires_at ? `'${row.value.expires_at}'` : 'NULL'}, '${row.value.created_at}');\n` },
  { id: 'rust', label: 'rust', lane: 'rust', code: `let token = Sanctum::authenticate(&request).await?;   // 401 {"message":"Unauthenticated."}\nif !token.can("${need.value || 'orders:read'}") { /* 403 {"message":"Invalid ability provided."} */ }\n// or: sanctum.middleware(&["${need.value || 'orders:read'}"])\n` },
  { id: 'go', label: 'go', lane: 'go', code: `mux.Handle("/api/orders", sanctum.Middleware("${need.value || 'orders:read'}")(h))\n// token := laneshift.TokenFromContext(r.Context())\n` },
])
const take = computed(() => {
  const x = res.value; if (!x.status) return ''
  const who = src.value === 'live' ? `The ${seen.value} lane answered` : 'Worked out in your browser'
  const why = x.steps.filter((s) => !s.ok).map((s) => s.t).pop()
  const body = x.body ? ` (${x.body.replace(/\s+/g, ' ').slice(0, 120)})` : ''
  const err = src.value === 'browser' && liveOn.value && liveErr.value ? ` The request failed: ${liveErr.value}, so this is the in-browser copy.` : ''
  if (x.status === 200) return `${who}: the token was accepted, HTTP 200${body}.${err}`
  if (x.status === 403) return `${who}: the token is real, but it lacks the ability this route needs, HTTP 403${body}.${err}`
  if (x.status === 401) return `${who}: the token was rejected, HTTP 401${why && src.value === 'browser' ? ' (' + why + ')' : body}.${err}`
  return `${who}: HTTP ${x.status}${body}.${err}`
})
const ann = computed(() => (res.value.status ? `HTTP ${res.value.status} ${res.value.body}` : ''))
</script>

<template>
  <WidgetFrame title="Check an API token" goal="Edit the token or the saved token row, or pick an example, and see whether the server lets the request in (200), asks you to log in (401) or says the token is not allowed to do this (403)." :announce="ann" :live="st" @reset="reset()">
    <Presets v-model="preset" :items="P" label="try" @pick="apply($event.id)" />
    <div>
      <label class="wg-label" for="st-t">Authorization: Bearer</label>
      <div class="wg-row">
        <input id="st-t" v-model="sentInput" class="wg-input grow" spellcheck="false" autocomplete="off" />
        <button type="button" class="wg-btn sm" @click="remint">mint new</button>
      </div>
      <p v-if="liveOn" class="wg-hint">live: <b>{{ needLogin ? 'not signed in' : mintedBy || 'minting…' }}</b> <template v-if="needLogin"><a href="/login" target="_self">Sign in to the demo</a> (demo@example.com / password), then press “mint new”.</template><template v-else>(PHP inserted the row and returned the token)</template>; the Bearer header below goes to the lane you pick. Edit the token or pick a preset to see the real 401 / 403.</p>
      <p class="wg-hint" style="word-break:break-all">anatomy: <code class="wg-ok">{{ tok.id }}</code> | <code style="color:var(--t-n)">{{ tok.entropy }}</code><code style="color:var(--t-f)">{{ tok.crc }}</code> — id · 40 random chars · crc32b hex (a lane-minted token; <code>findToken</code> does not verify the checksum)</p>
    </div>
    <div class="wg-two">
      <div>
        <span class="wg-label">row in personal_access_tokens</span>
        <dl class="wg-kv">
          <dt>id</dt><dd>{{ row.id }}</dd>
          <dt>tokenable_type</dt><dd><Select v-model="rowType" aria-label="tokenable_type"><option :value="USER_MODEL">App\Models\User</option><option value="App\Models\Admin">App\Models\Admin</option></Select></dd>
          <dt>token</dt><dd><code>{{ row.token ? row.token.slice(0, 24) + '…' : '' }}</code> <span class="wg-dim">sha256(secret)</span></dd>
          <dt>abilities</dt>
          <dd><label class="wg-check"><input v-model="wildcard" type="checkbox" /> *</label>
            <label v-for="a in ALL" :key="a" class="wg-check" style="margin-left:8px"><input v-model="abilities" type="checkbox" :value="a" :disabled="wildcard" /> {{ a }}</label></dd>
          <dt v-if="!liveOn">created_at</dt><dd v-if="!liveOn">{{ ageMin }} min ago <input v-model.number="ageMin" type="range" min="0" max="10080" step="5" class="wg-range" aria-label="created minutes ago" /></dd>
          <dt>expires_at</dt><dd><Select v-model="expiresAt" aria-label="expires_at"><option value="none">NULL</option><option value="future">tomorrow</option><option value="past">1 hour ago</option></Select></dd>
        </dl>
        <div class="wg-row" style="margin-top:8px">
          <label v-if="liveOn" class="wg-check"><span class="wg-label">verify on</span> <Select v-model="lane" aria-label="lane"><option>rust</option><option>go</option></Select></label>
          <label v-if="!liveOn" class="wg-check"><span class="wg-label">sanctum.expiration</span> <input v-model.number="expiration" type="number" min="0" class="wg-input" style="width:80px" /> min (0 = null)</label>
          <label class="wg-check"><span class="wg-label">route needs</span> <Select v-model="need"><option value="">(none)</option><option v-for="a in ALL" :key="a">{{ a }}</option></Select></label>
        </div>
      </div>
      <div>
        <div class="wg-flow stack">
          <LaneBox lane="proxy" title="request" sub="Bearer …" on />
          <PacketLine :lane="liveOn ? lane : res.status === 200 ? 'go' : 'rust'" :fire="fire" on />
          <LaneBox :lane="liveOn ? lane : 'rust'" :title="liveOn ? lane : 'rust · go'" :sub="'HTTP ' + res.status" :on="res.status === 200" />
        </div>
        <ol class="wg-log" style="margin:8px 0 0;padding:8px 10px;list-style:none;max-height:none" aria-label="verification steps">
          <li v-for="(s, i) in res.steps" :key="i" class="wg-step" :class="s.ok ? 'ok' : 'bad'"><span class="ic">{{ s.ok ? '✓' : '✗' }}</span><span>{{ s.t }}</span></li>
        </ol>
        <p style="margin:8px 0 0"><b :class="res.status === 200 ? 'wg-ok' : 'wg-bad'">{{ res.status }}</b> <code><Hl :text="res.body" /></code></p>
      </div>
    </div>
    <Takeaway :text="take" />
    <CodeOut :tabs="code" copy-label="copy" />
  </WidgetFrame>
</template>

<style>
/* the frame body is a grid with an auto column: one long code line would stretch the whole widget */
.wg[aria-label="Check an API token"] > .wg-body { grid-template-columns: minmax(0, 1fr); }
</style>
