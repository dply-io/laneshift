<script setup lang="ts">
// The inertia-laravel 3.8 rules (Middleware::handle + PropsResolver + Response::toResponse) in kit/inertiaEngine.ts,
// checked against tests/Fixtures/inertia/*.json, is the static-hosting fallback. Online every panel is what the real engines answered:
// PHP (inertia-laravel) is the reference, the Rust and Go lanes (laneshift::inertia / laneshift.NewInertia) are compared with it.
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useLive } from './kit/live'
import { handle, type Cfg, type Req } from './kit/inertiaEngine'

const VERSION = 'b2c1d4e5f60718293a4b5c6d7e8f9012' // what the server's asset hash is (xxh128 of public/build/manifest.json, 32 hex)
const STALE = '0a1b2c3d4e5f60718293a4b5c6d7e8f9'
const method = ref('GET'), uri = ref('/users?page=1')
const xInertia = ref(true), ver = ref<'current' | 'stale' | 'none'>('current')
const partial = ref(false), partialComp = ref('Users/Index'), only = ref('users'), except = ref(''), reset = ref(''), onceLoaded = ref(false)
const errorBag = ref('')
const handler = ref<'auto' | 'render' | 'redirect' | 'fragment' | 'location' | 'empty'>('auto')
const sErrors = ref(false), sFlash = ref(false), sClear = ref(false), encrypt = ref(false), attrMode = ref(false), withReferer = ref(false)
const preset = ref('')

const PROPS = {
  users: { $: 'lazy', value: [{ id: 1, name: 'Ann' }, { id: 2, name: 'Bo' }] },
  title: 'Users',
  filters: { $: 'object', props: { q: '', page: 1 } },
  stats: { $: 'optional', value: { total: 2 } },
  revenue: { $: 'defer', value: 1200, group: 'slow' },
  notice: { $: 'always', value: 'always-on' },
  feed: { $: 'merge', value: [1, 2, 3] },
  plans: { $: 'once', value: ['free', 'pro'], as: 'plans-key' },
}
const SHARED = { auth: { $: 'object', props: { user: { $: 'lazy', value: { id: 7, name: 'Demo' } } } } }

const handlerKind = computed(() => handler.value !== 'auto' ? handler.value : method.value === 'GET' ? 'render' : 'redirect')
const request = computed<Req>(() => {
  const headers: Record<string, string> = {}
  if (xInertia.value) {
    headers['X-Inertia'] = 'true'
    if (ver.value !== 'none') headers['X-Inertia-Version'] = ver.value === 'current' ? VERSION : STALE
    if (partial.value) {
      headers['X-Inertia-Partial-Component'] = partialComp.value
      if (only.value) headers['X-Inertia-Partial-Data'] = only.value
      if (except.value) headers['X-Inertia-Partial-Except'] = except.value
      if (reset.value) headers['X-Inertia-Reset'] = reset.value
    }
    if (onceLoaded.value) headers['X-Inertia-Except-Once-Props'] = 'plans-key'
    if (errorBag.value) headers['X-Inertia-Error-Bag'] = errorBag.value
    headers['X-Requested-With'] = 'XMLHttpRequest'
    headers.Accept = 'text/html, application/xhtml+xml'
  }
  if (withReferer.value) headers.Referer = 'http://localhost/users'
  const session: any = {}
  if (sErrors.value) session.errors = { default: { name: ['The name field is required.', 'Too short.'], email: ['Bad email.'] } }
  if (sFlash.value) session.flash = { toast: { type: 'ok', text: 'Saved' } }
  if (sClear.value) session.clear_history = true
  return { method: method.value, uri: uri.value, headers, session }
})
const cfg = computed<Cfg>(() => ({
  component: 'Users/Index', version: VERSION, shared: SHARED, props: PROPS, encrypt_history: encrypt.value, page_mode: attrMode.value ? 'attribute' : 'script',
  respond: { render: undefined, redirect: handlerKind.value === 'redirect' ? '/users' : handlerKind.value === 'fragment' ? '/users#top' : undefined, location: handlerKind.value === 'location' ? 'https://example.com/away' : undefined, empty: handlerKind.value === 'empty' || undefined } as any,
}))
const local = computed(() => handle(cfg.value, request.value))

