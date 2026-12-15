<script setup lang="ts">
// Lock = `SET <prefix><name> <owner> NX PX ttl`; release = Laravel RedisLock's compare-and-delete Lua. Cache keys = <prefix><key>, PHP-serialized.
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { randStr } from './kit/util'
import { cacheValue } from './kit/phpser'
import { probe, useLive } from './kit/live'
import { post } from './kit/lanes'
import { sleep } from './kit/util'

type Lane = 'php' | 'rust' | 'go'
const LANES: Lane[] = ['php', 'rust', 'go']
const LUA = `if redis.call("get",KEYS[1]) == ARGV[1] then
    return redis.call("del",KEYS[1])
else
    return 0
end`
const lv = useLive()
const isLive = computed(() => lv.st.value.mode !== 'simulated')
const seen = reactive<Record<string, string>>({}), liveRun = ref(false), cl = ref<Lane>('rust')
const prefix = ref('laravel_cache:'), name = ref('export:42'), ttl = ref(3000)
const work = reactive<Record<Lane, number>>({ php: 1200, rust: 800, go: 1500 })
const lanes = reactive<Record<Lane, { st: string; token: string; end: number; fire: number; rfire: number }>>({
  php: { st: 'idle', token: '', end: 0, fire: 0, rfire: 0 }, rust: { st: 'idle', token: '', end: 0, fire: 0, rfire: 0 }, go: { st: 'idle', token: '', end: 0, fire: 0, rfire: 0 } })
const redis = reactive<{ val: string; exp: number }>({ val: '', exp: 0 })
const store = reactive<Record<string, { raw: string; exp: number }>>({})
const log = ref<string[]>([]), now = ref(Date.now()), preset = ref(''), announce = ref(''), take = ref(''), ctake = ref('')
let firstWin = '', refused = 0, wins: { lane: Lane; ms: number }[] = []
const key = computed(() => prefix.value + name.value)
const say = (m: string) => { log.value = [`${((Date.now() - t0) / 1000).toFixed(2)}s ${m}`, ...log.value].slice(0, 40); announce.value = m }
let t0 = Date.now(), timer: any
const live = () => redis.val && redis.exp > Date.now()
const holder = () => LANES.find((l) => lanes[l].token === redis.val)

