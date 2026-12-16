<script setup lang="ts">
// Same checks, labels and hints as Laneshift\Commands\DoctorCommand (src/Commands/DoctorCommand.php), fed by toggles instead of a real app.
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { reducedMotion } from './kit/util'
import { useLive } from './kit/live'

// ---- live: GET /lane/php/doctor runs the real `php artisan laneshift:doctor` on the demo app (its lane-health checks call the lanes over HTTP)
const lv = useLive()
const isLive = computed(() => lv.st.value.mode !== 'simulated')
const lfail = ref('')
const real = ref<{ checks: Check[]; exit: number; ms: number; lane: string } | null>(null), running = ref(false)
async function runReal() {
  running.value = true; lfail.value = ''
  try { const h = await lv.call('/lane/php/doctor'); if (!h) lfail.value = (lv.st.value.why || 'no answer').replace(/^request failed: /, ''); else if (!h.json) lfail.value = `HTTP ${h.status} and no report came back`; if (h?.json) { real.value = { checks: h.json.checks, exit: h.json.exit, ms: h.json.ms, lane: h.lane }; play() } } finally { running.value = false }
}
onMounted(() => { lv.call('/lane/php/doctor').then((h) => { if (h?.json) { real.value = { checks: h.json.checks, exit: h.json.exit, ms: h.json.ms, lane: h.lane }; play() } }) })

const COLS: Record<string, string[]> = {
  failed_jobs: ['uuid', 'connection', 'queue', 'payload', 'exception', 'failed_at'], migrations: ['migration', 'batch'],
  jobs: ['queue', 'payload', 'attempts', 'reserved_at', 'available_at', 'created_at'], sessions: ['id', 'user_id', 'payload', 'last_activity'],
}
const DROP: Record<string, string> = { failed_jobs: 'uuid', migrations: 'batch', jobs: 'attempts', sessions: 'last_activity' }
const URLS: Record<string, string> = { rust: 'http://127.0.0.1:7001', go: 'http://127.0.0.1:7002' }
const fresh = () => ({
  configBad: false, appKey: true, session: 'redis', queue: 'redis',
  tables: { failed_jobs: 'ok', migrations: 'ok', jobs: 'ok', sessions: 'ok' } as Record<string, string>,
  lanes: { rust: 'ok', go: 'ok' } as Record<string, string>, exportStale: false, caddyStale: false,
})
const s = reactive(fresh())
const preset = ref('healthy')
type Check = { ok: boolean; label: string; hint: string }
const simChecks = computed<Check[]>(() => {
  const c: Check[] = []
  const errors = s.configBad ? ["routes.1.lane: 'python' is not a configured lane"] : []
  c.push({ ok: !errors.length, label: 'config valid', hint: errors.join('; ') })
  c.push({ ok: s.appKey, label: 'APP_KEY present', hint: 'APP_KEY is empty; run `php artisan key:generate`' })
  const sup = ['redis', 'database', 'file', 'cookie'].includes(s.session)
  c.push({ ok: sup, label: `session driver '${s.session}' supported`, hint: `lanes can only read redis|database|file|cookie sessions, not '${s.session}'` })
  const needs: Record<string, boolean> = { failed_jobs: true, migrations: true, jobs: s.queue === 'database', sessions: s.session === 'database' }
  for (const t of Object.keys(COLS)) {
    if (!needs[t]) continue
    const st = s.tables[t]
    const missing = st === 'ok' ? [] : st === 'table' ? ['(table)'] : [DROP[t]]
    c.push({ ok: !missing.length, label: `table ${t}`, hint: 'missing ' + missing.join(', ') })
  }
  if (!errors.length) {
    for (const n of ['rust', 'go']) {
      const st = s.lanes[n]
      c.push({ ok: st === 'ok', label: `lane ${n} health (${URLS[n]})`, hint: st === 'down' ? `unreachable: cURL error 7: Failed to connect to ${URLS[n].slice(7).replace(':', ' port ')} after 0 ms: Couldn't connect to server` : `unexpected response: HTTP 200 {"ok":true,"lane":"${n === 'rust' ? 'go' : 'rust'}"}` })
    }
    c.push({ ok: !s.exportStale, label: 'exported config.json in sync', hint: 'stale or missing; run `php artisan laneshift:export-config`' })
    c.push({ ok: !s.caddyStale, label: 'caddy rules in sync', hint: 'storage/laneshift/Caddyfile is stale; run `php artisan laneshift:proxy caddy --write`' })
  }
  return c
})
const checks = computed<Check[]>(() => (isLive.value && real.value ? real.value.checks : simChecks.value))
const fails = computed(() => checks.value.filter((x) => !x.ok).length)
const shown = ref(99)
let timer: number | undefined
function play() {
  clearInterval(timer)
  if (reducedMotion()) { shown.value = 99; return }
  shown.value = 0
  timer = window.setInterval(() => { if (++shown.value > checks.value.length) clearInterval(timer) }, 140)
}
const touched = ref(false)
watch([s, preset], () => { touched.value = true; play() }, { deep: true })
onBeforeUnmount(() => clearInterval(timer))
const presets = [
  { id: 'healthy', label: 'healthy' }, { id: 'fresh', label: 'fresh Laravel, nothing set' }, { id: 'down', label: 'lane down' },
  { id: 'stale', label: 'stale proxy rules' }, { id: 'uuid', label: 'failed_jobs without uuid' }, { id: 'cfg', label: 'invalid config' },
]
function load(p: { id: string }) {
  Object.assign(s, fresh()); preset.value = p.id
  if (p.id === 'fresh') Object.assign(s, { appKey: false, session: 'file', queue: 'database', tables: { failed_jobs: 'table', migrations: 'ok', jobs: 'table', sessions: 'ok' } })
  if (p.id === 'down') s.lanes.go = 'down'
  if (p.id === 'stale') Object.assign(s, { exportStale: true, caddyStale: true })
  if (p.id === 'uuid') s.tables.failed_jobs = 'col'
  if (p.id === 'cfg') s.configBad = true
  play()
}
function reset() { load({ id: 'healthy' }) }
const out = computed(() => ['$ php artisan laneshift:doctor', ...checks.value.map((c) => (c.ok ? `✔ ${c.label}` : `✘ ${c.label} — ${c.hint}`)), fails.value ? `${fails.value} check(s) failed` : 'All good', `$ echo $?`, fails.value ? '1' : '0'].join('\n'))
const take = computed(() => {
  if (lfail.value) return `The request failed: ${lfail.value}.`
  if (isLive.value ? !real.value : !touched.value) return ''
  const bad = checks.value.filter((x) => !x.ok), f = bad[0]
  if (!f) return `All ${checks.value.length} checks passed, so the command would exit with 0 and a deploy could go ahead.`
  return `${bad.length} of ${checks.value.length} checks failed, so the command would exit with 1 and stop a deploy. First problem: ${f.label} (${f.hint}).`
})
const ann = computed(() => (fails.value ? `${fails.value} checks failed, exit code 1` : 'all checks pass, exit code 0'))
</script>

