<script setup lang="ts">
// Proxy pins (proxy/pins.go). Same order as the proxy: pin first, then route map, then fallback lane.
import { computed, onMounted, ref, watch } from 'vue'
import { probe, useLive } from './kit/live'
import { csrf } from './kit/csrf'
import { globRe } from './kit/util'

type Kind = 'system' | 'page' | 'embed' | 'api' | 'plain'
type R = { m: string; p: string; kind: Kind; note: string }
const SETS: Record<string, { label: string; routes: R[] }> = {
  demo: { label: 'this stack (real requests)', routes: [
    { m: 'POST', p: '/livewire/update', kind: 'system', note: 'what wire:click posts' },
    { m: 'GET', p: '/livewire/livewire.min.js', kind: 'system', note: 'Livewire JS' },
    { m: 'GET', p: '/demo/livewire', kind: 'embed', note: 'Blade page listed in laneshift.pins' },
    { m: 'GET', p: '/search?q=a', kind: 'api', note: 'Alpine fetch from that page' },
    { m: 'GET', p: '/api/v2/products', kind: 'api', note: 'shadowed against PHP' },
    { m: 'GET', p: '/demo/session', kind: 'plain', note: 'no route: the fallback lane' },
  ] },
  counter: { label: 'counter app', routes: [
    { m: 'POST', p: '/livewire/update', kind: 'system', note: 'every wire:click' },
    { m: 'GET', p: '/livewire/livewire.min.js', kind: 'system', note: 'Livewire JS' },
    { m: 'GET', p: '/counter', kind: 'page', note: 'Route::get(…, Counter::class)' },
    { m: 'GET', p: '/search', kind: 'api', note: 'Alpine fetch from the page' },
    { m: 'GET', p: '/api/stats', kind: 'api', note: 'wire:init JSON' },
    { m: 'POST', p: '/cart/add', kind: 'plain', note: 'ordinary form post' },
  ] },
  hashed: { label: 'hashed prefix + uploads', routes: [
    { m: 'POST', p: '/livewire-8f3a1c/update', kind: 'system', note: 'Livewire 3.6 hashed update URI' },
    { m: 'POST', p: '/livewire-8f3a1c/upload-file', kind: 'system', note: 'WithFileUploads' },
    { m: 'GET', p: '/livewire-8f3a1c/preview-file/abc.png', kind: 'system', note: 'temporary preview' },
    { m: 'GET', p: '/posts/{post}/edit', kind: 'page', note: 'full-page component, route parameter' },
    { m: 'GET', p: '/reports/export', kind: 'api', note: 'heavy CSV, the one to migrate' },
    { m: 'GET', p: '/api/posts', kind: 'api', note: 'JSON list' },
  ] },
  blade: { label: 'component in a Blade page', routes: [
    { m: 'POST', p: '/livewire/update', kind: 'system', note: 'every wire:click' },
    { m: 'GET', p: '/dashboard', kind: 'embed', note: 'Blade view with <livewire:stats />' },
    { m: 'GET', p: '/api/widgets', kind: 'api', note: 'JSON for the dashboard' },
  ] },
}
const BUILTIN = ['/livewire*/update', '/livewire*/upload-file', '/livewire*/preview-file/*', '/livewire*/livewire.js', '/livewire*/livewire.min.js', '/livewire*/livewire.min.js.map', '/livewire*/livewire.csp.min.js']
const KIND: Record<Kind, string> = { system: 'Livewire', page: 'Livewire page', embed: 'embeds Livewire', api: 'JSON / fragment', plain: 'plain route' }

const set = ref('counter')
const fallback = ref<'php' | 'rust' | 'go'>('rust')
const apiLane = ref<'php' | 'rust' | 'go'>('rust')
const badRule = ref(false)
const listed = ref(true)
const sendFail = ref('')
const log = ref<{ t: string; req: string; lane: string; why: string }[]>([])

