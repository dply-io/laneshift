<script setup lang="ts">
// Unmatched requests go to the fallback lane, pinned routes keep php, GET/HEAD retry once on php when the fallback fails.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { probe, useLive } from './kit/live'

type Lane = string
type Req = { method: string; path: string; pinned: boolean }
// A tiny site: what a visitor asks for. `pinned` = a route with lane: php (artisan pages, writes).
const STREAM: Req[] = [
  { method: 'GET', path: '/shop', pinned: false }, { method: 'GET', path: '/demo/home', pinned: false },
  { method: 'GET', path: '/demo/doctor', pinned: true }, { method: 'POST', path: '/cart/add', pinned: true },
  { method: 'GET', path: '/assets/app.js', pinned: false }, { method: 'GET', path: '/docs/', pinned: false },
  { method: 'GET', path: '/demo/ops', pinned: true }, { method: 'GET', path: '/demo/session', pinned: false },
  { method: 'HEAD', path: '/demo/cache', pinned: false }, { method: 'GET', path: '/demo/queue', pinned: false },
]
const fallback = ref<Lane>('php')
const failover = ref(true)
const down = ref(false) // the fallback lane (when it is not php) is answering 5xx
const running = ref(true)
const n = ref(0)
const served = ref<Record<Lane, number>>({})
const failovers = ref(0)
const errors = ref(0)
const log = ref<{ i: number; req: Req; lane: Lane | 'x'; note: string }[]>([])
const flash = ref<Lane | ''>('')
const lfail = ref('')

// Live: real GET/HEADs through the proxy, on click only. /demo/widgets/probe is matched by no route and every lane serves it;
// ?down=1 makes a rust or go lane answer 503, which is what exercises fallback_failover. /demo/events is pinned to php.
const LIVE: Req[] = [
  { method: 'GET', path: '/demo/widgets/probe', pinned: false }, { method: 'HEAD', path: '/demo/widgets/probe', pinned: false },
  { method: 'GET', path: '/demo/session', pinned: false }, { method: 'GET', path: '/demo/events', pinned: true },
]
const { st, call } = useLive()
const isLive = computed(() => st.value.mode !== 'simulated')
const proxy = ref<{ lane: Lane; source: string; configured: Lane; failover: string | null; failovers: number; lanes: Lane[] } | null>(null)
const lanes = computed(() => proxy.value?.lanes ?? ['php', 'rust', 'go']) // live: whatever the proxy has configured
const busy = ref(false)
async function status() {
  // same access as the console; 'demo' is the demo stack's local token. Elsewhere this answers 401 and the widget keeps its own state.
  const h = await call('/__laneshift/fallback', { headers: { Authorization: 'Bearer demo' } })
  if (h?.json?.lane) { proxy.value = h.json; fallback.value = h.json.lane; failover.value = h.json.failover === 'php' }
}
async function send() {
  busy.value = true; lfail.value = ''
  for (const req of LIVE) {
    const path = req.path === '/demo/widgets/probe' && down.value ? req.path + '?down=1' : req.path
    const h = await call(path, { method: req.method, redirect: 'follow' })
    if (!h) { lfail.value = (st.value.why || 'no answer').replace(/^request failed: /, ''); break }
    const failed = h.headers['x-laneshift-failover']
    const lane = (h.status < 400 && lanes.value.includes(h.lane) ? h.lane : 'x') as Lane | 'x'
    if (failed) { failovers.value++; errors.value++ } // a failover is still an error for the lane that failed
    if (lane === 'x') errors.value++; else served.value[lane] = (served.value[lane] ?? 0) + 1
    n.value++
    log.value = [{ i: n.value, req: { ...req, path }, lane, note: failed ? `${failed} answered 5xx: retried once on php` : req.pinned ? 'pinned: lane php' : `HTTP ${h.status}` }, ...log.value].slice(0, 9)
    flash.value = lane === 'x' ? '' : lane
  }
  busy.value = false
  await status()
}
function step() {
  if (isLive.value) return send()
  const req = STREAM[n.value % STREAM.length]
  n.value++
  let lane: Lane | 'x' = req.pinned ? 'php' : fallback.value
  let note = req.pinned ? 'pinned: lane php' : lane === 'php' ? 'fallback is php' : 'no route matched: fallback'
  if (!req.pinned && lane !== 'php' && down.value) {
    const idempotent = req.method === 'GET' || req.method === 'HEAD'
    if (failover.value && idempotent) { lane = 'php'; failovers.value++; errors.value++; note = `${fallback.value} answered 5xx: retried once on php (counts as an error for ${fallback.value})` }
    else { lane = 'x'; errors.value++; note = idempotent ? `${fallback.value} answered 5xx (fallback_failover off)` : `${fallback.value} 5xx: ${req.method} is never retried` }
  }
  if (lane !== 'x') served.value[lane] = (served.value[lane] ?? 0) + 1
  log.value = [{ i: n.value, req, lane, note }, ...log.value].slice(0, 9)
  flash.value = lane === 'x' ? '' : lane
}
const take = computed(() => {
  const e = log.value[0]
  if (lfail.value) return `The request failed: ${lfail.value}.`
  if (!e) return ''
  const r = `${e.req.method} ${e.req.path}`
  if (e.lane === 'x') return `${r} got an error and was not retried: ${e.note}.`
  if (e.note.includes('retried')) return `${r} first went to ${fallback.value}, which failed, so the proxy tried php once and php answered.`
  if (e.req.pinned) return `${r} always goes to php, because that route is pinned there. It was answered by php.`
  return `${r} matches no route, so it went to the fallback lane and ${e.lane} answered.`
})
const total = computed(() => Object.values(served.value).reduce((a, b) => a + b, errors.value))
const pct = (l: Lane) => (total.value ? Math.round((100 * (served.value[l] ?? 0)) / total.value) : 0)
const flip = (l: Lane) => { if (l === 'php') down.value = false; if (isLive.value) return; fallback.value = l }
const reset = () => { n.value = 0; served.value = {}; failovers.value = 0; errors.value = 0; log.value = []; down.value = false; if (isLive.value) return status(); fallback.value = 'php'; failover.value = true; running.value = true }

