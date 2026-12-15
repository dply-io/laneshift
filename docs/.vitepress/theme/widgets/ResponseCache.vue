<script setup lang="ts">
// Response cache with tag invalidation. Entry key = sha1(method|host|path|sorted query|vary values) (WebCrypto).
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { eligible, entryKey, keyInput, type Req } from './lib/rcache.ts'
import { useLive } from './kit/live'

// live mode: real requests through the proxy's response cache (X-Laneshift-Cache) and real tag invalidation; the simulator below is the offline fallback
const { st, call } = useLive()
const isLive = computed(() => st.value.mode === 'live')
interface LiveEv { t: string; req: string; lane: string; cache: string; status: number; body: string; tags: string }
const liveEvents = ref<LiveEv[]>([]), take = ref('')
async function lreq(label: string, path: string, init?: RequestInit) {
  // credentials omitted: an anonymous visitor. A request carrying the docs/demo session cookie is (correctly) BYPASSed by the proxy cache.
  // Cache-Control: max-age=0 overrides the no-cache some browsers/devtools add on every fetch (the proxy rightly treats a request-side no-cache as BYPASS/MISS)
  const h = await call(path, { credentials: 'omit', ...init, headers: { 'Cache-Control': 'max-age=0', ...(init?.headers as Record<string, string>) } })
  if (!h) { take.value = 'The request failed: the stack did not answer.'; return }
  const j = h.json || {}
  const prev = liveEvents.value.find((e) => e.req === label)
  liveEvents.value = [{ t: new Date().toISOString().slice(11, 19), req: label, lane: h.lane, cache: h.headers['x-laneshift-cache'] || '(none)', status: h.status, body: j.generated_at ? 'generated_at ' + j.generated_at : (h.text || '').slice(0, 90), tags: j.tags ? j.tags.join(',') : '' }, ...liveEvents.value].slice(0, 30)
  const c = h.headers['x-laneshift-cache'], stamp = j.generated_at as string | undefined, forget = init?.method === 'POST'
  take.value = h.status >= 400 ? `The request failed: the ${h.lane} lane answered HTTP ${h.status}.`
    : forget ? `The tag was forgotten (HTTP ${h.status}): the next GET of the tagged page should be a MISS with a new timestamp.`
    : c === 'HIT' ? `The ${h.lane} lane's answer came straight from the proxy's cache (HIT), so the page was not built again${stamp && prev?.body.endsWith(stamp) ? `: generated_at ${stamp} is the same as last time` : ''}.`
    : c === 'MISS' ? `The proxy had nothing cached (MISS), so the ${h.lane} lane built the page fresh${stamp ? ` (generated_at ${stamp})` : ''} and the proxy stored it for next time.`
    : c === 'BYPASS' ? `The proxy skipped its cache (BYPASS)${label.includes('Authorization') ? ' because the request carried an Authorization header' : ''}, so the ${h.lane} lane built a fresh answer.`
    : c ? `The proxy reported X-Laneshift-Cache: ${c} for the ${h.lane} lane's answer.`
    : `The ${h.lane} lane answered HTTP ${h.status}, but the proxy sent no cache header, so this route is not cached.`
}
const DEMO = { 'X-Laneshift-Demo': '1' }
const liveCode = `# the proxy caches this Go route (config/laneshift.php: 'cache' => ['ttl' => 60]); the lane tags it
curl -si localhost:8080/lane/go/tagged | grep -iE 'x-laneshift-(lane|cache)|generated_at'
# invalidate by tag (ResponseCache.ForgetTag in the Go lane)
curl -si -XPOST -H 'X-Laneshift-Demo: 1' localhost:8080/lane/go/tagged/forget`

const ttl = ref(20)
const varyTxt = ref('Accept-Language')
const routeTags = ref('')
const laneTags = ref('products,catalog')
const laneDown = ref(false)
const lane = ref<'rust' | 'go'>('rust')
const clock = ref(0)
const running = ref(true)
const method = ref('GET'), path = ref('/products?page=1&sort=price'), al = ref('en'), auth = ref(false), setCookie = ref(false)
const vary = computed(() => varyTxt.value.split(',').map((s) => s.trim()).filter(Boolean))
interface Entry { key: string; expires: number; tags: string[]; req: string; stale?: boolean }
const entries = reactive<Record<string, Entry>>({})
const events = ref<{ t: number; label: string; kind: string; key: string; why: string }[]>([])
const fireC = ref(0), fireL = ref(0), ann = ref(''), busy = ref(false)
const kinds: Record<string, string> = { HIT: 'rust', MISS: 'redis', BYPASS: 'none', STALE: 'php' }

let timer: number | undefined
onMounted(() => (timer = window.setInterval(() => { if (running.value) clock.value++ }, 1000)))
onBeforeUnmount(() => clearInterval(timer))

