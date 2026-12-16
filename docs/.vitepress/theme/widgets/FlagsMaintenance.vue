<script setup lang="ts">
// Shared feature flags (crc32 bucketing) + maintenance mode (Laneshift\Maintenance::decide + bypass cookie).
import { computed, ref, watch } from 'vue'
import { evaluate, phpArr, type Flag } from './lib/flags.ts'
import { lane as mlane, bypassCookie, type Decision, type Payload } from './lib/maintenance.ts'
import { crc32 } from './lib/hash.ts'

import { useLive, useServer } from './kit/live'
import { csrf, post } from './kit/lanes'

// Online the dots come from Laneshift\Flags and the decision table from Laneshift\Maintenance on the PHP lane; lib/*.ts is the static copy.
// ---- live: flags are written by the go lane into the shared Laravel cache and read back by the rust and go lanes;
// the maintenance drill writes the real storage/framework/down file, probes every lane, and ALWAYS brings the stack back up.
const lv = useLive()
const isLive = computed(() => lv.st.value.mode !== 'simulated')
type Rd = { lane: string; status: number; text: string }
const saveTake = ref(''), drillTake = ref(''), touched = ref(false)
const rdFlag = ref<Rd[]>([]), drill = ref<(Rd & { retry: string; path: string })[]>([]), drillBusy = ref(false), liveNote = ref('')
const short = (h: any): Rd => ({ lane: h.lane, status: h.status, text: JSON.stringify(h.json ?? h.text).slice(0, 360) })
async function liveFlag() {
  const body = { name: name.value, enabled: f.value.enabled, percentage: f.value.percentage, users: flag.value.users }
  const w = await post(lv.call, 'go', '/features', body); if (!w) { saveTake.value = 'The request failed: the stack did not answer.'; return }
  const out: Rd[] = [{ ...short(w), text: 'POST /lane/go/features ' + JSON.stringify(body) + ' → ' + short(w).text }]
  if (w.status === 422) liveNote.value = 'the demo lanes only manage the flags new-checkout and dark-banner: ' + (w.json?.error ?? '')
  else liveNote.value = ''
  const r = await lv.call('/lane/rust/flags'); if (r) out.push({ ...short(r), text: 'GET /lane/rust/flags (lists the lane-banner flag hash, not new-checkout) → ' + JSON.stringify(r.json?.flags ?? []) })
  const g = await lv.call('/lane/go/features');  if (g) out.push({ ...short(g), text: 'GET /lane/go/features → ' + JSON.stringify((g.json?.flags ?? []).filter((x: any) => x.name === name.value)) })
  rdFlag.value = out
  const back = (g?.json?.flags ?? []).filter((x: any) => x.name === name.value).length
  saveTake.value = w.status >= 400 ? `The request failed: the go lane answered HTTP ${w.status}${w.json?.error ? ' (' + w.json.error + ')' : ''}.` : `Saved “${name.value}” through the go lane (HTTP ${w.status}), then read it back: the go lane lists ${back} matching flag${back === 1 ? '' : 's'}${r ? ` and the rust lane answered HTTP ${r.status}` : ''}.`
}
async function liveDrill() {
  drillBusy.value = true; drill.value = []
  try {
    await csrf(lv.call)  // fetch the token while the app is still up
    const d = await post(lv.call, 'go', '/maintenance/down', {}); if (!d) return
    drill.value.push({ ...short(d), text: 'php artisan down equivalent: wrote storage/framework/down (retry 30)', retry: '', path: 'POST /lane/go/maintenance/down' })
    for (const l of ['php', 'rust', 'go'] as const) { const h = await lv.call(`/lane/${l}/session`); if (h) drill.value.push({ ...short(h), text: h.status === 503 ? 'Service Unavailable' : 'passed', retry: h.headers['retry-after'] ?? '', path: `GET /lane/${l}/session` }) }
  } finally {
    const u = await post(lv.call, 'go', '/maintenance/up', {})
    if (u) drill.value.push({ ...short(u), text: 'removed the down file, stack is up again', retry: '', path: 'POST /lane/go/maintenance/up' })
    drillBusy.value = false
    const dn = drill.value.find((r) => r.path.endsWith('/down')), probes = drill.value.filter((r) => r.path.startsWith('GET')), up = drill.value.find((r) => r.path.endsWith('/up'))
    drillTake.value = !dn ? 'The request failed: the stack did not answer, so the site was never taken down.' : dn.status >= 400 ? `The request failed: taking the site down answered HTTP ${dn.status}.${dn.status === 403 ? ' Sign in to the demo first.' : ''}`
      : `While the site was down: ${probes.map((p) => `${p.lane} answered ${p.status}${p.status === 503 ? ' (maintenance)' : ''}`).join(', ') || 'no lane was probed'}. ` + (up && up.status < 400 ? 'The site was then brought back up.' : 'Bringing the site back up did not succeed: check it by hand.')
  }
}
const tab = ref<'flags' | 'maint'>('flags')
const name = ref('new-checkout')
const f = ref<Flag>({ enabled: true, percentage: 25, users: [], lanes: [] })
const usersTxt = ref('')
const curLane = ref<'rust' | 'go' | 'php'>('rust')
const from = ref(1)
const sel = ref<string | null>('1')
const N = 200
const ids = computed(() => Array.from({ length: N }, (_, i) => String(Math.max(0, from.value | 0) + i)))
const flag = computed<Flag>(() => ({ ...f.value, users: usersTxt.value.split(',').map((s) => s.trim()).filter(Boolean) }))
const offline = computed(() => lv.st.value.mode === 'simulated')
const flagSrv = useServer<{ on: boolean[]; guest: boolean }>(() => '/lane/php/widgets/flags', () => ({ name: name.value, lane: curLane.value, ids: ids.value, flag: { ...flag.value, percentage: Number(flag.value.percentage) || 0 } }))
const res = computed(() => (offline.value ? ids.value.map((id) => evaluate(name.value, flag.value, curLane.value, { id })) : ids.value.map((_, i) => ({ on: !!flagSrv.data.value?.on[i], reason: '' }))))
const onCount = computed(() => res.value.filter((r) => r.on).length)
const one = computed(() => {
  if (offline.value) return evaluate(name.value, flag.value, curLane.value, { id: sel.value })
  const on = sel.value === null ? !!flagSrv.data.value?.guest : !!res.value[ids.value.indexOf(sel.value)]?.on
  return { on, reason: `Laneshift\\Flags::enabled() on the PHP lane, lane ${curLane.value}` }
})
const toggleLane = (l: string) => { const a = f.value.lanes; f.value.lanes = a.includes(l) ? a.filter((x) => x !== l) : [...a, l] }
const fp = [
  { id: 'half', label: '50% rollout' }, { id: 'canary', label: '5% + allowlist' }, { id: 'rust', label: 'rust lane only' }, { id: 'off', label: 'kill switch' }, { id: 'full', label: '100%' },
]
function applyFlag(id: string) {
  usersTxt.value = ''
  if (id === 'half') f.value = { enabled: true, percentage: 50, users: [], lanes: [] }
  if (id === 'canary') { f.value = { enabled: true, percentage: 5, users: [], lanes: [] }; usersTxt.value = '7, 42' }
  if (id === 'rust') { f.value = { enabled: true, percentage: 100, users: [], lanes: ['rust'] }; curLane.value = 'go' }
  if (id === 'off') f.value = { enabled: false, percentage: 100, users: [], lanes: [] }
  if (id === 'full') f.value = { enabled: true, percentage: 100, users: [], lanes: [] }
}
function gkey(e: KeyboardEvent) {
  const d: Record<string, number> = { ArrowRight: 1, ArrowLeft: -1, ArrowDown: 20, ArrowUp: -20 }
  if (!(e.key in d) || sel.value === null) return
  const i = ids.value.indexOf(sel.value) + d[e.key]
  if (i >= 0 && i < N) { sel.value = ids.value[i]; e.preventDefault(); (document.getElementById('fm-d-' + sel.value) as HTMLElement | null)?.focus() }
}

