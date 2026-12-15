<script setup lang="ts">
// Illuminate\Cache\RateLimiter + ThrottleRequests key layout. The "Redis" is an in-browser map with real TTLs.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { md5, sha1hex } from './kit/util'
import { useLive, type Hit } from './kit/live'

const lv = useLive()
const { st, call } = lv
// live: the three lanes' real limiters (php route added for this widget, rust, go), all on one Redis; limits are fixed server side (5 per 30 s)
const LIVE_URL = { php: '/lane/php/widgets/limited', rust: '/lane/rust/limited', go: '/lane/go/rate-limit' } as const
const liveSeen = ref<{ key: string; used: number; max: number; retry: number } | null>(null)
const isLive = computed(() => st.value.mode === 'live')

const PREFIX = 'laravel_cache_'
const mode = ref<'guest' | 'user' | 'named' | 'custom'>('guest')
const max = ref(5), decay = ref(30)
const ip = ref('203.0.113.9'), userId = ref('7'), limiterName = ref('api'), limitKey = ref('7'), custom = ref("login:o'brien&co")
const lane = ref<'php' | 'rust' | 'go'>('rust')
const preset = ref('')
const skew = ref(0)
const now = ref(Date.now())
const fire = ref(0)
type Ent = { v: number; exp: number }
const store = ref<Record<string, Ent>>({})
const log = ref<{ lane: string; status: number; rem: number; t: string }[]>([])
const last = ref<{ status: number; headers: [string, string][] } | null>(null)
const derived = ref(''), take = ref('')

const T = () => Date.now() + skew.value
const ENT: Record<string, string> = { '&': 'amp', '"': 'quot', '<': 'lt', '>': 'gt', é: 'eacute', è: 'egrave', ü: 'uuml', ö: 'ouml', ä: 'auml', ñ: 'ntilde', ç: 'ccedil', ß: 'szlig', å: 'aring' }
// htmlentities() then preg_replace('/&([a-z])[a-z]+;/i', '$1', …)  (ENT_QUOTES: ' becomes &#039;, which has no letter so it stays)
const clean = (k: string) => [...k].map((c) => (c === "'" ? '&#039;' : ENT[c] ? `&${ENT[c]};` : c)).join('').replace(/&([a-z])[a-z]+;/gi, '$1')
const rawKey = computed(() => mode.value === 'guest' ? `sha1("|${ip.value}")` : mode.value === 'user' ? `sha1("${userId.value}")` : mode.value === 'named' ? `md5("${limiterName.value}${limitKey.value}")` : custom.value)
async function derive() {
  const m = mode.value
  derived.value = m === 'guest' ? await sha1hex('|' + ip.value) : m === 'user' ? await sha1hex(userId.value) : m === 'named' ? md5(limiterName.value + limitKey.value) : custom.value
}
const counterKey = computed(() => PREFIX + clean(derived.value))
const timerKey = computed(() => counterKey.value + ':timer')