function setNx(l: Lane) { // the atomic SET key owner NX PX ttl
  const L = lanes[l]
  if (live()) { refused++; say(`${l}: SET NX → nil (held by ${holder() ?? 'expired owner'}), retry in 250ms`); L.st = 'waiting'; return false }
  if (!firstWin) firstWin = l
  L.token = randStr(16); redis.val = L.token; redis.exp = Date.now() + ttl.value; L.st = 'holding'; L.end = Date.now() + work[l]; L.fire++
  say(`${l}: SET ${key.value} ${L.token} NX PX ${ttl.value} → OK`); return true
}
function release(l: Lane) {
  const L = lanes[l]; L.rfire++
  if (redis.val === L.token) { redis.val = ''; redis.exp = 0; L.st = 'done'; say(`${l}: EVAL compare-and-delete → 1 (released)`) }
  else { L.st = 'lost'; say(`${l}: EVAL compare-and-delete → 0 (lock expired, now ${live() ? 'held by ' + (holder() ?? '?') : 'free'}: delete refused, nobody else's lock was touched)`) }
}
function tick() {
  now.value = Date.now()
  if (redis.val && redis.exp <= now.value && !redis.val.startsWith('~')) { /* key expired by PX: Redis drops it lazily */ }
  for (const l of LANES) {
    const L = lanes[l]
    if (L.st === 'holding' && now.value >= L.end) release(l)
    else if (L.st === 'waiting' && now.value - (L as any).last >= 250) { (L as any).last = now.value; setNx(l) }
  }
  if (!LANES.some((l) => ['waiting', 'holding'].includes(lanes[l].st))) {
    clearInterval(timer); timer = 0
    const lost = LANES.filter((l) => lanes[l].st === 'lost')
    take.value = `${firstWin} took the lock first. ` + (lost.length ? `${lost.join(' and ')} kept working past the lock's time limit, so another lane took the lock over and ${lost.length > 1 ? 'their releases were' : 'its release was'} refused.` : `Every lane got its turn (${refused} refused ${refused === 1 ? 'try' : 'tries'} on the way) and nobody ran past the time limit.`)
  }
}
// live: each lane really runs `Lock::acquire('demo-lock')` in its own process (POST /lane/<l>/lock, holds hold_ms, releases); losers retry every 250ms
let failed: boolean | string = false
async function attempt(l: Lane, n: number): Promise<void> {
  const L = lanes[l]; L.st = n ? 'waiting' : 'requesting'; L.fire++
  const h = await post(lv.call, l, '/lock', { hold_ms: work[l] })
  if (!h) { L.st = 'idle'; failed = true; return }
  seen[l] = h.lane
  if (h.status >= 400) { L.st = 'idle'; failed = `${h.lane} lane answered HTTP ${h.status}`; return }
  if (h.json?.acquired) { wins.push({ lane: h.lane as Lane, ms: h.json.held_ms }); L.st = 'done'; L.rfire++; say(`${h.lane}: SET demo-lock NX → OK, held ${h.json.held_ms}ms, compare-and-delete → released (HTTP ${h.status}, ${h.ms}ms)`) }
  else { refused++; L.st = 'waiting'; say(`${h.lane}: SET demo-lock NX → nil (another lane holds it), retry in 250ms`); if (n < 40) { await sleep(250); return attempt(l, n + 1) } }
}
async function liveRace(order: Lane[]) {
  liveRun.value = true; for (const l of LANES) delete seen[l]
  say(`race (real): ${order.join(' → ')} POST /lane/<lane>/lock at the same instant`)
  failed = false
  await Promise.all(order.map((l) => attempt(l, 0)))
  liveRun.value = false
  const w = wins.map((x) => x.lane), missed = LANES.filter((l) => !w.includes(l))
  take.value = failed ? `The request failed: ${failed === true ? 'no answer from the lane' : failed}.` + (w.length ? ` ${w.join(', ')} had already finished.` : '')
    : w.length ? `${w[0]} got the lock first and held it ${wins[0].ms}ms; the others were refused ${refused} ${refused === 1 ? 'time' : 'times'} and retried until it was free.` + (missed.length ? ` ${missed.join(', ')} never got it before giving up.` : ' All three lanes had a turn.')
    : 'No lane got the lock.'
}
const busy = computed(() => LANES.some((l) => lanes[l].st === 'requesting'))
async function race(order: Lane[] = [...LANES].sort(() => Math.random() - 0.5)) {
  clearInterval(timer); reset(true); t0 = Date.now(); take.value = ''; firstWin = ''; refused = 0; wins = []
  if (await probe()) return liveRace(order)
  say(`race: ${order.join(' → ')} call SET NX at the same instant`)
  order.forEach((l) => { (lanes[l] as any).last = Date.now(); setNx(l) })
  timer = setInterval(tick, 50)
}
const presets = [
  { id: 'fair', label: 'fair race', ttl: 3000, w: [1200, 800, 1500] },
  { id: 'slow', label: 'slow holder (work > ttl)', ttl: 1000, w: [2500, 600, 600] },
  { id: 'long', label: 'long ttl', ttl: 8000, w: [1000, 1000, 1000] },
]
function usePreset(p: any) { ttl.value = p.ttl; ;[work.php, work.rust, work.go] = p.w; race() }
function reset(keep = false) {
  clearInterval(timer); timer = 0
  for (const l of LANES) Object.assign(lanes[l], { st: 'idle', token: '', end: 0 }); redis.val = ''; redis.exp = 0; log.value = []
  if (!keep) { prefix.value = 'laravel_cache:'; name.value = 'export:42'; ttl.value = 3000; work.php = 1200; work.rust = 800; work.go = 1500; preset.value = ''; take.value = ''; ctake.value = ''; for (const k in store) delete store[k]; ck.value = 'report:42'; cv.value = '"hello"' }
}
const pct = computed(() => (live() ? Math.max(0, ((redis.exp - now.value) / ttl.value) * 100) : 0))
const redisLine = computed(() => isLive.value ? `${prefix.value}demo-lock · SET NX PX 10000, compare-and-delete release` : (live() ? `${key.value} = "${redis.val}"  PTTL ${Math.max(0, redis.exp - now.value)}` : `${key.value}  (nil)`))

