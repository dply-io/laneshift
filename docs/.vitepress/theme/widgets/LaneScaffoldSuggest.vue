<script setup lang="ts">
// make:lane preview (MakeLaneCommand validation + file list) and laneshift:suggest (exact Ranker.php port).
import { computed, reactive, ref } from 'vue'
import { useServer } from './kit/live'
import { rank, validateMakeLane, scaffoldFiles, type RouteRow, type ShadowEntry } from './lib/ranker.ts'

interface R { uri: string; write: boolean; auth: boolean; session: boolean; hits: number; p95: number; diffs: number }
const base = (): R[] => [
  { uri: 'api/search', write: false, auth: false, session: false, hits: 100, p95: 95, diffs: 0 },
  { uri: 'reports/export', write: false, auth: true, session: false, hits: 40, p95: 400, diffs: 0 },
  { uri: 'orders', write: true, auth: true, session: true, hits: 60, p95: 120, diffs: 0 },
  { uri: 'api/feed', write: false, auth: false, session: false, hits: 30, p95: 80, diffs: 3 },
  { uri: 'dashboard', write: false, auth: true, session: true, hits: 0, p95: 0, diffs: 0 },
]
const routes = ref<R[]>(base())
const kind = ref('rust'), name = ref('reports'), route = ref('/reports/*'), models = ref(false)
const moved = ref<string[]>([])
const tab = ref('config')
const preset = ref('')
const presets = [{ id: 'base', label: 'reports lane' }, { id: 'hot', label: 'one hot read route' }, { id: 'bad', label: 'invalid make:lane args' }]
function pick(p: { id: string }) {
  touched.value = true; preset.value = p.id; moved.value = []
  if (p.id === 'base') { routes.value = base(); kind.value = 'rust'; name.value = 'reports'; route.value = '/reports/*' }
  if (p.id === 'hot') routes.value = [{ uri: 'api/search', write: false, auth: false, session: false, hits: 500, p95: 300, diffs: 0 }]
  if (p.id === 'bad') { kind.value = 'python'; name.value = 'Reports!'; route.value = '/reports' }
}
function reset() { touched.value = false; routes.value = base(); kind.value = 'rust'; name.value = 'reports'; route.value = '/reports/*'; models.value = false; moved.value = []; preset.value = ''; tab.value = 'config'; file.value = ''; sugg.load() }
function addRoute() { routes.value.push({ uri: 'api/new', write: false, auth: false, session: false, hits: 10, p95: 50, diffs: 0 }) }