// Live: each lane's /lane/{lane}/widgets/inertia runs these inputs through its real Inertia engine (same fixed page) and returns what it would send.
const { st, call } = useLive()
type Real = { lane: string; status: number; headers: Record<string, string>; body: string; session?: unknown; diff: string[] }
const real = shallowRef<Real[]>([]), busy = ref(false)
const offline = computed(() => st.value.mode === 'simulated')
const canon = (v: any): string => Array.isArray(v) ? `[${v.map(canon)}]` : v && typeof v === 'object' ? `{${Object.keys(v).sort().map((k) => `${k}:${canon(v[k])}`)}}` : JSON.stringify(v)
const pageOf = (body: string) => { try { const m = body.match(/type="application\/json">(.*?)<\/script>/s); return JSON.parse(m ? m[1] : body) } catch { return undefined } }
let seq = 0, timer: ReturnType<typeof setTimeout> | undefined
async function run() {
  const mine = ++seq, out: Real[] = []
  busy.value = true
  const payload = { method: method.value, uri: uri.value, headers: request.value.headers, session: request.value.session, respond: cfg.value.respond, encrypt_history: encrypt.value, attribute: attrMode.value }
  for (const lane of ['php', 'rust', 'go']) {
    const h = await call(`/lane/${lane}/widgets/inertia`, { json: payload })
    if (!h || mine !== seq) break
    if (!h.json?.status) { out.push({ lane, status: h.status, headers: {}, body: h.text.slice(0, 300), diff: ['no answer'] }); continue }
    const r = h.json, want = out.find((x) => x.lane === 'php' && !x.diff.length)
    const diff = !want ? [] : [
      r.status !== want.status ? 'status' : '',
      r.status === 200 && want.headers['content-type'] !== r.headers['content-type'] ? 'content-type' : '', // lanes send no body, so no content-type, on 409s and redirects
      ...['x-inertia', 'x-inertia-location', 'x-inertia-redirect', 'x-inertia-version', 'location'].filter((k) => want.headers[k] !== r.headers[k]),
      pageOf(want.body) && canon(pageOf(r.body)) !== canon(pageOf(want.body)) ? 'page' : '',
    ].filter(Boolean)
    out.push({ lane, status: r.status, headers: r.headers, body: r.body, session: r.session, diff })
  }
  if (mine !== seq) return
  real.value = out
  busy.value = false
}
const rerun = () => { clearTimeout(timer); timer = setTimeout(run, 350) }
onMounted(() => { run(); watch(() => JSON.stringify([request.value, cfg.value, attrMode.value]), rerun) })
onBeforeUnmount(() => clearTimeout(timer))
const res = computed<{ status: number; headers: Record<string, string>; body: string; page?: any; session?: unknown }>(() => {
  if (offline.value) return local.value
  const p = real.value.find((r) => r.lane === 'php')
  return p ? { ...p, page: p.status === 200 ? pageOf(p.body) : undefined } : { status: 0, headers: {}, body: '' }
})
const realTabs = computed(() => real.value.map((r) => ({ id: r.lane, label: r.lane, lane: r.lane, code: `HTTP/1.1 ${r.status}\n${Object.entries(r.headers).map(([k, v]) => `${k}: ${v}`).join('\n')}\n\n${pretty(r.body).slice(0, 1500)}\n` })))
const realTab = ref('rust')