const tagSets = computed(() => {
  const m: Record<string, string[]> = {}
  for (const e of Object.values(entries)) for (const t of e.tags) (m[t] ||= []).push(e.key)
  return m
})
const short = (k: string) => k.replace('laneshift:rcache:', '').slice(0, 10) + '…'

async function send() {
  busy.value = true
  const [p, q = ''] = path.value.trim().split('?')
  const headers: Record<string, string> = {}
  if (al.value) headers['accept-language'] = al.value
  if (auth.value) headers['authorization'] = 'Bearer 7|abc'
  const r: Req = { method: method.value, host: 'app.test', path: p || '/', query: q, headers }
  const key = await entryKey(r, vary.value)
  const reqOk = eligible(r, vary.value, { status: 200 })
  const t = clock.value
  const push = (kind: string, why: string) => { events.value = [{ t, label: `${method.value} ${path.value}${al.value ? ' · ' + al.value : ''}${auth.value ? ' · auth' : ''}`, kind, key, why }, ...events.value].slice(0, 40); ann.value = `${kind}: ${why}`; fireC.value++
    take.value = kind === 'HIT' ? `The cache answered without asking the lane (HIT): ${why}.` : kind === 'MISS' ? `The cache could not answer (MISS): ${why}.` : kind === 'BYPASS' ? `The cache was skipped (BYPASS): ${why}.` : `A kept copy was served (STALE): ${why}.` }
  const e = entries[key]
  const reqIneligible = !reqOk.ok && (method.value !== 'GET' && method.value !== 'HEAD' || auth.value)
  if (reqIneligible) { fireL.value++; push('BYPASS', reqOk.why) }
  else if (e && e.expires > t) push('HIT', `entry alive, ${e.expires - t}s left`)
  else if (e && laneDown.value) { push('STALE', 'past ttl but lane is failing: served the kept copy'); e.stale = true }
  else if (laneDown.value) { fireL.value++; push('MISS', 'no entry and the lane answers 502: nothing to cache') }
  else {
    fireL.value++
    const resp = eligible(r, vary.value, { status: 200, setCookie: setCookie.value })
    if (!resp.ok) push('MISS', `fetched, not stored: ${resp.why}`)
    else {
      const tags = [...new Set([...routeTags.value.split(','), ...laneTags.value.split(',')].map((s) => s.trim()).filter(Boolean))]
      entries[key] = { key, expires: t + ttl.value, tags, req: `${method.value} ${p}`, stale: false }
      push('MISS', `fetched and stored for ${ttl.value}s` + (tags.length ? ', tags: ' + tags.join(',') : ''))
    }
  }
  busy.value = false
}
function forgetTag(tag: string) {
  const n = (tagSets.value[tag] || []).length
  for (const k of tagSets.value[tag] || []) delete entries[k]
  ann.value = `forgot tag ${tag}: ${n} entries deleted`; take.value = `Forgot the tag “${tag}”: ${n} cached ${n === 1 ? 'entry was' : 'entries were'} deleted, so the next matching request will be a MISS.`
}
const forgetAll = () => { for (const k of Object.keys(entries)) delete entries[k]; ann.value = 'forgot everything'; take.value = 'Forgot everything: the cache is empty, so the next request will be a MISS.' }
function skip(n: number) { const alive = Object.values(entries).filter((e) => e.expires > clock.value).length; clock.value += n; ann.value = `+${n}s`; const gone = alive - Object.values(entries).filter((e) => e.expires > clock.value).length; take.value = `The clock moved ${n}s forward; ${gone} cached ${gone === 1 ? 'entry' : 'entries'} ran out of time${gone ? ' and will no longer be served unless the lane is failing' : ''}.` }
const presets = [
  { id: 'en', label: 'GET /products (en)' }, { id: 'de', label: 'GET /products (de)' }, { id: 'order', label: 'same, query reordered' }, { id: 'auth', label: 'with Authorization' },
  { id: 'post', label: 'POST /products' }, { id: 'cookie', label: 'lane sets cookie' },
]
async function preset(id: string) {
  method.value = 'GET'; auth.value = false; setCookie.value = false; al.value = 'en'; path.value = '/products?page=1&sort=price'
  if (id === 'de') al.value = 'de'
  if (id === 'order') path.value = '/products?sort=price&page=1'
  if (id === 'auth') auth.value = true
  if (id === 'post') method.value = 'POST'
  if (id === 'cookie') { setCookie.value = true; path.value = '/cart' }
  await send()
}
function reset() { forgetAll(); take.value = ''; events.value = []; ttl.value = 20; varyTxt.value = 'Accept-Language'; routeTags.value = ''; laneTags.value = 'products,catalog'; laneDown.value = false; clock.value = 0; method.value = 'GET'; path.value = '/products?page=1&sort=price'; al.value = 'en'; auth.value = false; setCookie.value = false; running.value = true }
const inputPreview = ref('')
import { watch } from 'vue'
watch([method, path, al, auth, varyTxt], () => {
  const [p, q = ''] = path.value.split('?')
  inputPreview.value = keyInput({ method: method.value, host: 'app.test', path: p, query: q, headers: { ...(al.value ? { 'accept-language': al.value } : {}), ...(auth.value ? { authorization: 'x' } : {}) } }, vary.value)
}, { immediate: true })
const code = computed(() => [
  { id: 'php', label: 'PHP', lane: 'php', code: `// config/laneshift.php\n['path' => '/products*', 'lane' => '${lane.value}', 'cache' => [\n  'ttl' => ${ttl.value}, 'vary' => [${vary.value.map((v) => `'${v}'`).join(', ')}], 'tags' => [${routeTags.value.split(',').map((s) => s.trim()).filter(Boolean).map((s) => `'${s}'`).join(', ')}],\n]],\n\n// invalidate\nLaneshift\\Cache::forgetTag('products');\n// php artisan laneshift:cache:forget --tag=products | --all` },
  { id: 'rust', label: 'Rust', lane: 'rust', code: `// tag a response (stripped before the client)\nresp.headers_mut().insert("X-Laneshift-Cache-Tags", "${laneTags.value}".parse()?);\n// drop by tag\nResponseCache::forget_tag("products").await?;` },
  { id: 'go', label: 'Go', lane: 'go', code: `w.Header().Set("X-Laneshift-Cache-Tags", "${laneTags.value}")\n// drop by tag\nerr := rc.ForgetTag(ctx, "products")` },
])
const entryList = computed(() => Object.values(entries))
</script>