// ---- maintenance
const down = ref(true), exceptTxt = ref('/health-check, admin/*'), secret = ref('s3cret-bypass'), retry = ref(60), refresh = ref(0), redirect = ref(''), status = ref(503)
const unreadable = ref(false), template = ref(false)
const reqPath = ref('/checkout'), cookieMode = ref<'none' | 'valid' | 'tampered'>('none')
const payload = computed<Payload | null | 'unreadable'>(() => !down.value ? null : unreadable.value ? 'unreadable' : {
  except: exceptTxt.value.split(',').map((s) => s.trim()).filter(Boolean), secret: secret.value || undefined, retry: retry.value || undefined,
  refresh: refresh.value || undefined, redirect: redirect.value || undefined, status: status.value, template: template.value ? 'errors/maintenance.html' : undefined })
const dec = ref<Decision | null>(null), cookieShown = ref('')
let tok = 0
async function run() {
  const my = ++tok
  let c: string | null = null
  if (cookieMode.value !== 'none' && secret.value) { const b = await bypassCookie(secret.value); c = cookieMode.value === 'valid' ? b.value : (await bypassCookie(secret.value + 'x')).value }
  const d = await mlane((reqPath.value.trim() || '/').split('?')[0], payload.value, c)
  if (my === tok) { dec.value = d; cookieShown.value = c ? c.slice(0, 40) + '…' : '' }
}
watch([payload, reqPath, cookieMode], () => offline.value && run(), { immediate: true, deep: true })
watch(offline, (v) => v && run())
const maintSrv = useServer<Decision & { cookie: string }>(() => '/lane/php/widgets/maintenance', () => ({
  path: (reqPath.value.trim() || '/'), cookie: cookieMode.value, unreadable: payload.value === 'unreadable',
  payload: payload.value === 'unreadable' ? {} : payload.value,
}))
watch(maintSrv.data, (d) => { if (d) { dec.value = d; cookieShown.value = d.cookie } })
const mp = [
  { id: 'plain', label: 'php artisan down' }, { id: 'retry', label: '--retry=60 --refresh=15' }, { id: 'redir', label: '--redirect=/maintenance' }, { id: 'secret', label: 'bypass secret' }, { id: 'bad', label: 'corrupt down file' },
]
const secretPath = computed(() => '/' + secret.value)
function applyM(id: string) {
  down.value = true; unreadable.value = false; template.value = false; redirect.value = ''; refresh.value = 0; retry.value = 0; status.value = 503; exceptTxt.value = ''; cookieMode.value = 'none'; reqPath.value = '/checkout'
  if (id === 'retry') { retry.value = 60; refresh.value = 15 }
  if (id === 'redir') { redirect.value = '/maintenance'; reqPath.value = '/checkout' }
  if (id === 'secret') { reqPath.value = secretPath.value }
  if (id === 'bad') unreadable.value = true
}
const q = (s: string) => `'${s}'`
const artisan = computed(() => !down.value ? '# app is up: delete storage/framework/down  (php artisan up)'
  : ['php artisan down', secret.value && `--secret=${q(secret.value)}`, retry.value && `--retry=${retry.value}`, refresh.value && `--refresh=${refresh.value}`, redirect.value && `--redirect=${redirect.value}`, status.value !== 503 && `--status=${status.value}`, ...exceptTxt.value.split(',').map((s) => s.trim()).filter(Boolean).map((e) => `--except=${e}`)].filter(Boolean).join(' \\\n  '))