// cache part
const ck = ref('report:42'), cv = ref('"hello"'), ckOut = ref('')
const parsed = () => { try { return JSON.parse(cv.value) } catch { return cv.value } }
const redisKey = computed(() => prefix.value + ck.value)
const phpOut = computed(() => cacheValue(parsed()))
async function lc(op: 'put' | 'get' | 'forget' | 'remember') {
  const l = cl.value, k = encodeURIComponent(ck.value)
  const h = op === 'put' ? await post(lv.call, l, '/cache', { key: ck.value, value: cv.value }) : op === 'get' ? await lv.call(`/lane/${l}/cache?key=${k}`) : op === 'remember' ? await lv.call(`/lane/${l}/cache/remember`)
    : await post(lv.call, 'php', '/cache/forget', { key: ck.value })
  if (!h) return false
  const verb = { put: 'stored', get: 'read', forget: 'deleted', remember: 'ran remember on' }[op]
  ctake.value = h.status >= 400 ? `The request failed: the ${h.lane} lane answered HTTP ${h.status}.` : `The ${h.lane} lane ${verb} ${op === 'remember' ? 'the demo entry' : '“' + ck.value + '”'} (HTTP ${h.status}): ${h.text.trim().slice(0, 80) || 'empty reply'}`
  ckOut.value = `[${h.lane}] ${h.method} ${h.url} → HTTP ${h.status}  ${h.text.trim().slice(0, 240)}${op === 'forget' ? '   (forget exists on the php lane only; the Redis key is shared)' : ''}`
  return true
}
async function cput() { if (await lc('put')) return; cputSim() }
async function cget() { if (await lc('get')) return; cgetSim() }
async function cforget() { if (await lc('forget')) return; cforgetSim() }
async function cremember() { if (await lc('remember')) return; crememberSim() }
function cputSim() { store[redisKey.value] = { raw: phpOut.value, exp: Date.now() + 600000 }; ckOut.value = `SET ${redisKey.value} ${phpOut.value} EX 600`; ctake.value = `Stored ${cv.value} under “${ck.value}” for 10 minutes (offline simulation).` }
function cgetSim() { const e = store[redisKey.value]; ckOut.value = e ? `GET ${redisKey.value} → ${e.raw}` : `GET ${redisKey.value} → nil (miss)`; ctake.value = e ? `Found “${ck.value}”, stored as ${e.raw} (offline simulation).` : `“${ck.value}” is not in the cache, so a read comes back empty (offline simulation).` }
function cforgetSim() { const had = !!store[redisKey.value]; delete store[redisKey.value]; ckOut.value = `DEL ${redisKey.value} → ${had ? 1 : 0}`; ctake.value = had ? `Deleted “${ck.value}” (offline simulation).` : `There was no “${ck.value}” to delete (offline simulation).` }
function crememberSim() { const e = store[redisKey.value]; if (e) { ckOut.value = `remember: HIT ${e.raw}`; ctake.value = `“${ck.value}” was already cached, so remember returned it without running the code (offline simulation).` } else { cputSim(); ckOut.value = 'remember: MISS → closure ran → ' + ckOut.value; ctake.value = `“${ck.value}” was missing, so remember ran the code and stored the result (offline simulation).` } }
const dump = computed(() => `// Laravel RedisLock, same in all three lanes\nSET ${isLive.value ? prefix.value + 'demo-lock' : key.value} <owner> NX PX ${isLive.value ? 10000 : ttl.value}\n\n-- release (compare-and-delete)\n${LUA}\n`)
onBeforeUnmount(() => clearInterval(timer))
</script>

