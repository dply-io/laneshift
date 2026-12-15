<script setup lang="ts">
// Runs a port of Laravel 11's validator with the English validation.php messages.
import { computed, reactive, ref, watch } from 'vue'
import { useLive, type Hit } from './kit/live'
import { lh } from './kit/csrf'
import { hl } from './kit/highlight'
import { validate, DEMO_DB, type Rules } from './lib/validator.ts'

const PRESETS: Record<string, { label: string; rules: string; input: string }> = {
  signup: { label: 'signup form', rules: "name => required|string|max:20\nemail => required|email|unique:users,email\npassword => required|string|min:8|confirmed\nage => nullable|integer|between:13,120\nplan => required|in:free,pro", input: '{\n  "name": "Ada",\n  "email": "ada@example.com",\n  "password": "short",\n  "password_confirmation": "short!",\n  "age": 9,\n  "plan": "gold"\n}' },
  order: { label: 'order items (wildcards)', rules: "customer_id => required|exists:users,id\nitems => required|array|min:1\nitems.*.sku => required|string|size:6\nitems.*.qty => required|integer|min:1", input: '{\n  "customer_id": 99,\n  "items": [\n    { "sku": "ABC123", "qty": 2 },\n    { "sku": "XY", "qty": 0 },\n    { "qty": "many" }\n  ]\n}' },
  ok: { label: 'all passing', rules: "email => required|email\nplan => required|in:free,pro", input: '{ "email": "new@example.com", "plan": "pro" }' },
}
// live mode: POST the JSON to the real lane, which validates with its own rules (shown read-only) and answers Laravel's 422 shape
const { st, call } = useLive()
const liveOn = computed(() => st.value.mode === 'live')
type L = 'php' | 'rust' | 'go'
const lane = ref<L>('rust')
const LIVE_RULES: Record<L, string> = {
  php: "name => required|string|min:3|max:40\nemail => required|email|unique:users,email\nage => required|integer|between:18,120\npassword => required|string|min:8|confirmed\nrole => required|in:buyer,seller\ntos => accepted\ntags => array|max:4\ntags.* => alpha_dash|max:10",
  rust: '', go: "name => required|string|min:2|max:40\nemail => required|email\nslug => required|alpha_dash|max:40|unique:products,slug\nage => required|integer|between:18,120\nwebsite => nullable|url\npassword => required|string|min:8|confirmed\ntags.* => string|alpha_dash|max:12",
}
LIVE_RULES.rust = LIVE_RULES.php
const rnd = () => Math.random().toString(36).slice(2, 7)
const LIVE_IN = (l: L, kind: string) => {
  const base: any = l === 'go' ? { name: 'Ada Lovelace', email: `ada+${rnd()}@example.com`, slug: 'new-' + rnd(), age: 36, password: 'correct-horse', password_confirmation: 'correct-horse', tags: ['a-b', 'c_d'] } : { name: 'Ada Lovelace', email: `ada+${rnd()}@example.com`, age: 36, password: 'correct-horse', password_confirmation: 'correct-horse', role: 'buyer', tos: true, tags: ['a-b', 'c_d'] }
  if (kind === 'valid') return base
  if (kind === 'empty') return {}
  return { ...base, name: 'Al', email: 'not-an-email', age: 9, password: 'short', password_confirmation: 'nope', ...(l === 'go' ? { slug: 'brass-lamp', website: 'x' } : { role: 'admin', tos: false }), tags: ['ok', 'bad tag!', 'a', 'b', 'c'] }
}
const lin = ref(JSON.stringify(LIVE_IN('rust', 'invalid'), null, 2))
const lres = ref<Hit | null>(null)
const lbusy = ref(false), lfail = ref('')
async function send() {
  let body: unknown; try { body = JSON.parse(lin.value) } catch (e: any) { lfail.value = 'The input is not valid JSON, so nothing was sent: ' + e.message + '.'; return }
  lbusy.value = true
  const h = await call(`/lane/${lane.value}/validate`, { json: body, headers: await lh(lane.value) })
  lbusy.value = false
  if (h) { lres.value = h; lfail.value = '' } else lfail.value = 'The request failed: ' + (st.value.why || 'the stack did not answer') + '.'
}
let tm: number | undefined
watch([lin, lane, liveOn], () => { if (!liveOn.value) return; clearTimeout(tm); tm = window.setTimeout(send, 350) })
function lpick(kind: string) { lin.value = JSON.stringify(LIVE_IN(lane.value, kind), null, 2) }
watch(lane, () => lpick('invalid'))
const lerrors = computed(() => (lres.value?.json?.errors ?? {}) as Record<string, string[]>)
const take = computed(() => {
  if (liveOn.value) {
    if (lfail.value) return lfail.value
    const h = lres.value; if (!h) return ''
    const n = Object.keys(lerrors.value).length, first = Object.entries(lerrors.value)[0]
    if (h.ok) return `The ${h.lane} lane accepted the form (HTTP ${h.status}): every rule passed.`
    if (n) return `The ${h.lane} lane refused the form (HTTP ${h.status}): ${n} field${n === 1 ? '' : 's'} broke a rule, for example ${first[0]}: "${first[1][0]}"`
    return `The ${h.lane} lane answered HTTP ${h.status}: ${h.json?.message ?? h.text.slice(0, 100)}`
  }
  if (problems.value.length) return `Nothing could be checked yet: ${problems.value[0]}`
  const o = out.value; if (!o) return ''
  const n = Object.keys(o.errors).length, first = Object.entries(o.errors)[0]
  return o.valid ? `All ${o.fields.length} fields passed, so the request would go on.` : `${n} of ${o.fields.length} fields broke a rule, so the answer is an error (422). For example ${first[0]}: "${first[1][0]}"`
})
const preset = ref('signup')
const rulesText = ref(PRESETS.signup.rules)
const inputText = ref(PRESETS.signup.input)
const db = reactive<Record<string, string>>({ users: JSON.stringify(DEMO_DB.users), plans: JSON.stringify(DEMO_DB.plans) })
const tab = ref('json')
const items = Object.entries(PRESETS).map(([id, p]) => ({ id, label: p.label }))
function pick(p: { id: string }) { const x = PRESETS[p.id]; preset.value = p.id; rulesText.value = x.rules; inputText.value = x.input }
function reset() { pick({ id: 'signup' }); db.users = JSON.stringify(DEMO_DB.users); db.plans = JSON.stringify(DEMO_DB.plans); tab.value = 'json' }