const pretty = (s: string) => { try { return JSON.stringify(JSON.parse(s), null, 2) } catch { return s } }
const reqText = computed(() => `${request.value.method} ${request.value.uri} HTTP/1.1\nHost: localhost\n` + Object.entries(request.value.headers ?? {}).map(([k, v]) => `${k}: ${v}`).join('\n'))
const resHead = computed(() => `HTTP/1.1 ${res.value.status}\n` + Object.entries(res.value.headers).map(([k, v]) => `${k}: ${v}`).join('\n'))
const resBody = computed(() => (res.value.headers['content-type'] ?? '').startsWith('application/json') ? pretty(res.value.body) : res.value.body.length > 900 ? res.value.body.slice(0, 900) + '\n…' : res.value.body)
const sessText = computed(() => JSON.stringify(res.value.session ?? {}, null, 2))
const verdict = computed(() => {
  const s = res.value.status, h = res.value.headers
  if (!s) return 'asking the lanes…'
  if (s === 409 && h['x-inertia-location']) return `409 · full reload to ${h['x-inertia-location']}${h['x-inertia-version'] ? ' (asset version changed)' : ''}`
  if (s === 409 && h['x-inertia-redirect']) return '409 · X-Inertia-Redirect (fragment redirect)'
  if (s === 303) return '303 · 302 upgraded for ' + method.value
  if (s === 302) return '302 · redirect'
  return res.value.page ? `200 · ${xInertia.value ? 'page JSON' : 'HTML shell'}` : '200'
})
const keys = computed(() => res.value.page ? Object.keys(res.value.page).join(' → ') : '')
const take = computed(() => {
  const s = res.value.status, h = res.value.headers
  if (!s) return busy.value || !offline.value ? '' : ''
  const by = offline.value ? 'Worked out in your browser (the demo is not running)' : 'PHP answered'
  let what: string
  if (s === 409 && h['x-inertia-location']) what = `${s}: the page must reload fully at ${h['x-inertia-location']}${h['x-inertia-version'] ? ' because the asset version changed' : ''}`
  else if (s === 409 && h['x-inertia-redirect']) what = `${s}: the browser is told to go to a URL with a #fragment`
  else if (s === 303 || s === 302) what = `${s}: a redirect to ${h.location ?? 'another page'}`
  else if (res.value.page) what = `${s}: ${xInertia.value ? 'just the page data as JSON' : 'a full HTML page with the data inside'}, with ${Object.keys(res.value.page.props ?? {}).length} props`
  else what = `${s}`
  const lanes = offline.value || !real.value.length ? '' : (() => {
    const o = real.value.filter((x) => x.lane !== 'php')
    const bad = o.filter((x) => x.diff.length)
    return bad.length ? ` ${bad.map((x) => x.lane).join(' and ')} differed from PHP (${bad.flatMap((x) => x.diff).join(', ')}).` : o.length ? ' Rust and Go gave the same answer.' : ''
  })()
  return `${by}: ${what}.${lanes}`
})
const failed = computed(() => !offline.value && !busy.value && st.value.why.startsWith('request failed') ? st.value.why : '')
const ann = computed(() => 'Inertia answer: ' + verdict.value)

const code = computed(() => {
  const m = request.value.method, h = request.value.headers ?? {}
  const rustHdrs = Object.entries(h).map(([k, v]) => `    ("${k}", "${v}"),`).join('\n')
  const goHdrs = Object.entries(h).map(([k, v]) => `\t"${k}": "${v}",`).join('\n')
  return [
    { id: 'curl', label: 'curl', code: `curl -i -X ${m} 'http://localhost:8080${request.value.uri}' \\\n${Object.entries(h).map(([k, v]) => `  -H '${k}: ${v}'`).join(' \\\n')}\n` },
    { id: 'rust', label: 'rust', lane: 'rust', code: `use laneshift::inertia::{Inertia, InertiaRequest, Props, Prop};\n\nlet req = InertiaRequest::new("${m}", "${request.value.uri}", &[\n${rustHdrs}\n]);\nlet resp = inertia.render(&req, "Users/Index", props); // then inertia.finish(&req, resp)\n// status ${res.value.status}\n` },
    { id: 'go', label: 'go', lane: 'go', code: `req := laneshift.NewInertiaRequest("${m}", "${request.value.uri}", map[string]string{\n${goHdrs}\n})\nresp := in.Render(req, "Users/Index", props) // then in.Finish(req, resp)\n// status ${res.value.status}\n` },
  ]
})