const get = (k: string) => { const e = store.value[k]; if (!e) return undefined; if (e.exp <= T()) { delete store.value[k]; return undefined } return e }
const add = (k: string, v: number, ttlS: number) => { if (get(k)) return false; store.value[k] = { v, exp: T() + ttlS * 1000 }; return true }
const attempts = () => get(counterKey.value)?.v ?? 0
function tooMany() {
  if (attempts() >= max.value) { if (get(timerKey.value)) return true; delete store.value[counterKey.value] }
  return false
}
const availableIn = () => Math.max(0, (get(timerKey.value)?.v ?? 0) - Math.floor(T() / 1000))
async function hit(from: 'php' | 'rust' | 'go'): Promise<number> {
  fire.value++
  const h = await call(LIVE_URL[from])
  if (h) return liveHit(from, h)
  return simHit(from)
}
function liveHit(from: 'php' | 'rust' | 'go', h: Hit): number {
  const t = new Date().toISOString().slice(11, 19), j = h.json || {}
  const lim = +(h.headers['x-ratelimit-limit'] || j.limit || 5), rem = h.status === 429 ? 0 : +(h.headers['x-ratelimit-remaining'] ?? j.remaining ?? 0)
  const keep = ['x-ratelimit-limit', 'x-ratelimit-remaining', 'retry-after', 'x-ratelimit-reset', 'x-served-by', 'x-laneshift-lane']
  const hdrs = keep.filter((k) => h.headers[k] != null).map((k) => [k, h.headers[k]] as [string, string])
  last.value = { status: h.status, headers: hdrs }
  liveSeen.value = { key: j.redis_key || '', used: Math.max(0, lim - rem), max: lim, retry: +(h.headers['retry-after'] || 0) }
  log.value = [{ lane: h.lane, status: h.status, rem, t }, ...log.value].slice(0, 8)
  take.value = h.status === 429 ? `The ${h.lane} lane refused the request (HTTP 429): all ${lim} hits are used up${liveSeen.value.retry ? `, try again in ${liveSeen.value.retry}s` : ''}.`
    : h.status < 400 ? `The ${h.lane} lane let the request through (HTTP ${h.status}): ${liveSeen.value.used} of ${lim} hits used, ${rem} left. The counter is shared by all three lanes.`
    : `The request failed: the ${h.lane} lane answered HTTP ${h.status}.`
  return h.status
}
function simHit(from: 'php' | 'rust' | 'go'): number {
  if (!derived.value) return 0
  fire.value++
  const t = new Date(T()).toISOString().slice(11, 19)
  if (tooMany()) {
    const retry = availableIn()
    last.value = { status: 429, headers: [['X-RateLimit-Limit', String(max.value)], ['X-RateLimit-Remaining', '0'], ['Retry-After', String(retry)], ['X-RateLimit-Reset', String(get(timerKey.value)!.v)]] }
    log.value = [{ lane: from, status: 429, rem: 0, t }, ...log.value].slice(0, 8)
    take.value = `Refused with HTTP 429: all ${max.value} hits are used up, try again in ${retry}s (offline simulation).`
    return 429
  }
  add(timerKey.value, Math.floor(T() / 1000) + decay.value, decay.value)
  const added = add(counterKey.value, 0, decay.value)
  const e = get(counterKey.value)!; e.v++
  if (!added && e.v === 1) store.value[counterKey.value] = { v: 1, exp: T() + decay.value * 1000 }
  const rem = Math.max(0, max.value - attempts())
  last.value = { status: 200, headers: [['X-RateLimit-Limit', String(max.value)], ['X-RateLimit-Remaining', String(rem)]] }
  log.value = [{ lane: from, status: 200, rem, t }, ...log.value].slice(0, 8)
  take.value = `Let through (HTTP 200): ${attempts()} of ${max.value} hits used, ${rem} left (offline simulation).`
  return 200
}
const burst = async () => {
  const n = isLive.value ? 7 : max.value + 2; let ok = 0, no = 0, bad = 0
  for (let i = 0; i < n; i++) { const s = await hit(lane.value); if (s === 429) no++; else if (s >= 200 && s < 400) ok++; else bad++ }
  take.value = bad ? `The request failed: ${bad} of ${n} requests got no good answer (${ok} allowed, ${no} refused).` : `Sent ${n} requests: ${ok} allowed, ${no} refused with 429${no ? ', because the limit was used up' : ' (the limit was not reached; the counter may have been reset)'}${isLive.value ? '' : ' (offline simulation)'}.`
}
async function clear() {
  if (isLive.value) {
    const hh = { 'X-Laneshift-Demo': '1' }
    const h = await call('/lane/php/widgets/limited?limiter=demo', { method: 'DELETE', headers: hh }); await call('/lane/php/widgets/limited?limiter=rust-demo', { method: 'DELETE', headers: hh })
    liveSeen.value = null; last.value = null
    take.value = h ? 'Cleared the counter: the next hit starts again at 0.' : 'The request failed: the stack did not answer.'
    log.value = [{ lane: h?.lane || 'php', status: 0, rem: 5, t: 'RateLimiter::clear (both counters)' }, ...log.value].slice(0, 8)
    return
  }
  clearSim()
}
const clearSim = () => { take.value = 'Cleared the counter: the next hit starts again at 0 (offline simulation).'; delete store.value[counterKey.value]; delete store.value[timerKey.value]; last.value = null; log.value = [{ lane: lane.value, status: 0, rem: max.value, t: 'RateLimiter::clear' }, ...log.value].slice(0, 8) }
const wait = (s: number) => {
  if (isLive.value) return // real TTLs: wait it out
  skew.value += s * 1000; now.value = T(); take.value = `The clock moved ${s}s ahead: the counter now reads ${attempts()} of ${max.value} (offline simulation).` }

let iv: number | undefined
onMounted(() => { derive(); iv = window.setInterval(() => { now.value = T() }, 250) })
onBeforeUnmount(() => clearInterval(iv))
watch([mode, ip, userId, limiterName, limitKey, custom], derive)