const parsedRules = computed(() => {
  const r: Rules = {}; const bad: string[] = []
  rulesText.value.split('\n').forEach((line, i) => {
    if (!line.trim()) return
    const m = line.match(/^\s*([^=\s][^=]*?)\s*=>\s*(.+?)\s*$/)
    if (!m) bad.push(`line ${i + 1}: expected "field => rule|rule:arg"`); else r[m[1]] = r[m[1]] ? r[m[1]] + '|' + m[2] : m[2]
  })
  return { r, bad }
})
const parsedInput = computed(() => { try { return { v: JSON.parse(inputText.value), err: '' } } catch (e: any) { return { v: null, err: e.message } } })
const parsedDb = computed(() => {
  const o: any = {}; const bad: string[] = []
  for (const k of Object.keys(db)) { try { const v = JSON.parse(db[k]); if (!Array.isArray(v)) throw new Error('not an array'); o[k] = v } catch (e: any) { bad.push(`${k}: ${e.message}`) } }
  return { o, bad }
})
const out = computed(() => (parsedInput.value.err || parsedRules.value.bad.length || parsedDb.value.bad.length) ? null : validate(parsedInput.value.v, parsedRules.value.r, parsedDb.value.o))
const problems = computed(() => [parsedInput.value.err && 'JSON: ' + parsedInput.value.err, ...parsedRules.value.bad, ...parsedDb.value.bad.map((b) => 'table ' + b), out.value?.error].filter(Boolean) as string[])
const ann = computed(() => problems.value.length ? `${problems.value.length} problem in the editors` : out.value?.valid ? 'validation passed' : `422, ${Object.keys(out.value?.errors ?? {}).length} fields failed`)

const rustRules = computed(() => Object.entries(parsedRules.value.r).map(([k, v]) => `        ("${k}", "${v}"),`).join('\n'))
const snippets = computed(() => [
  { id: 'json', label: '422 body', code: out.value ? (out.value.valid ? '// 200: validator passed, request continues' : JSON.stringify(out.value.body, null, 2)) : '// fix the editor errors above' },
  { id: 'rust', label: 'Rust', lane: 'rust', code: `let v = Validator::make(&input, [\n${rustRules.value}\n]);\nif let Err(e) = v.validate() {\n    return e.into_response(); // 422 {message, errors}\n}` },
  { id: 'go', label: 'Go', lane: 'go', code: `v := laneshift.ValidatorMake(input, map[string]string{\n${Object.entries(parsedRules.value.r).map(([k, r]) => `\t"${k}": "${r}",`).join('\n')}\n})\nif err := v.Validate(); err != nil {\n\terr.Write(w) // 422 {message, errors}\n}` },
  { id: 'php', label: 'PHP', lane: 'php', code: `$validated = $request->validate([\n${Object.entries(parsedRules.value.r).map(([k, r]) => `    '${k}' => '${r}',`).join('\n')}\n]);` },
])
</script>