const P = [
  { id: 'first', label: 'first load (HTML)' }, { id: 'visit', label: 'Inertia visit' }, { id: 'stale', label: 'stale version' }, { id: 'stale-post', label: 'stale POST (passes)' },
  { id: 'partial', label: 'partial only' }, { id: 'deferred', label: 'deferred fetch' }, { id: 'except', label: 'partial except' }, { id: 'wrong', label: 'wrong component' },
  { id: 'put', label: 'PUT redirect' }, { id: 'frag', label: 'redirect #fragment' }, { id: 'loc', label: 'Inertia::location' }, { id: 'errors', label: 'validation errors' }, { id: 'bag', label: 'error bag' }, { id: 'flash', label: 'flash + clear history' },
]
function reset_(keep = false) {
  method.value = 'GET'; uri.value = '/users?page=1'; xInertia.value = true; ver.value = 'current'; partial.value = false; partialComp.value = 'Users/Index'; only.value = 'users'; except.value = ''; reset.value = ''
  onceLoaded.value = false; errorBag.value = ''; handler.value = 'auto'; sErrors.value = sFlash.value = sClear.value = encrypt.value = attrMode.value = withReferer.value = false
  if (!keep) preset.value = ''
}
function apply(id: string) {
  reset_(true)
  if (id === 'first') xInertia.value = false
  if (id === 'stale' || id === 'stale-post') ver.value = 'stale'
  if (id === 'stale-post') method.value = 'POST'
  if (id === 'stale-post') handler.value = 'render'
  if (id === 'partial') { partial.value = true; only.value = 'users,stats' }
  if (id === 'deferred') { partial.value = true; only.value = 'revenue' }
  if (id === 'except') { partial.value = true; only.value = ''; except.value = 'users,feed' }
  if (id === 'wrong') { partial.value = true; partialComp.value = 'Other/Page'; only.value = 'title' }
  if (id === 'put') { method.value = 'PUT'; uri.value = '/users/1' }
  if (id === 'frag') { method.value = 'POST'; uri.value = '/users'; handler.value = 'fragment' }
  if (id === 'loc') { method.value = 'POST'; uri.value = '/go'; handler.value = 'location' }
  if (id === 'errors') { uri.value = '/users/create'; sErrors.value = true }
  if (id === 'bag') { uri.value = '/users/create'; sErrors.value = true; errorBag.value = 'createUser' }
  if (id === 'flash') { sFlash.value = true; sClear.value = true; encrypt.value = true }
  preset.value = id
}
</script>