<template>
  <WidgetFrame title="Race three lanes for one lock" goal="Press “race for the lock”: PHP, Rust and Go all try to take the same lock at the same moment. Watch which lane wins and how the others wait their turn." :announce="announce" :live="lv.st.value" @reset="reset()">
    <Presets v-if="!isLive" v-model="preset" :items="presets" label="race" @pick="usePreset($event as any)" />
    <div v-if="!isLive" class="wg-row">
      <label class="wg-label" for="cl-p">prefix</label><input id="cl-p" v-model="prefix" class="wg-input" style="width:150px" spellcheck="false" />
      <label class="wg-label" for="cl-n">lock</label><input id="cl-n" v-model="name" class="wg-input" style="width:120px" spellcheck="false" />
      <label class="wg-label" for="cl-t">ttl {{ ttl }}ms</label><input id="cl-t" v-model.number="ttl" type="range" min="500" max="8000" step="100" class="wg-range" />
    </div>
    <div class="wg-row">
      <label v-for="l in LANES" :key="l" class="wg-check" :data-lane="l"><LanePill :lane="l" /> work {{ work[l] }}ms <input v-model.number="work[l]" type="range" min="200" max="4000" step="100" class="wg-range" :aria-label="`${l} work duration`" /></label>
    </div>
    <div class="wg-flow stack cl-v">
      <div class="wg-lanes">
        <LaneBox v-for="l in LANES" :key="l" :lane="l" :on="lanes[l].st === 'holding' || lanes[l].st === 'requesting'" :off="lanes[l].st === 'idle'" :sub="lanes[l].st + (lanes[l].st === 'holding' ? ' (working)' : '') + (seen[l] ? ' · answered: ' + seen[l] : '')" />
      </div>
      <PacketLine lane="proxy" :on="!!live() || busy" :fire="lanes.php.fire + lanes.rust.fire + lanes.go.fire" label="SET NX PX" />
      <LaneBox lane="redis" title="redis" :on="!!live() || busy" :sub="redisLine">
        <div role="progressbar" aria-label="lock TTL remaining" :aria-valuenow="Math.round(pct)" style="height:6px;background:var(--border);margin-top:6px"><div :style="{ width: pct + '%', height: '100%', background: pct < 25 ? 'var(--destructive)' : 'var(--signal)' }" /></div>
      </LaneBox>
    </div>
    <div class="wg-row"><button class="wg-btn primary" @click="race()">race for the lock</button><button class="wg-btn" @click="race(['rust', 'go', 'php'])">rust first</button><span class="wg-hint">losers retry every 250ms until the holder releases or the TTL expires</span></div>
    <div class="wg-log" aria-label="event log"><div v-for="(m, i) in log" :key="i + m" :class="{ 'wg-bad': m.includes('→ 0'), 'wg-ok': m.includes('→ OK') }"><Hl lang="log" :text="m" /></div><span v-if="!log.length" class="wg-dim">{{ isLive ? 'press “race”: each lane takes the same Redis lock for its work time; losers retry until it is released.' : 'press “race”. Try the slow-holder preset: the TTL expires mid-work, another lane steals the lock, and the slow holder\'s release is refused by the Lua script.' }}</span></div>
    <Takeaway :text="take" />
    <CodeOut :code="dump" file="RedisLock" copy-label="copy script" />
    <div class="wg-label">cache: <code>{{ prefix }}&lt;key&gt;</code> holds PHP-serialized values (integers stay raw)</div>
    <div class="wg-row">
      <template v-if="isLive"><span class="wg-label">via lane</span><button v-for="l in LANES" :key="l" type="button" class="wg-btn sm" :data-lane="l" :aria-pressed="cl === l" @click="cl = l">{{ l }}</button></template>
      <input v-model="ck" class="wg-input" style="width:130px" aria-label="cache key" spellcheck="false" /><input v-model="cv" class="wg-input grow" aria-label="value as JSON" spellcheck="false" />
      <button class="wg-btn" @click="cput">put</button><button class="wg-btn" @click="cget">get</button><button class="wg-btn" @click="cforget">forget</button><button class="wg-btn" @click="cremember">remember</button>
    </div>
    <div v-if="isLive" class="wg-hint">live: keys are <code>demo:&lt;key&gt;</code> in the shared Laravel cache (the lanes add the <code>demo:</code> prefix); the lane pill/line below is the lane that answered.</div>
    <div v-else class="wg-hint">value on the wire: <code class="wg-ok">{{ phpOut }}</code> → key <code>{{ redisKey }}</code></div>
    <div v-if="ckOut" class="wg-log" role="status"><Hl lang="log" :text="ckOut" /></div>
    <Takeaway :text="ctake" />
  </WidgetFrame>
</template>

<style scoped>
/* lanes in one row on top, the packet line and redis underneath, at every width */
.cl-v { flex-direction: column; }
.cl-v > .wg-line { flex-basis: 34px; width: 1px; height: auto; align-self: center; background: var(--edge); }
.cl-v > .wg-line.on { background: var(--c); }
.cl-v > .wg-line :deep(.wg-pkt) { top: 0; left: -4px; margin-left: 0; animation-name: wg-fly-y; }
.cl-v > .wg-line :deep(.wg-cap) { left: 14px; top: 8px; transform: none; }
</style>