<template>
  <WidgetFrame title="Check that your setup is healthy" goal="Break something on purpose (or press run), then see which checks fail and what the fix is." :announce="ann" :live="lv.st.value" @reset="reset">
    <div v-if="isLive" class="wg-row">
      <button type="button" class="wg-btn primary" :disabled="running" @click="runReal">{{ running ? 'running…' : '▶ run php artisan laneshift:doctor' }}</button>
      <span v-if="real" class="wg-hint">GET /lane/php/doctor → <LanePill :lane="real.lane as any" /> exit {{ real.exit }} in {{ real.ms }}ms · these are this demo app's real results; the checks reach the lanes over HTTP</span>
    </div>
    <Presets v-if="!isLive" v-model="preset" :items="presets" label="scenario" @pick="load" />
    <div v-if="!isLive" class="wg-two">
      <fieldset style="border:1px solid var(--border);padding:8px 10px;display:grid;gap:6px;margin:0;min-width:0">
        <legend class="wg-label">environment</legend>
        <label class="wg-check"><input v-model="s.configBad" type="checkbox" /> route points at an unknown lane</label>
        <label class="wg-check"><input v-model="s.appKey" type="checkbox" /> APP_KEY set</label>
        <label class="wg-row"><span class="wg-label">SESSION_DRIVER</span><Select v-model="s.session"><option>redis</option><option>database</option><option>file</option><option>cookie</option><option>memcached</option></Select></label>
        <label class="wg-row"><span class="wg-label">QUEUE_CONNECTION</span><Select v-model="s.queue"><option>redis</option><option>database</option></Select></label>
        <label class="wg-check"><input v-model="s.exportStale" type="checkbox" /> config.json is stale</label>
        <label class="wg-check"><input v-model="s.caddyStale" type="checkbox" /> Caddyfile is stale</label>
      </fieldset>
      <fieldset style="border:1px solid var(--border);padding:8px 10px;display:grid;gap:6px;margin:0;min-width:0;align-content:start">
        <legend class="wg-label">tables and lanes</legend>
        <label v-for="t in Object.keys(COLS)" :key="t" class="wg-row"><code style="min-width:84px">{{ t }}</code>
          <Select v-model="s.tables[t]" :aria-label="`${t} state`"><option value="ok">ok</option><option value="col">missing {{ DROP[t] }}</option><option value="table">no table</option></Select>
        </label>
        <label v-for="n in ['rust', 'go']" :key="n" class="wg-row"><LanePill :lane="n as any" />
          <Select v-model="s.lanes[n]" :aria-label="`${n} health`"><option value="ok">/__laneshift/health ok</option><option value="down">unreachable</option><option value="wrong">wrong lane answers</option></Select>
        </label>
      </fieldset>
    </div>
    <div class="wg-log" role="log" aria-label="Doctor output" style="min-height:120px;max-height:none">
      <div><Hl lang="shell" text="$ php artisan laneshift:doctor" /></div>
      <div v-for="(c, i) in checks.slice(0, shown)" :key="c.label" class="wg-step" :class="c.ok ? 'ok' : 'bad'">
        <span class="ic">{{ c.ok ? '✔' : '✘' }}</span>
        <span>{{ c.label }}<span v-if="!c.ok" class="wg-bad">{{ ' — ' + c.hint }}</span></span>
      </div>
      <div v-if="shown > checks.length" :class="fails ? 'wg-bad' : 'wg-ok'" style="margin-top:6px">{{ fails ? `${fails} check(s) failed` : 'All good' }} · exit code <b>{{ fails ? 1 : 0 }}</b> <span class="wg-dim">{{ fails ? '(CI stops: doctor || exit 1)' : '' }}</span></div>
    </div>
    <Takeaway :text="take" />
    <CodeOut :code="out" file="terminal" copy-label="copy output" />
  </WidgetFrame>
</template>