const ctr = computed(() => { now.value; return isLive.value && liveSeen.value ? { v: liveSeen.value.used, exp: 0 } : get(counterKey.value) })
const tmr = computed(() => { now.value; return get(timerKey.value) })
const ttl = computed(() => (tmr.value ? Math.max(0, (tmr.value.exp - now.value) / 1000) : 0))
const used = computed(() => ctr.value?.v ?? 0)
const maxE = computed(() => (isLive.value && liveSeen.value ? liveSeen.value.max : max.value))
const ann = computed(() => (last.value ? `${last.value.status === 429 ? '429 Too Many Attempts' : '200 OK'}, ${used.value} of ${max.value} used` : 'no requests yet'))

const P = [
  { id: 'guest', label: 'guest: sha1(ip)' }, { id: 'user', label: 'user: sha1(id)' }, { id: 'named', label: 'named limiter: md5' }, { id: 'clean', label: 'clean() special chars' }, { id: 'burst', label: 'burst to 429' }, { id: 'fast', label: '3 per 10s' },
]
function apply(id: string) {
  reset(true); preset.value = id
  if (id === 'user') mode.value = 'user'
  if (id === 'named') mode.value = 'named'
  if (id === 'clean') mode.value = 'custom'
  if (id === 'fast') { max.value = 3; decay.value = 10 }
  if (id === 'burst') setTimeout(burst, 60)
}
function reset(keep = false) { take.value = ''; mode.value = 'guest'; max.value = 5; decay.value = 30; store.value = {}; log.value = []; last.value = null; skew.value = 0; custom.value = "login:o'brien&co"; if (!keep) preset.value = '' }
const code = computed(() => [
  { id: 'redis', label: 'redis-cli', code: `GET ${counterKey.value}\nGET ${timerKey.value}\nTTL ${counterKey.value}\n# counter = ${ctr.value?.v ?? '(nil)'}   timer = ${tmr.value?.v ?? '(nil)'} (unix reset time)\n` },
  { id: 'php', label: 'php', lane: 'php', code: mode.value === 'named' ? `RateLimiter::for('${limiterName.value}', fn ($r) => Limit::perMinute(${max.value})->by('${limitKey.value}'));\nRoute::middleware('throttle:${limiterName.value}')->get('/api/orders', …);\n` : `Route::middleware('throttle:${max.value},${Math.max(1, Math.round(decay.value / 60))}')->get('/api/orders', …);\n// decay ${decay.value}s via RateLimiter::hit($key, ${decay.value})\n` },
  { id: 'rust', label: 'rust', lane: 'rust', code: `let rl = laneshift.rate_limiter();\nif rl.too_many_attempts(&key, ${max.value}).await? {\n    return too_many(rl.available_in(&key).await?);   // 429 + Retry-After\n}\nrl.hit(&key, ${decay.value}).await?;\nlet remaining = rl.remaining(&key, ${max.value}).await?;\n` },
  { id: 'go', label: 'go', lane: 'go', code: `l := laneshift.NewRateLimiter(cache)\nlimited, _ := l.TooManyAttempts(ctx, key, ${max.value})\nif !limited { l.Hit(ctx, key, ${decay.value} * time.Second) }\n// or: l.Throttle("${limiterName.value}", resolve)(handler)\n` },
])
const barPct = computed(() => Math.min(100, (used.value / maxE.value) * 100))
const ttlPct = computed(() => Math.min(100, (ttl.value / decay.value) * 100))
</script>