<template>
  <WidgetFrame title="Visit an Inertia page" goal="Pick an example, or change the request yourself, and see what the server sends back: the page data, a redirect, or an order to reload. The three languages should all answer the same." :announce="ann" note="props and session are a fixed demo page" :live="st" @reset="reset_()">
    <Presets v-model="preset" :items="P" label="try" @pick="apply($event.id)" />
    <div class="wg-row">
      <label class="wg-check"><span class="wg-label">method</span>
        <Select v-model="method"><option>GET</option><option>POST</option><option>PUT</option><option>PATCH</option><option>DELETE</option></Select></label>
      <label class="wg-check"><span class="wg-label">uri</span><input v-model="uri" class="wg-input grow" spellcheck="false" aria-label="request uri" /></label>
      <label class="wg-check"><span class="wg-label">handler</span>
        <Select v-model="handler"><option value="auto">auto (GET render, else redirect)</option><option value="render">render page</option><option value="redirect">redirect /users</option><option value="fragment">redirect /users#top</option><option value="location">Inertia::location</option><option value="empty">empty 200</option></Select></label>
    </div>
    <div class="wg-row">
      <label class="wg-check"><input v-model="xInertia" type="checkbox" /> X-Inertia</label>
      <label class="wg-check"><span class="wg-label">asset version</span>
        <Select v-model="ver" :disabled="!xInertia"><option value="current">current</option><option value="stale">stale</option><option value="none">missing</option></Select></label>
      <label class="wg-check"><input v-model="partial" type="checkbox" :disabled="!xInertia" /> partial reload</label>
      <label class="wg-check"><input v-model="onceLoaded" type="checkbox" :disabled="!xInertia" /> once loaded</label>
      <label class="wg-check"><input v-model="withReferer" type="checkbox" /> Referer</label>
    </div>
    <div v-if="partial && xInertia" class="wg-row">
      <label class="wg-check"><span class="wg-label">component</span><input v-model="partialComp" class="wg-input" spellcheck="false" aria-label="partial component" /></label>
      <label class="wg-check"><span class="wg-label">only</span><input v-model="only" class="wg-input" spellcheck="false" placeholder="users,filters.q" aria-label="only" /></label>
      <label class="wg-check"><span class="wg-label">except</span><input v-model="except" class="wg-input" spellcheck="false" placeholder="feed" aria-label="except" /></label>
      <label class="wg-check"><span class="wg-label">reset</span><input v-model="reset" class="wg-input" spellcheck="false" placeholder="feed" aria-label="reset" /></label>
    </div>
    <div class="wg-row">
      <label class="wg-check"><input v-model="sErrors" type="checkbox" /> session errors</label>
      <label class="wg-check"><span class="wg-label">error bag</span><input v-model="errorBag" class="wg-input" spellcheck="false" placeholder="createUser" aria-label="error bag header" :disabled="!xInertia" /></label>
      <label class="wg-check"><input v-model="sFlash" type="checkbox" /> flash</label>
      <label class="wg-check"><input v-model="sClear" type="checkbox" /> clear history</label>
      <label class="wg-check"><input v-model="encrypt" type="checkbox" /> encrypt history</label>
      <label class="wg-check"><input v-model="attrMode" type="checkbox" /> v1/v2 data-page attribute</label>
    </div>
    <div class="wg-row">
      <template v-if="!offline">
        <button type="button" class="wg-btn sm" :disabled="busy" @click="run">{{ busy ? 'running…' : 'run again on php · rust · go' }}</button>
        <span v-for="r in real" :key="r.lane" class="wg-hint"><LanePill :lane="r.lane as any" /> {{ r.status }} <b :class="r.diff.length ? 'wg-bad' : 'wg-ok'">{{ r.diff.length ? 'differs: ' + r.diff.join(', ') : r.lane === 'php' ? 'reference' : 'matches php' }}</b></span>
      </template>
    </div>
    <CodeOut v-if="real.length" v-model="realTab" :tabs="realTabs" copy-label="copy" />
    <div class="wg-two">
      <div class="wg-flow"><LaneBox lane="proxy" title="request" :sub="method + ' ' + uri" on /><PacketLine lane="rust" :fire="0" :on="true" label="" /><LaneBox lane="rust" title="response" :sub="verdict" :on="res.status === 200" /></div>
      <p class="wg-hint">Page key order: <code>{{ keys || 'no page (not rendered)' }}</code><br />Version header / hash: <code>{{ VERSION }}</code> (xxh128 of the build manifest)</p>
    </div>
    <div class="wg-two">
      <CodeOut file="request" :code="reqText" copy-label="copy" />
      <CodeOut file="response headers" :code="resHead" copy-label="copy" />
    </div>
    <CodeOut :file="res.headers['content-type']?.startsWith('application/json') ? 'response body (page JSON, php json_encode form on the wire)' : 'response body'" :code="resBody" copy-label="copy" />
    <CodeOut file="session after the Inertia middleware ran (flash consumed, or kept on redirect and version mismatch)" :code="sessText" copy-label="copy" />
    <Takeaway :text="failed ? 'The request failed: ' + failed.replace(/^request failed: /, '') + '.' : take" />
    <CodeOut :tabs="code" copy-label="copy" />
  </WidgetFrame>
</template>

<style>
/* the frame body is a grid with an auto column: one long code line would stretch the whole widget */
.wg[aria-label="Visit an Inertia page"] > .wg-body { grid-template-columns: minmax(0, 1fr); }
.wg[aria-label="Visit an Inertia page"] .wg-check, .wg[aria-label="Visit an Inertia page"] .ls-sel { max-width: 100%; min-width: 0; }
.wg[aria-label="Visit an Inertia page"] .ls-btn { max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
</style>