const mcode = computed(() => [
  { id: 'php', label: 'PHP', lane: 'php', code: artisan.value + '\n\n# storage/framework/down is JSON the lanes read:\n' + JSON.stringify(payload.value === 'unreadable' ? '<<garbage>>' : payload.value ?? 'absent', null, 2) },
  { id: 'rust', label: 'Rust', lane: 'rust', code: `// crates/laneshift: honours the same down file\nlet app = laneshift::Laneshift::from_env()?;\n// lane middleware answers 503/redirect/bypass exactly like PreventRequestsDuringMaintenance\nlet router = app.wrap(router);${secret.value ? `\n// bypass: GET /${secret.value} sets laravel_maintenance (needs maintenance.bypass=true in config)` : ''}` },
  { id: 'go', label: 'Go', lane: 'go', code: `// go/ module: same file, same rules\nls := laneshift.FromEnv()\nhandler := ls.Maintenance(mux) // 503 + Retry-After / Refresh, except paths, secret cookie` },
])
const fcode = computed(() => [
  { id: 'php', label: 'PHP', lane: 'php', code: `php artisan laneshift:flags set ${name.value} --percentage=${f.value.percentage}${f.value.enabled ? '' : ' --off'}${flag.value.users.length ? ' --users=' + flag.value.users.join(',') : ''}${f.value.lanes.length ? ' --lanes=' + f.value.lanes.join(',') : ''}\n\n// stored at <cache_prefix>laneshift:feature:${name.value}\n${phpArr(flag.value)}\n\nLaneshift\\Flags::enabled('${name.value}', $user->id);` },
  { id: 'rust', label: 'Rust', lane: 'rust', code: `// Features::enabled(name, who) - crc32("${name.value}:<id>") % 100 < ${f.value.percentage}\nlet on = features.enabled("${name.value}", Some("${sel.value ?? '42'}")).await?;\nif on { /* new path */ }` },
  { id: 'go', label: 'Go', lane: 'go', code: `on, err := features.Enabled(ctx, "${name.value}", "${sel.value ?? '42'}")\nif on { /* new path */ }` },
])
watch([tab, name, f, usersTxt, curLane, from, sel, down, unreadable, template, exceptTxt, secret, retry, refresh, redirect, status, reqPath, cookieMode], () => { touched.value = true; saveTake.value = ''; drillTake.value = '' }, { deep: true, flush: 'sync' })
const take = computed(() => {
  if (!touched.value) return ''
  if (tab.value === 'flags') {
    if (saveTake.value) return saveTake.value
    if (!offline.value && flagSrv.error.value) return `The request failed: ${flagSrv.error.value}`
    if (!offline.value && !flagSrv.data.value) return ''
    const who = sel.value === null ? 'A guest (no user)' : `User #${sel.value}`
    return `With “${name.value}” ${f.value.enabled ? `at ${f.value.percentage}%` : 'switched off'}, ${onCount.value} of ${N} users (${((onCount.value / N) * 100).toFixed(1)}%) get it on the ${curLane.value} lane. ${who}: ${one.value.on ? 'ON' : 'off'}. ${one.value.reason}`
  }
  if (drillTake.value) return drillTake.value
  if (!offline.value && maintSrv.error.value) return `The request failed: ${maintSrv.error.value}`
  if (!dec.value) return ''
  return `A request for ${reqPath.value || '/'} ` + (dec.value.pass ? `passes through to the lane: ${dec.value.why}` : `gets ${dec.value.status}${dec.value.status === 302 ? ' (a redirect)' : dec.value.status === 503 ? ' (maintenance page)' : ''}: ${dec.value.why}`)
})
function reset() { tab.value = 'flags'; name.value = 'new-checkout'; f.value = { enabled: true, percentage: 25, users: [], lanes: [] }; usersTxt.value = ''; curLane.value = 'rust'; from.value = 1; sel.value = '1'; down.value = true; applyM('plain'); exceptTxt.value = '/health-check, admin/*'; retry.value = 60; secret.value = 's3cret-bypass'; touched.value = false; saveTake.value = ''; drillTake.value = '' }
const ann = computed(() => tab.value === 'flags' ? `${onCount.value} of ${N} users have ${name.value} on` : dec.value ? (dec.value.pass ? 'request passes: ' : `status ${dec.value.status}: `) + dec.value.why : '')
</script>

<template>
  <WidgetFrame title="Roll out a feature, or switch on maintenance" :goal="tab === 'flags' ? 'Move the percentage slider and watch the dots: each dot is one user, lit if they get the feature. Click a dot to see why that user got it or not.' : 'Change a setting or the request, and see whether the site shows its maintenance answer or lets the request through.'" :announce="ann" :live="lv.st.value" @reset="reset">
    <div class="wg-presets" role="tablist" aria-label="Section">
      <button v-for="t in [['flags', 'feature flags'], ['maint', 'maintenance mode']]" :key="t[0]" type="button" role="tab" class="wg-btn" :aria-selected="tab === t[0]" :aria-pressed="tab === t[0]" @click="tab = t[0] as any">{{ t[1] }}</button>
    </div>

    <template v-if="tab === 'flags'">
      <Presets :items="fp" label="presets" @pick="applyFlag($event.id)" />
      <div class="wg-row">
        <label class="wg-label" for="fm-name">flag</label><input id="fm-name" v-model="name" class="wg-input" size="14" spellcheck="false" />
        <label class="wg-check"><input v-model="f.enabled" type="checkbox" /> enabled</label>
        <label class="wg-label" for="fm-lane">this lane</label>
        <Select id="fm-lane" v-model="curLane"><option>rust</option><option>go</option><option>php</option></Select>
      </div>
      <div class="wg-row">
        <label class="wg-label" for="fm-pct">percentage</label>
        <input id="fm-pct" v-model.number="f.percentage" type="range" min="0" max="100" class="wg-range" style="flex:1" /><b>{{ f.percentage }}%</b>
      </div>
      <div class="wg-row">
        <span class="wg-label">lanes[]</span>
        <button v-for="l in ['rust', 'go', 'php']" :key="l" type="button" class="wg-btn sm" :aria-pressed="f.lanes.includes(l)" @click="toggleLane(l)">{{ l }}</button>
        <span class="wg-hint">{{ f.lanes.length ? 'only these lanes' : 'empty = every lane' }}</span>
        <label class="wg-label" for="fm-users" style="margin-left:auto">users[]</label><input id="fm-users" v-model="usersTxt" class="wg-input" size="10" placeholder="7, 42" />
        <label class="wg-label" for="fm-from">ids from</label><input id="fm-from" v-model.number="from" type="number" min="0" class="wg-input" style="width:80px" />
      </div>
      <div :data-lane="curLane">
        <div class="fm-grid" role="grid" :aria-label="`${N} users, ${onCount} on`" @keydown="gkey">
          <button v-for="(id, i) in ids" :id="'fm-d-' + id" :key="id" type="button" class="fm-dot" :class="{ on: res[i].on, sel: sel === id, allow: flag.users.includes(id) }" :tabindex="sel === id ? 0 : -1" :aria-label="`user ${id}: ${res[i].on ? 'on' : 'off'}`" @click="sel = id" />
        </div>
        <p class="wg-hint"><b :style="{ color: 'var(--c)' }">{{ onCount }}</b> of {{ N }} users on ({{ ((onCount / N) * 100).toFixed(1) }}%): crc32 spreads ids evenly but not perfectly, so it hovers near {{ f.percentage }}%. Ringed dots are allowlisted.</p>
      </div>
      <p v-if="flagSrv.error.value" class="wg-bad wg-hint">{{ flagSrv.error.value }}</p>
      <div class="wg-two">
        <dl class="wg-kv">
          <dt>user</dt><dd>#{{ sel ?? 'guest' }}</dd>
          <dt>result</dt><dd :class="one.on ? 'wg-ok' : 'wg-bad'">{{ one.on ? 'ON' : 'off' }}</dd>
          <dt>why</dt><dd>{{ one.reason }}</dd>
          <template v-if="sel !== null"><dt>crc32</dt><dd>{{ crc32(name + ':' + sel) }} → bucket {{ crc32(name + ':' + sel) % 100 }}</dd></template>
        </dl>
        <div class="wg-row"><button type="button" class="wg-btn sm" :aria-pressed="sel === null" @click="sel = sel === null ? '1' : null">probe a guest (no user)</button></div>
      </div>
      <div v-if="isLive" class="wg-row"><button type="button" class="wg-btn primary" @click="liveFlag">save flag via go → read back from rust and go</button><span class="wg-hint">real Redis entry <code>laneshift:feature:{{ name }}</code>, shared by every lane</span></div>
      <div v-if="isLive && liveNote" class="wg-bad">{{ liveNote }}</div>
      <div v-if="rdFlag.length" class="wg-log" style="max-height:none"><div v-for="(r, i) in rdFlag" :key="i"><LanePill :lane="r.lane as any" /> <b :class="r.status < 400 ? 'wg-ok' : 'wg-bad'">{{ r.status }}</b> <span style="overflow-wrap:anywhere">{{ r.text }}</span></div></div>
      <Takeaway :text="take" />
      <CodeOut :tabs="fcode" copy-label="copy as code" />
    </template>

    <template v-else>
      <Presets :items="mp" label="presets" @pick="applyM($event.id)" />
      <div class="wg-row">
        <label class="wg-check"><input v-model="down" type="checkbox" /> storage/framework/down exists</label>
        <label class="wg-check"><input v-model="unreadable" type="checkbox" /> unreadable payload</label>
        <label class="wg-check"><input v-model="template" type="checkbox" /> template</label>
      </div>
      <div class="wg-two">
        <div class="wg-row">
          <label class="wg-label" for="fm-ex">except</label><input id="fm-ex" v-model="exceptTxt" class="wg-input grow" spellcheck="false" />
          <label class="wg-label" for="fm-sec">secret</label><input id="fm-sec" v-model="secret" class="wg-input grow" spellcheck="false" />
        </div>
        <div class="wg-row">
          <label class="wg-label" for="fm-re">retry</label><input id="fm-re" v-model.number="retry" type="number" min="0" class="wg-input" style="width:72px" />
          <label class="wg-label" for="fm-rf">refresh</label><input id="fm-rf" v-model.number="refresh" type="number" min="0" class="wg-input" style="width:72px" />
          <label class="wg-label" for="fm-st">status</label><input id="fm-st" v-model.number="status" type="number" min="100" max="599" class="wg-input" style="width:72px" />
          <label class="wg-label" for="fm-rd">redirect</label><input id="fm-rd" v-model="redirect" class="wg-input grow" placeholder="/maintenance" />
        </div>
      </div>
      <form class="wg-row" @submit.prevent>
        <label class="wg-label" for="fm-path">request</label><input id="fm-path" v-model="reqPath" class="wg-input grow" spellcheck="false" />
        <label class="wg-label" for="fm-ck">cookie</label>
        <Select id="fm-ck" v-model="cookieMode"><option value="none">none</option><option value="valid">valid laravel_maintenance</option><option value="tampered">tampered mac</option></Select>
      </form>
      <div class="wg-flow stack">
        <LaneBox lane="proxy" title="request" :sub="reqPath" on />
        <PacketLine :lane="dec && dec.pass ? 'rust' : 'php'" on :fire="1" :label="dec ? (dec.pass ? 'pass' : String(dec.status)) : ''" />
        <LaneBox :lane="dec && dec.pass ? 'rust' : 'none'" :title="dec && dec.pass ? 'lane serves it' : 'maintenance answers'" :sub="dec?.why" :on="true" />
      </div>
      <p v-if="maintSrv.error.value" class="wg-bad wg-hint">{{ maintSrv.error.value }}</p>
      <dl v-if="dec" class="wg-kv" aria-label="Response">
        <dt>decision</dt><dd :class="dec.pass ? 'wg-ok' : 'wg-warn'">{{ dec.pass ? 'pass through' : dec.status + (dec.status === 302 ? ' redirect' : dec.status === 503 ? ' Service Unavailable' : '') }}</dd>
        <template v-if="!dec.pass"><template v-for="(v, k) in dec.headers" :key="k"><dt>{{ k }}</dt><dd>{{ v }}</dd></template></template>
        <template v-if="!dec.pass && dec.setCookie"><dt>Set-Cookie</dt><dd>{{ dec.setCookie.slice(0, 54) }}…; 12h</dd></template>
        <template v-if="cookieShown"><dt>sent cookie</dt><dd>laravel_maintenance={{ cookieShown }}</dd></template>
        <dt>why</dt><dd>{{ dec.why }}</dd>
      </dl>
      <div v-if="isLive" class="wg-row"><button type="button" class="wg-btn primary" :disabled="drillBusy" @click="liveDrill">{{ drillBusy ? 'drill running…' : 'real drill: down → probe php, rust, go → up' }}</button><span class="wg-hint">takes the demo stack down for about a second, then restores it automatically</span></div>
      <div v-if="drill.length" class="wg-log" style="max-height:none"><div v-for="(r, i) in drill" :key="i"><LanePill :lane="r.lane as any" /> {{ r.path }} → <b :class="r.status === 503 ? 'wg-warn' : r.status < 400 ? 'wg-ok' : 'wg-bad'">{{ r.status }}</b> {{ r.text }}<span v-if="r.retry"> · Retry-After: {{ r.retry }}</span></div></div>
      <Takeaway :text="take" />
      <CodeOut :tabs="mcode" copy-label="copy as artisan" />
    </template>
  </WidgetFrame>
</template>

<style scoped>
.fm-grid { display: grid; grid-template-columns: repeat(20, 1fr); gap: 3px; margin: 4px 0 8px; }
.fm-dot { aspect-ratio: 1; padding: 0; border: 1px solid var(--edge); background: var(--secondary); border-radius: 2px; cursor: pointer; min-width: 0; }
.fm-dot.on { background: var(--c); border-color: var(--c); box-shadow: 0 0 6px color-mix(in srgb, var(--c) 55%, transparent); }
.fm-dot.allow { outline: 1px solid var(--signal-ink); outline-offset: 1px; }
.fm-dot.sel, .fm-dot:focus-visible { outline: 2px solid var(--foreground); outline-offset: 1px; }
.wg-btn[role='tab'][aria-selected='true'] { border-color: var(--signal-ink); }
</style>