<template>
  <WidgetFrame title="Hit one limit from three lanes" goal="Press “burst” (or a “hit from” button) until the answer turns into 429, which means too many requests. PHP, Rust and Go all count against the same limit." :announce="ann" :live="st" @reset="reset()">
    <Presets v-model="preset" :items="P" label="try" @pick="apply($event.id)" />
    <div class="wg-row">
      <label class="wg-check"><span class="wg-label">key</span>
        <Select v-model="mode"><option value="guest">throttle (guest) sha1(domain|ip)</option><option value="user">throttle (user) sha1(id)</option><option value="named">named limiter md5(name.key)</option><option value="custom">RateLimiter::hit(custom)</option></Select></label>
      <input v-if="mode === 'guest'" v-model="ip" class="wg-input" aria-label="client ip" style="width:140px" />
      <input v-if="mode === 'user'" v-model="userId" class="wg-input" aria-label="user id" style="width:90px" />
      <template v-if="mode === 'named'"><input v-model="limiterName" class="wg-input" aria-label="limiter name" style="width:90px" /><input v-model="limitKey" class="wg-input" aria-label="limit key" style="width:90px" /></template>
      <input v-if="mode === 'custom'" v-model="custom" class="wg-input grow" aria-label="custom key" />
    </div>
    <div class="wg-row">
      <label class="wg-check"><span class="wg-label">max {{ isLive ? '5 (set by the lane)' : max }}</span><input v-model.number="max" type="range" min="1" max="20" class="wg-range" aria-label="max attempts" :disabled="isLive" /></label>
      <label class="wg-check"><span class="wg-label">decay {{ isLive ? '30s (set by the lane)' : decay + 's' }}</span><input v-model.number="decay" type="range" min="5" max="120" step="5" class="wg-range" aria-label="decay seconds" :disabled="isLive" /></label>
    </div>
    <dl class="wg-kv">
      <template v-if="isLive && liveSeen"><dt>redis key</dt><dd><code>{{ liveSeen.key }}</code> <span class="wg-dim">as reported by the lane that answered; php and go share <code>md5('demo'.ip)</code>, rust uses its own limiter name</span></dd></template>
      <dt>derived</dt><dd><code><Hl lang="log" :text="rawKey" /></code> → <code><Hl lang="log" :text="derived" /></code></dd>
      <dt>counter</dt><dd><code>{{ counterKey }}</code> = <b>{{ ctr ? ctr.v : '(nil)' }}</b></dd>
      <dt>timer</dt><dd><code>{{ timerKey }}</code> = <b>{{ tmr ? tmr.v : '(nil)' }}</b> <span class="wg-dim">ttl {{ ttl.toFixed(1) }}s</span></dd>
    </dl>
    <div>
      <div class="wg-row"><span class="wg-label" style="width:64px">hits</span><div style="flex:1;height:8px;background:var(--secondary)"><div :style="{ width: barPct + '%', height: '100%', background: used >= max ? 'var(--destructive)' : 'var(--signal)', transition: 'width .2s' }" /></div><span>{{ used }}/{{ maxE }}</span></div>
      <div class="wg-row" style="margin-top:4px"><span class="wg-label" style="width:64px">ttl</span><div style="flex:1;height:8px;background:var(--secondary)"><div :style="{ width: ttlPct + '%', height: '100%', background: 'var(--warn)' }" /></div><span>{{ ttl.toFixed(0) }}s</span></div>
    </div>
    <div class="wg-row">
      <button v-for="l in (['php', 'rust', 'go'] as const)" :key="l" type="button" class="wg-btn" :data-lane="l" :aria-pressed="lane === l" @click="lane = l; hit(l)">hit from <LanePill :lane="l" /></button>
      <button type="button" class="wg-btn sm" @click="burst">burst ×{{ isLive ? 7 : max + 2 }}</button>
      <button type="button" class="wg-btn sm" :disabled="isLive" @click="wait(10)">wait +10s</button>
      <button type="button" class="wg-btn sm" @click="clear">clear()</button>
    </div>
    <Takeaway :text="take" />
    <div class="wg-flow stack">
      <LaneBox :lane="lane" :title="lane" sub="ThrottleRequests" on />
      <PacketLine lane="redis" :fire="fire" on label="hit" />
      <LaneBox lane="redis" title="redis" :sub="`${used}/${max} · one counter for php, rust and go`" :on="used > 0" />
    </div>
    <div class="wg-two">
      <div>
        <span class="wg-label">response</span>
        <p v-if="!last" class="wg-hint">press a hit button</p>
        <template v-else>
          <p style="margin:2px 0"><b :class="last.status === 200 ? 'wg-ok' : 'wg-bad'">HTTP {{ last.status }}</b> {{ last.status === 429 ? 'Too Many Attempts.' : '' }}</p>
          <dl class="wg-kv"><template v-for="[k, v] in last.headers" :key="k"><dt>{{ k }}</dt><dd>{{ v }}</dd></template></dl>
        </template>
      </div>
      <div>
        <span class="wg-label">last requests</span>
        <ul class="wg-log" style="margin:2px 0 0;list-style:none;padding:6px 10px;max-height:150px">
          <li v-for="(l, i) in log" :key="i"><span class="wg-dim">{{ l.t }}</span> <LanePill :lane="l.lane as any" /> <span :class="l.status === 429 ? 'wg-bad' : 'wg-ok'">{{ l.status || '—' }}</span> <span class="wg-dim">remaining {{ l.rem }}</span></li>
        </ul>
      </div>
    </div>
    <CodeOut :tabs="code" copy-label="copy" />
  </WidgetFrame>
</template>

<style scoped>
/* long hash-like keys must wrap instead of widening the widget on phones */
.wg-kv { grid-template-columns: max-content minmax(0, 1fr); }
.wg-kv dd code { overflow-wrap: anywhere; }
</style>