const routes = computed(() => SETS[set.value].routes.map((r) => (set.value === 'demo' && r.kind === 'system' ? { ...r, p: real.value[r.m] || r.p } : r)))
// "this stack": no rules to edit, every answer comes from a request through the proxy (X-Laneshift-Lane / -Pinned).
const { st, call } = useLive()
const isDemo = computed(() => set.value === 'demo')
const got = ref<Record<string, { lane: string; why: string; status: number }>>({})
const real = ref<Record<string, string>>({}) // Livewire's update and script URIs as this app prints them (they can carry a hashed prefix)
const snapshot = ref('') // the page's own component, so the POST is a real (no-op) Livewire round trip
async function discover() {
  const h = await call('/demo/livewire', { redirect: 'follow' })
  const path = (u?: string) => (u ? new URL(u, location.href).pathname : '')
  const js = path(h?.text.match(/src="([^"]*livewire[^"]*\.js[^"]*)"/)?.[1]), up = path(h?.text.match(/data-update-uri="([^"]+)"/)?.[1])
  real.value = { GET: js, POST: up }
  // the demo page fetches the component as a fragment (PHP renders and signs it), so the snapshot is there
  const c = await call('/demo/livewire/counter')
  snapshot.value = c ? new DOMParser().parseFromString(c.text, 'text/html').querySelector('[wire\\:snapshot]')?.getAttribute('wire:snapshot') ?? '' : ''
}
// online there is only this stack (GETs plus a no-op Livewire round trip, so it is sent on load); the made-up route sets are static hosting
onMounted(async () => { if (await probe()) { set.value = 'demo'; await discover(); await sendAll() } })
const glob = (p: string) => p.replace(/\{[^}]+\}/g, '*')
const sample = (p: string) => p.replace(/\{[^}]+\}/g, 'x')
const rules = computed(() => {
  const r: { path: string; lane: string }[] = [{ path: '/api/*', lane: apiLane.value }, { path: '/search*', lane: apiLane.value }, { path: '/reports/*', lane: apiLane.value }]
  if (badRule.value) r.unshift({ path: set.value === 'hashed' ? '/posts/*' : set.value === 'blade' ? '/dashboard*' : '/counter*', lane: 'rust' })
  return r
})
// exported pins: the router's Livewire routes + page components, plus config('laneshift.pins') for Blade-embedded ones
const exported = computed(() => routes.value.filter((r) => r.kind === 'page' || r.kind === 'system' || (r.kind === 'embed' && listed.value)).map((r) => glob(r.p)))
const pins = computed(() => [...BUILTIN, ...exported.value])

function resolve(r: R) {
  const path = sample(r.p)
  const pin = pins.value.find((g) => globRe(g).test(path))
  if (pin) return { lane: 'php', why: `pinned (${pin})`, pinned: true }
  const rule = rules.value.find((x) => globRe(x.path).test(path))
  if (rule) return { lane: rule.lane, why: `route ${rule.path}`, pinned: false }
  return { lane: fallback.value, why: `fallback_lane=${fallback.value}`, pinned: false }
}
const rows = computed(() => routes.value.map((r) => ({ r, ...(isDemo.value ? got.value[r.m + r.p] ?? { lane: '', why: 'not sent yet', status: 0 } : { ...resolve(r), status: 0 }) })))
const broken = (x: { r: R; lane: string }) => !!x.lane && x.lane !== 'php' && (x.r.kind === 'system' || x.r.kind === 'page' || x.r.kind === 'embed')
const moved = computed(() => rows.value.filter((x) => x.r.kind === 'api' && !!x.lane && x.lane !== 'php').length)
const conflicts = computed(() => rules.value.filter((x) => x.lane !== 'php' && routes.value.some((r) => (r.kind === 'system' || r.kind === 'page' || (r.kind === 'embed' && listed.value)) && (globRe(x.path).test(sample(r.p)) || globRe(glob(r.p)).test(x.path.replace(/\*/g, 'x'))))))
const stuck = computed(() => rows.value.filter(broken))