let iv: number | undefined
// offline only: the simulation autoplays; a real stack gets requests when you ask for them
onMounted(async () => {
  if (await probe()) await status()
  else iv = window.setInterval(() => running.value && step(), 700)
})
onBeforeUnmount(() => clearInterval(iv))
</script>

<template>
  <WidgetFrame title="Pick who answers everything else" goal="Press a lane button (or send requests) to see which lane answers pages that no route claims, and what happens when that lane breaks." :live="st" note="live mode reads the proxy and probes it; the demo keeps php as its fallback, so switching is simulated-only" :announce="`fallback lane ${fallback}, ${failovers} failovers`" @reset="reset">
    <div class="wg-row">
      <span class="wg-label">serve everything with</span>
      <button v-for="l in lanes" :key="l" type="button" class="wg-btn" :aria-pressed="fallback === l" @click="flip(l)" :disabled="isLive">{{ l }}</button>
      <span class="wg-hint"><template v-if="isLive">the demo keeps php; in your app it is </template><template v-else>= </template><code>php artisan laneshift:fallback {{ fallback }}</code></span>
    </div>
    <div class="wg-row">
      <label class="wg-check"><input v-model="failover" type="checkbox" :disabled="isLive"> fallback_failover = {{ failover ? 'php' : 'off' }}<span v-if="isLive" class="wg-dim"> (config)</span></label>
      <label class="wg-check"><input v-model="down" type="checkbox" :disabled="fallback === 'php'"> {{ fallback === 'php' ? 'fallback lane down (pick rust or go)' : isLive ? fallback + ' answers 503 on the probe path' : fallback + ' lane answers 5xx' }}</label>
      <button v-if="isLive" type="button" class="wg-btn sm primary" :disabled="busy" @click="send">send {{ LIVE.length }} real requests</button>
      <template v-else>
        <button type="button" class="wg-btn sm" @click="running = !running">{{ running ? 'pause' : 'resume' }}</button>
        <button type="button" class="wg-btn sm" :disabled="running" @click="step">step</button>
      </template>
      <span v-if="isLive && proxy" class="wg-hint">proxy says: {{ proxy.lane }} (from {{ proxy.source }}), {{ proxy.failovers }} failovers since start</span>
    </div>
    <div class="wg-lanes" aria-label="Where the requests went">
      <div v-for="l in lanes" :key="l" class="wg-box" :class="{ on: flash === l }" :data-lane="l">
        <b>{{ l }}</b>{{ served[l] ?? 0 }} served · {{ pct(l) }}%
        <div :style="{ height: '4px', marginTop: '6px', width: pct(l) + '%', background: 'var(--c)', transition: 'width .3s' }" />
      </div>
    </div>
    <div class="wg-box"><b>failovers</b>{{ failovers }} retried on php<span v-if="errors" class="wg-bad"> · {{ errors }} errors</span></div>
    <Takeaway :text="take" />
    <ol class="wg-log" aria-label="Request stream" style="list-style: none; margin: 0; padding: 0; display: grid; gap: 3px">
      <li v-for="e in log" :key="e.i" class="wg-row" style="gap: 8px">
        <span class="wg-dim">#{{ e.i }}</span>
        <code style="min-width: 17ch">{{ e.req.method }} {{ e.req.path }}</code>
        <span>→</span>
        <LanePill :lane="e.lane === 'x' ? 'none' : e.lane">{{ e.lane === 'x' ? '502' : e.lane }}</LanePill>
        <span class="wg-hint">{{ e.note }}</span>
      </li>
      <li v-if="!log.length" class="wg-hint">{{ isLive ? 'nothing sent yet' : 'waiting for the first request…' }}</li>
    </ol>
  </WidgetFrame>
</template>