// Online both halves are the real commands on the PHP lane: `laneshift:suggest --json` of the running app and
// `laneshift:make:lane --dry-run`. The made-up routes below only exist for static hosting.
const sugg = useServer<{ routes: { route: string; methods: string; score: number; safe: number; value: number; why: string[]; pinned?: string }[] }>(() => '/lane/php/widgets/suggest')
const made = useServer<{ exit: number; output: string }>(() => '/lane/php/widgets/make-lane', () => ({ kind: kind.value, name: name.value, route: route.value }))
const offline = sugg.offline, st = sugg.st
const app = computed(() => sugg.data.value?.routes.filter((r) => !r.pinned) ?? null)
const printed = computed(() => (made.data.value?.output ?? '').split(/^# --- (.+)$/m))
const realFiles = computed(() => printed.value.flatMap((x, i) => (i % 2 ? [{ id: x, label: x.replace(/^lanes\/[^/]+\//, ''), lane: kind.value, code: printed.value[i + 1].replace(/^\n/, '') }] : [])))
const file = ref('')
const err = computed(() => validateMakeLane(kind.value, name.value, route.value))
const files = computed(() => (err.value ? [] : scaffoldFiles(kind.value, models.value)))
const names = computed(() => (offline.value ? files.value : realFiles.value.map((f) => f.label)))
const tree = computed(() => `lanes/${name.value}/\n` + names.value.map((f, i) => (i === names.value.length - 1 ? '└── ' : '├── ') + f).join('\n'))
const rows = computed<RouteRow[]>(() => routes.value.map((r) => ({
  uri: r.uri, method: r.write ? 'POST' : 'GET|HEAD', action: 'App\\Http\\Controller',
  middleware: [...(r.auth ? ['auth'] : []), ...(r.session ? ['web', 'StartSession'] : [])],
})))
const shadow = computed<ShadowEntry[]>(() => routes.value.flatMap((r) => Array.from({ length: Math.max(0, Math.floor(+r.hits) || 0) }, (_, i) => ({
  path: '/' + r.uri.replace(/^\/+/, ''), php_ms: r.p95 ? (i < Math.ceil(r.hits * 0.95) ? Math.max(1, +r.p95 - 5 + (i % 5)) : +r.p95) : null, status_match: i >= r.diffs, body_match: true,
}))))
const rules = computed(() => moved.value.map((p) => ({ path: p, lane: kind.value })))
const ranked = computed(() => rank(rows.value, rules.value, shadow.value))
function move(p: string) { touched.value = true; if (!moved.value.includes(p)) moved.value.push(p); tab.value = 'config' }
const cfg = computed(() => `// config/laneshift.php\n'lanes' => [\n${moved.value.map((p) => `    ['path' => '${p}', 'lane' => '${kind.value}'],`).join('\n') || "    // click “move this” on a candidate"}\n],`)
const tabs = computed(() => [
  { id: 'config', label: 'config snippet', code: cfg.value },
  { id: 'cmd', label: 'artisan', code: offline.value ? (err.value ? `// ${err.value}` : `php artisan laneshift:make:lane ${kind.value} ${name.value} --route=${route.value}`) : `$ php artisan laneshift:make:lane ${kind.value} ${name.value} --route=${route.value} --dry-run\n${printed.value[0]}${(made.data.value?.output ?? '').match(/^(dry run|Models|Next|Livewire).*$/gm)?.join('\n') ?? ''}\n(exit ${made.data.value?.exit ?? '…'})\n` },
])
const touched = ref(false)
const tip = computed(() => {
  if (!touched.value) return ''
  const bits: string[] = []
  if (offline.value ? err.value : made.error.value || made.data.value?.exit) bits.push(`The new lane cannot be created: ${(offline.value ? err.value : made.error.value || made.data.value?.output.trim() || '').replace(/[.\s]+$/, '')}.`)
  else if (names.value.length) bits.push(`A ${kind.value} lane called ${name.value} would get ${names.value.length} files, answering ${route.value}.`)
  const c = (offline.value ? ranked.value : app.value ?? [])[0]
  bits.push(c ? `The best route to move off PHP first is ${c.route} (score ${c.score}).` : 'No route is left on PHP to move.')
  if (moved.value.length) bits.push(`You moved ${moved.value.length} route${moved.value.length > 1 ? 's' : ''} to ${kind.value}; see the config snippet.`)
  return bits.join(' ')
})
const ann = computed(() => { const c = (offline.value ? ranked.value : app.value ?? [])[0]; return c ? `top candidate ${c.route}, score ${c.score}` : 'no candidates' })
</script>

<template>
  <WidgetFrame title="Plan your first new lane" goal="Fill in the name of a new lane to see the files it would create, then see which of your routes are the safest to move first. Press “move this” to add one to your settings."  :live="st" :announce="ann" @reset="reset">
    <Presets v-model="preset" :items="offline ? presets : presets.filter((p) => p.id !== 'hot')" label="try" @pick="pick" />
    <h4 class="wg-label">create a lane (laneshift:make:lane)</h4>
    <div class="wg-row">
      <label class="wg-label" for="ls-kind">kind</label>
      <Select id="ls-kind" v-model="kind" @change="touched = true"><option>rust</option><option>go</option><option>python</option></Select>
      <label class="wg-label" for="ls-name">name</label><input id="ls-name" v-model="name" class="wg-input" style="width:110px" spellcheck="false" @input="touched = true" />
      <label class="wg-label" for="ls-route">--route</label><input id="ls-route" v-model="route" class="wg-input" style="width:130px" spellcheck="false" @input="touched = true" />
    </div>
    <template v-if="offline">
      <p v-if="err" class="wg-bad" role="alert">✗ {{ err }}</p>
      <Hl v-else block class="wg-log" aria-label="scaffold tree" lang="tree" :text="tree" />
    </template>
    <template v-else>
      <p v-if="made.error.value" class="wg-bad" role="alert">✗ {{ made.error.value }}</p>
      <p v-else-if="made.data.value?.exit" class="wg-bad" role="alert">✗ {{ made.data.value.output.trim() }}</p>
      <template v-else-if="realFiles.length">
        <Hl block class="wg-log" aria-label="scaffold tree" lang="tree" :text="tree" />
        <CodeOut :model-value="realFiles.some((f) => f.id === file) ? file : realFiles[0].id" :tabs="realFiles" copy-label="copy file" @update:model-value="(v: string) => (file = v)" />
      </template>
      <p v-else class="wg-hint">running laneshift:make:lane --dry-run…</p>
    </template>
    <h4 class="wg-label">which routes to move first (laneshift:suggest), this app</h4>
    <div class="wg-row">
      <button v-if="!offline" type="button" class="wg-btn sm" :disabled="sugg.busy.value" @click="sugg.load">run laneshift:suggest again</button>
      <span class="wg-hint">{{ app ? app.length + ' candidates from the real route list and shadow report (PHP lane)' : sugg.error.value || (offline ? 'needs the running stack' : 'running laneshift:suggest…') }}</span>
    </div>
    <ol v-if="app" class="wg-log" aria-label="this app's candidates" style="padding-left:2.2em;list-style-position:outside">
      <li v-for="c in app" :key="c.methods + c.route">
        <b>{{ c.route }}</b> <span class="wg-dim">{{ c.methods }}</span> · score <b>{{ c.score }}</b> · safe {{ c.safe }} · value {{ c.value }}
        <div class="wg-row" style="gap:4px"><span v-for="w in c.why" :key="w" class="wg-pill" data-lane="none">{{ w }}</span>
          <button type="button" class="wg-btn sm" @click="move(c.route)">move this</button></div>
      </li>
      <li v-if="!app.length" class="wg-dim">nothing left on php to move</li>
    </ol>
    <template v-if="offline">
    <h4 class="wg-label">try your own (made-up routes and traffic)</h4>
    <div v-for="(r, i) in routes" :key="i" class="wg-row" style="gap:6px">
      <input v-model="r.uri" class="wg-input" style="width:130px" :aria-label="'route ' + (i + 1) + ' uri'" spellcheck="false" />
      <label class="wg-check"><input v-model="r.write" type="checkbox" /> write</label>
      <label class="wg-check"><input v-model="r.auth" type="checkbox" /> auth</label>
      <label class="wg-check"><input v-model="r.session" type="checkbox" /> session</label>
      <input v-model.number="r.hits" class="wg-input" style="width:64px" inputmode="numeric" :aria-label="'route ' + (i + 1) + ' shadowed hits'" title="shadowed hits" />
      <input v-model.number="r.p95" class="wg-input" style="width:64px" inputmode="numeric" :aria-label="'route ' + (i + 1) + ' php p95 ms'" title="php p95 ms" />
      <input v-model.number="r.diffs" class="wg-input" style="width:52px" inputmode="numeric" :aria-label="'route ' + (i + 1) + ' shadow diffs'" title="shadow diffs" />
      <button type="button" class="wg-btn sm ghost" :aria-label="'remove route ' + (i + 1)" @click="routes.splice(i, 1)">×</button>
    </div>
    <div class="wg-row"><button type="button" class="wg-btn sm" @click="addRoute">+ route</button><span class="wg-hint">columns: hits · php p95 ms · diffs</span></div>
    <ol class="wg-log" aria-label="ranked candidates" style="padding-left:2.2em;list-style-position:outside">
      <li v-for="c in ranked" :key="c.route">
        <b>{{ c.route }}</b> <span class="wg-dim">{{ c.methods }}</span> · score <b>{{ c.score }}</b> · safe {{ c.safe }} · value {{ c.value }}
        <div class="wg-row" style="gap:4px"><span v-for="w in c.why" :key="w" class="wg-pill" data-lane="none">{{ w }}</span>
          <button type="button" class="wg-btn sm primary" @click="move(c.route)">move this</button></div>
      </li>
      <li v-if="!ranked.length" class="wg-dim">nothing left on php to move</li>
    </ol>
    </template>
    <Takeaway :text="tip" />
    <CodeOut v-model="tab" :tabs="tabs" copy-label="copy" />
  </WidgetFrame>
</template>