async function sendAll() { for (const x of [...rows.value]) await send(x) }
async function send(x: (typeof rows.value)[number]) {
  if (isDemo.value) {
    const h = await call(x.r.p, x.r.m === 'POST' ? { json: { _token: await csrf(), components: [{ snapshot: snapshot.value, updates: {}, calls: [] }] }, headers: { 'X-Livewire': '1' } } : { redirect: 'follow' })
    if (!h) { sendFail.value = st.value.why || 'the stack did not answer'; return }
    sendFail.value = ''
    const pin = h.headers['x-laneshift-pinned']
    got.value = { ...got.value, [x.r.m + x.r.p]: { lane: h.lane, status: h.status, why: pin ? `pinned: ${pin}` : 'route map / fallback' } }
    x = { r: x.r, ...got.value[x.r.m + x.r.p] }
  }
  log.value = [{ t: new Date().toISOString().slice(11, 19), req: `${x.r.m} ${sample(x.r.p)}`, lane: x.lane, why: x.why }, ...log.value].slice(0, 8)
}
const offline = computed(() => st.value.mode === 'simulated')
function reset() { sendFail.value = ''; got.value = {}; set.value = offline.value ? 'counter' : 'demo'; fallback.value = 'rust'; apiLane.value = 'rust'; badRule.value = false; listed.value = true; log.value = [] }
watch(set, () => { log.value = []; listed.value = true })
const take = computed(() => {
  if (sendFail.value) return 'The request failed: ' + sendFail.value + '.'
  const l = log.value[0]; if (!l) return ''
  const how = isDemo.value ? '' : ' Worked out in your browser from the rules above.'
  const sum = stuck.value.length ? ` ${stuck.value.length} Livewire route${stuck.value.length === 1 ? '' : 's'} would now reach a lane that cannot run ${stuck.value.length === 1 ? 'it' : 'them'}.` : ' Every Livewire route is still on PHP.'
  return `${l.req} was answered by ${l.lane} (${l.why}).${how}${sum}`
})
const preset = ref('')
const P = [{ id: 'ok', label: 'API moves, Livewire stays' }, { id: 'bad', label: 'wrong rule over a page' }, { id: 'forgot', label: 'forgot to pin a Blade page' }, { id: 'php', label: 'fallback back to php' }]
function apply(id: string) {
  reset(); preset.value = id; set.value = 'counter'
  if (id === 'bad') badRule.value = true
  if (id === 'forgot') { set.value = 'blade'; listed.value = false }
  if (id === 'php') { fallback.value = 'php'; apiLane.value = 'php' }
}
const ann = computed(() => `${moved.value} API route${moved.value === 1 ? '' : 's'} on a lane, ${stuck.value.length} Livewire route${stuck.value.length === 1 ? '' : 's'} off php`)
const doctor = computed(() => [
  ...conflicts.value.map((x) => `✘ route '${x.path}' → ${x.lane} matches a Livewire route; the proxy pins it to php anyway, so narrow the rule (e.g. '${x.path.replace(/\/?\*$/, '')}/api/*') or remove it`),
  ...(conflicts.value.length ? [] : [`✔ Livewire routes stay on php (${exported.value.length} pinned)`]),
  ...(fallback.value !== 'php' ? [`i fallback_lane is ${fallback.value}; Livewire routes are pinned to php and not affected`] : []),
].join('\n'))
const code = computed(() => [
  { id: 'doctor', label: 'doctor', code: doctor.value + '\n' },
  { id: 'cfg', label: 'config', code: `"fallback_lane": "${fallback.value}",\n"pins": [\n${[...new Set(exported.value)].map((g) => `  {"path": "${g}", "reason": "livewire"}`).join(',\n')}\n]\n// built in, always on:\n// ${BUILTIN.join('  ')}\n` },
  { id: 'php', label: 'laneshift.php', lane: 'php', code: `// Livewire's own routes and full-page components are pinned by laneshift:export-config.\n// A Blade page that embeds <livewire:x /> is an ordinary route: list it.\n'pins' => [${listed.value ? "'/dashboard'" : ''}],\n` },
])
</script>