<template>
  <WidgetFrame title="Check a form against rules" goal="Pick an example, or edit the rules and the form data, and see which fields pass and which break a rule, with the error messages a user would get." :announce="ann" :live="st" @reset="reset">
    <template v-if="liveOn">
      <div class="wg-row">
        <label class="wg-check"><span class="wg-label">validate on</span><Select v-model="lane" aria-label="lane"><option>php</option><option>rust</option><option>go</option></Select></label>
        <button type="button" class="wg-btn sm" @click="lpick('invalid')">invalid form</button>
        <button type="button" class="wg-btn sm" @click="lpick('valid')">valid form</button>
        <button type="button" class="wg-btn sm" @click="lpick('empty')">empty body</button>
        <button type="button" class="wg-btn primary sm" :disabled="lbusy" @click="send">POST /lane/{{ lane }}/validate</button>
      </div>
      <div class="wg-two">
        <div><span class="wg-label">rules this lane enforces (read-only)</span><pre class="wg-log wg-hl" style="margin:4px 0 0" v-html="hl(LIVE_RULES[lane], 'rules')" /></div>
        <div><label class="wg-label" for="vp-lin">input (JSON, sent as the request body)</label><CodeEdit id="vp-lin" v-model="lin" lang="json" rows="9" /></div>
      </div>
      <template v-if="lres">
        <p :class="lres.ok ? 'wg-ok' : 'wg-bad'"><b>HTTP {{ lres.status }}</b> <LanePill :lane="(lres.lane as any)" /> <span class="wg-dim">{{ lres.ms }}ms · {{ lres.json?.message ?? (lres.ok ? 'validation passed' : lres.text.slice(0, 100)) }}</span></p>
        <ul v-if="Object.keys(lerrors).length" class="wg-log" aria-label="errors"><li v-for="(m, f) in lerrors" :key="f"><code>{{ f }}</code><div v-for="x in m" :key="x" class="wg-bad" style="padding-left:1em">{{ x }}</div></li></ul>
        <CodeOut lang="json" :code="JSON.stringify(lres.json ?? lres.text, null, 2)" file="response body" />
      </template>
    </template>
    <template v-else>
    <Presets v-model="preset" :items="items" label="preset" @pick="pick" />
    <div class="wg-two">
      <div>
        <label class="wg-label" for="vp-rules">rules (field =&gt; rule|rule:arg)</label>
        <CodeEdit id="vp-rules" v-model="rulesText" lang="rules" rows="7" />
      </div>
      <div>
        <label class="wg-label" for="vp-in">input (JSON)</label>
        <CodeEdit id="vp-in" v-model="inputText" lang="json" rows="7" />
      </div>
    </div>
    <details>
      <summary class="wg-label">tables for exists / unique (editable JSON rows)</summary>
      <div class="wg-two">
        <div v-for="t in ['users', 'plans']" :key="t"><label class="wg-label" :for="'vp-db-' + t">{{ t }}</label><CodeEdit :id="'vp-db-' + t" v-model="db[t]" lang="json" rows="3" /></div>
      </div>
    </details>
    <ul v-if="problems.length" class="wg-log" role="alert"><li v-for="p in problems" :key="p" class="wg-bad">{{ p }}</li></ul>
    <template v-else-if="out">
      <p :class="out.valid ? 'wg-ok' : 'wg-bad'"><b>{{ out.valid ? '✓ passes: request continues' : '✗ 422 Unprocessable Content' }}</b><span v-if="out.body" class="wg-dim"> · {{ out.body.message }}</span></p>
      <ul class="wg-log" aria-label="per-field rule results">
        <li v-for="f in out.fields" :key="f.field">
          <code>{{ f.field }}</code>
          <span v-for="c in f.checks" :key="c.rule" :class="c.skipped ? 'wg-dim' : c.ok ? 'wg-ok' : 'wg-bad'" :title="c.message" style="margin-left:.8em">{{ c.skipped ? '–' : c.ok ? '✓' : '✗' }}{{ c.rule }}</span>
          <div v-for="m in out.errors[f.field] ?? []" :key="m" class="wg-bad" style="padding-left:1em">{{ m }}</div>
        </li>
      </ul>
    </template>
    <CodeOut v-model="tab" :tabs="snippets" copy-label="copy" />
    </template>
    <Takeaway :text="take" />
  </WidgetFrame>
</template>

<style>
/* the frame body is a grid with an auto column: one long code line would stretch the whole widget */
.wg[aria-label="Check a form against rules"] > .wg-body { grid-template-columns: minmax(0, 1fr); }
</style>