<template>
  <WidgetFrame title="Watch the cache answer, miss and forget" :goal="isLive ? 'Press “GET /lane/go/tagged” twice: the first answer is built fresh, the second comes straight from the cache. Then forget the tag and press it again.' : 'Press a “send” example, then send the same request again. See whether the cache answered (HIT) or the lane had to build a fresh answer (MISS).'" :announce="ann" :live="st" :note="isLive ? '' : 'sha1 via WebCrypto'" @reset="reset">
    <template v-if="isLive">
      <div class="wg-row">
        <button type="button" class="wg-btn primary" @click="lreq('GET /lane/go/tagged', '/lane/go/tagged')">GET /lane/go/tagged</button>
        <button type="button" class="wg-btn" @click="lreq('GET /lane/go/tagged + Authorization', '/lane/go/tagged', { headers: { Authorization: 'Bearer 7|demo' } })">with Authorization (BYPASS)</button>
        <button type="button" class="wg-btn" @click="lreq('GET /demo/rcache/catalog', '/demo/rcache/catalog')">GET /demo/rcache/catalog (php)</button>
        <button type="button" class="wg-btn" @click="lreq('POST /lane/go/tagged/forget', '/lane/go/tagged/forget', { method: 'POST', headers: DEMO })">forget tag <code>demo-tagged</code></button>
        <button type="button" class="wg-btn ghost" @click="liveEvents = []">clear</button>
      </div>
      <p class="wg-hint" style="margin:0">Every row is a real request, sent without cookies (a request with a session cookie is BYPASSed). <code>generated_at</code> is stamped by the lane: while it stays the same the answer came from the proxy's cache (HIT); forgetting the tag makes the next request a MISS with a fresh stamp.</p>
      <Takeaway :text="take" />
      <div class="wg-log" role="log" style="min-height:140px">
        <div v-for="(e, i) in liveEvents" :key="i + e.t" class="rc-ev"><span class="wg-dim">{{ e.t }}</span> <LanePill :lane="e.lane as any" /> <b :class="e.cache === 'HIT' ? 'wg-ok' : e.cache === 'BYPASS' ? 'wg-warn' : ''">X-Laneshift-Cache: {{ e.cache }}</b> <span class="wg-dim">{{ e.status }}</span> {{ e.req }}<br /><span class="wg-hint">{{ e.body }}{{ e.tags ? ' · tags ' + e.tags : '' }}</span></div>
        <div v-if="!liveEvents.length" class="wg-dim">press GET /lane/go/tagged twice…</div>
      </div>
      <CodeOut :code="liveCode" lang="shell" />
    </template>
    <template v-else>
    <Presets :items="presets" label="send" @pick="preset($event.id)" />
    <div class="wg-row">
      <label class="wg-label" for="rc-ttl">ttl</label><input id="rc-ttl" v-model.number="ttl" type="number" min="1" class="wg-input" style="width:72px" />
      <label class="wg-label" for="rc-vary">vary</label><input id="rc-vary" v-model="varyTxt" class="wg-input grow" placeholder="Accept-Language, Authorization" />
      <label class="wg-label" for="rc-rt">route tags</label><input id="rc-rt" v-model="routeTags" class="wg-input" size="10" />
      <label class="wg-label" for="rc-lt">lane tags header</label><input id="rc-lt" v-model="laneTags" class="wg-input" size="14" />
    </div>
    <form class="wg-row" @submit.prevent="send">
      <Select v-model="method" aria-label="Method"><option>GET</option><option>HEAD</option><option>POST</option></Select>
      <input v-model="path" class="wg-input grow" aria-label="Path and query" spellcheck="false" />
      <Select v-model="al" aria-label="Accept-Language"><option value="en">en</option><option value="de">de</option><option value="">(none)</option></Select>
      <label class="wg-check"><input v-model="auth" type="checkbox" /> Authorization</label>
      <label class="wg-check"><input v-model="setCookie" type="checkbox" /> lane sets cookie</label>
      <button class="wg-btn primary" type="submit" :disabled="busy">send</button>
    </form>
    <p class="wg-hint" style="margin:0">key input: <code>{{ inputPreview }}</code> → sha1 → entry key</p>

    <Takeaway :text="take" />
    <div class="wg-flow stack">
      <LaneBox lane="proxy" title="proxy" :sub="`clock +${clock}s`" on />
      <PacketLine lane="redis" :fire="fireC" :on="fireC > 0" label="lookup" />
      <LaneBox lane="redis" title="redis" :sub="`${entryList.length} entries · ${Object.keys(tagSets).length} tags`" :on="entryList.length > 0" />
      <PacketLine :lane="lane" :fire="fireL" :on="fireL > 0" dash label="miss" />
      <LaneBox :lane="lane" :title="lane" :sub="laneDown ? '502 (down)' : 'healthy'" :off="laneDown" :on="!laneDown" />
    </div>
    <div class="wg-row">
      <label class="wg-check"><input v-model="laneDown" type="checkbox" /> lane is failing</label>
      <label class="wg-label" for="rc-ln">lane</label><Select id="rc-ln" v-model="lane"><option>rust</option><option>go</option></Select>
      <button type="button" class="wg-btn sm" @click="skip(10)">+10s</button><button type="button" class="wg-btn sm" @click="skip(ttl)">+ttl</button>
      <button type="button" class="wg-btn sm" :aria-pressed="!running" @click="running = !running">{{ running ? '❚❚ clock' : '▶ clock' }}</button>
    </div>

    <div class="wg-two">
      <div>
        <span class="wg-label">timeline</span>
        <div class="wg-log" role="log" style="min-height:120px">
          <div v-for="(e, i) in events" :key="i + e.label + e.t" class="rc-ev">
            <span class="wg-dim">t+{{ e.t }}</span> <LanePill :lane="kinds[e.kind] as any">{{ e.kind }}</LanePill> {{ e.label }}<br /><span class="wg-hint">{{ e.why }} · {{ short(e.key) }}</span>
          </div>
          <div v-if="!events.length" class="wg-dim">send a request…</div>
        </div>
      </div>
      <div>
        <span class="wg-label">redis keys (live)</span>
        <div class="wg-log" style="min-height:120px">
          <div v-for="e in entryList" :key="e.key" :class="e.expires <= clock ? 'wg-warn' : ''">
            rcache:{{ short(e.key) }} <span class="wg-dim">{{ e.req }}</span><br /><span class="wg-hint">{{ e.expires > clock ? 'EX ' + (e.expires - clock) + 's' : 'expired (kept for stale)' }}</span>
          </div>
          <div v-for="(ks, tag) in tagSets" :key="tag" class="rc-tag">rctag:{{ tag }} <span class="wg-dim">({{ ks.length }})</span> <button type="button" class="wg-btn sm" @click="forgetTag(tag as string)">forget tag</button></div>
          <div v-if="!entryList.length" class="wg-dim">empty</div>
        </div>
        <div class="wg-row" style="margin-top:6px"><button type="button" class="wg-btn sm" @click="forgetAll">forget all</button></div>
      </div>
    </div>
    <p class="wg-hint" style="margin:0">STALE is a reserved header value; here it models serve-stale-on-error (an expired copy served while the lane fails). Request-ineligible calls (non GET/HEAD, Authorization not in vary) are BYPASS; a lane response with Set-Cookie or non-200 is fetched but never stored.</p>
    <CodeOut :tabs="code" copy-label="copy as config" />
    </template>
  </WidgetFrame>
</template>

<style scoped>
.rc-ev { padding: 3px 0; border-bottom: 1px dashed var(--border); }
.rc-tag { padding-top: 4px; }
</style>