<template>
  <WidgetFrame title="See which language answers each route" goal="Press send on a route and see whether PHP, Rust or Go answered it. Livewire pages and updates must stay on PHP (they are pinned there); plain API routes may move to another language." :live="st" :announce="ann" @reset="reset()">
    <Presets v-if="offline" v-model="preset" :items="P" label="try" @pick="apply($event.id)" />
    <div v-if="offline" class="wg-row">
      <label class="wg-check"><span class="wg-label">route set</span>
        <Select v-model="set" aria-label="route set"><option v-for="(s, k) in SETS" :key="k" :value="k">{{ s.label }}</option></Select></label>
      <label v-if="!isDemo" class="wg-check"><span class="wg-label">fallback_lane</span>
        <Select v-model="fallback" aria-label="fallback lane"><option>php</option><option>rust</option><option>go</option></Select></label>
      <label v-if="!isDemo" class="wg-check"><span class="wg-label">API rules →</span>
        <Select v-model="apiLane" aria-label="lane for the API rules"><option>php</option><option>rust</option><option>go</option></Select></label>
    </div>
    <button v-if="isDemo" type="button" class="wg-btn sm primary" style="justify-self:start" @click="sendAll">send all {{ rows.length }} for real</button>
    <div v-else class="wg-row">
      <label class="wg-check"><input v-model="badRule" type="checkbox" /> add a rule that matches a Livewire route (mistake)</label>
      <label v-if="set === 'blade'" class="wg-check"><input v-model="listed" type="checkbox" /> page listed in <code>laneshift.pins</code></label>
    </div>
    <div style="overflow-x:auto"><table class="wg-table" style="width:100%;border-collapse:collapse">
      <thead><tr><th align="left">request</th><th align="left">what it is</th><th align="left">answered by</th><th align="left">why</th><th /></tr></thead>
      <tbody>
        <tr v-for="x in rows" :key="x.r.m + x.r.p">
          <td><code>{{ x.r.m }} {{ x.r.p }}</code></td>
          <td class="wg-dim">{{ KIND[x.r.kind] }} <span v-if="x.r.note">· {{ x.r.note }}</span></td>
          <td><LanePill v-if="x.lane" :lane="x.lane as any" /><span v-else class="wg-dim">?</span> <span v-if="x.status" class="wg-dim">{{ x.status }}</span> <b v-if="broken(x)" class="wg-bad" title="a lane cannot run this">breaks</b></td>
          <td class="wg-dim">{{ x.why }}</td>
          <td><button type="button" class="wg-btn sm" @click="send(x)">send</button></td>
        </tr>
      </tbody>
    </table></div>
    <p class="wg-hint"><b :class="stuck.length ? 'wg-bad' : 'wg-ok'">{{ stuck.length ? stuck.length + ' Livewire route(s) would reach a lane' : 'Livewire routes all on php' }}</b> · {{ moved }} API route{{ moved === 1 ? '' : 's' }} served by a lane</p>
    <div>
      <span class="wg-label">what the proxy did</span>
      <ul class="wg-log" style="margin:2px 0 0;list-style:none;padding:6px 10px;max-height:150px">
        <li v-if="!log.length" class="wg-dim">press send on a row</li>
        <li v-for="(l, i) in log" :key="i"><span class="wg-dim">{{ l.t }}</span> <code>{{ l.req }}</code> → <LanePill :lane="l.lane as any" /> <span class="wg-dim">{{ l.why }}</span></li>
      </ul>
    </div>
    <Takeaway :text="take" />
    <CodeOut v-if="!isDemo" :tabs="code" copy-label="copy" />
  </WidgetFrame>
</template>

<style>
/* the frame body is a grid with an auto column: one long code line would stretch the whole widget */
.wg[aria-label="See which language answers each route"] > .wg-body { grid-template-columns: minmax(0, 1fr); }
</style>
