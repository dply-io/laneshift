<script setup lang="ts">
// Same first-match-wins glob as Laneshift\RouteMap::match() and proxy/config.go (`*` = any chars incl. `/`).
import { computed, ref } from 'vue'
import { globRe } from './kit/util'
import { useLive, useServer } from './kit/live'

// live mode: ask the real proxy where a request goes (it answers with X-Laneshift-Lane). The live route map is the demo's config/laneshift.php,
// so YOUR edited rules are matched by RouteMap::match() on the PHP lane; the "real answer" row is what the running proxy actually did.
const { st, call } = useLive()
const real = ref<{ lane: string; status: number; ms: number; cache?: string; canary?: string } | null>(null)
async function probeReal() {
  fire.value++
  const p = (path.value.trim() || '/').replace(/^(?!\/)/, '/')
  const h = await call(p, { method: 'GET' }) // GET only: probing arbitrary paths with POST/PUT/DELETE would really run them
  real.value = h ? { lane: h.lane, status: h.status, ms: h.ms, cache: h.headers['x-laneshift-cache'], canary: h.headers['x-laneshift-canary'] } : null
}

const DEFAULT = `/search*      rust
/export/*     go    GET,POST
/api/v2/*     rust  GET shadow`
const text = ref(DEFAULT)
const method = ref('GET'), path = ref('/search?q=lamp')
const fire = ref(0), preset = ref('')
const presets = [
  { id: 'search', label: '/search?q=mug', m: 'GET', p: '/search?q=mug' },
  { id: 'exp', label: 'POST /export/orders.csv', m: 'POST', p: '/export/orders.csv' },
  { id: 'exp-put', label: 'PUT /export/x (method miss)', m: 'PUT', p: '/export/x' },
  { id: 'v2', label: '/api/v2/products', m: 'GET', p: '/api/v2/products' },
  { id: 'dash', label: '/dashboard', m: 'GET', p: '/dashboard' },
]
const parsed = computed(() => {
  const rules: any[] = [], errors: string[] = []
  text.value.split('\n').forEach((raw, i) => {
    const line = raw.replace(/#.*/, '').trim(); if (!line) return
    const [p, lane, ...rest] = line.split(/\s+/)
    if (!p.startsWith('/') && !p.startsWith('*')) return errors.push(`line ${i + 1}: path must start with / or *`)
    if (!['rust', 'go'].includes(lane)) return errors.push(`line ${i + 1}: lane must be rust or go (php is the fallback)`)
    const r: any = { path: p, lane, methods: null as string[] | null, shadow: false, re: globRe(p) }
    for (const x of rest) x === 'shadow' ? (r.shadow = true) : (r.methods = x.toUpperCase().split(','))
    rules.push(r)
  })
  return { rules, errors }
})
const route = computed(() => {
  const p = (path.value.trim() || '/').split(/[?#]/)[0]
  const i = parsed.value.rules.findIndex((r) => (!r.methods || r.methods.includes(method.value)) && r.re.test(p))
  const why = parsed.value.rules.map((r, k) => (r.methods && !r.methods.includes(method.value) ? (r.re.test(p) ? 'method' : '') : r.re.test(p) ? 'hit' : ''))
  return { i, lane: i < 0 ? 'php' : parsed.value.rules[i].lane, p, why }
})
// online, the decision comes from Laneshift\RouteMap::match() over the edited rules; the JS matcher above is the offline copy
const srv = useServer<{ match: { rule: number; lane: string } }>(() => '/lane/php/widgets/proxy', () => ({
  listen: '127.0.0.1:8080', routes: parsed.value.rules.map((r) => ({ path: r.path, lane: r.lane, methods: r.methods, shadow: r.shadow })),
  test: { method: method.value, path: route.value.p || '/' },
}))
const decided = computed(() => (!srv.offline.value && srv.data.value?.match ? srv.data.value.match : { rule: route.value.i, lane: route.value.lane }))
const send = () => fire.value++
const tip = computed(() => {
  if (!fire.value) return ''
  const R = parsed.value.rules, d = decided.value, who = `${method.value} ${route.value.p}`
  const lane = d.lane === 'php' ? 'PHP' : d.lane === 'rust' ? 'Rust' : 'Go'
  let s = d.rule >= 0 ? `Your ${who} matches rule ${d.rule + 1} (${R[d.rule]?.path}), so ${lane} answers.` : `Your ${who} matches none of the rules, so it falls back to PHP.`
  const miss = route.value.why.findIndex((w) => w === 'method')
  if (d.rule < 0 && miss >= 0) s = `Your ${who} matches the path of rule ${miss + 1} (${R[miss].path}) but not its methods (${R[miss].methods?.join(', ')}), so it falls back to PHP.`
  if (srv.error.value) s += ` The server check failed (${srv.error.value}), so this is the browser's own answer.`
  if (real.value) s += ` The running proxy sent a real GET to ${real.value.lane} (status ${real.value.status}).`
  return s
})
function usePreset(x: any) { method.value = x.m; path.value = x.p; preset.value = x.id; send() }
function reset() { text.value = DEFAULT; method.value = 'GET'; path.value = '/search?q=lamp'; preset.value = ''; send() }
const out = computed(() => `<?php\n// config/laneshift.php\nreturn [\n  'lanes' => [\n    'rust' => ['url' => 'http://127.0.0.1:7001'],\n    'go'   => ['url' => 'http://127.0.0.1:7002'],\n  ],\n  'routes' => [\n${parsed.value.rules.map((r) => `    ['path' => '${r.path}', 'lane' => '${r.lane}'${r.methods ? `, 'methods' => [${r.methods.map((m: string) => `'${m}'`).join(', ')}]` : ''}${r.shadow ? ", 'shadow' => true" : ''}],`).join('\n')}\n  ],\n];\n`)
const ann = computed(() => `${method.value} ${route.value.p} goes to ${decided.value.lane}, ${decided.value.rule < 0 ? 'fallback' : 'rule ' + (decided.value.rule + 1)}`)
</script>

<template>
  <WidgetFrame title="Try a path against your rules" goal="Pick an example or type a path: the rule that matches first decides which lane (PHP, Rust or Go) answers. Edit the rules to change the answer." :announce="ann" :live="st" @reset="reset">
    <Presets v-model="preset" :items="presets" label="try" @pick="usePreset($event as any)" />
    <div class="wg-two">
      <div style="min-width:0">
        <label class="wg-label" for="rm-rules">rules (path lane [METHODS] [shadow])</label>
        <CodeEdit id="rm-rules" v-model="text" lang="routes" rows="5" @input="send" />
        <p v-for="e in parsed.errors" :key="e" class="wg-bad wg-hint">{{ e }}</p>
      </div>
      <div style="min-width:0">
        <span class="wg-label">first match wins</span>
        <div style="overflow-x:auto"><table style="width:100%;border-collapse:collapse">
          <tbody>
          <tr v-for="(r, i) in parsed.rules" :key="i" :data-lane="r.lane" :style="decided.rule === i ? 'background:color-mix(in srgb,var(--c) 10%,transparent);box-shadow:inset 2px 0 var(--c)' : ''">
            <td class="wg-dim" style="padding:5px 8px">{{ i + 1 }}</td><td><code>{{ r.path }}</code></td>
            <td class="wg-dim">{{ (r.methods || ['*']).join(',') }}{{ r.shadow ? ' · shadow' : '' }}</td>
            <td style="text-align:right;padding-right:8px"><LanePill :lane="r.lane" /> <span v-if="route.why[i] === 'method'" class="wg-warn" title="path matched, method did not">✗m</span></td>
          </tr>
          <tr data-lane="php" :style="decided.rule < 0 ? 'background:color-mix(in srgb,var(--c) 10%,transparent);box-shadow:inset 2px 0 var(--c)' : ''">
            <td class="wg-dim" style="padding:5px 8px">∗</td><td><code>everything else</code></td><td class="wg-dim">*</td><td style="text-align:right;padding-right:8px"><LanePill lane="php" /></td>
          </tr>
          </tbody>
        </table></div>
      </div>
    </div>
    <form class="wg-row" @submit.prevent="send">
      <label class="wg-sr" for="rm-m">Method</label>
      <Select id="rm-m" v-model="method" @change="send"><option>GET</option><option>POST</option><option>PUT</option><option>DELETE</option></Select>
      <label class="wg-sr" for="rm-p">Path</label>
      <input id="rm-p" v-model="path" class="wg-input grow" spellcheck="false" autocomplete="off" @input="send" />
      <output class="wg-row">→ <LanePill :lane="decided.lane" /> <span class="wg-dim">{{ decided.rule < 0 ? 'fallback' : 'rule ' + (decided.rule + 1) }}</span></output>
    </form>
    <div v-if="st.mode === 'live'" class="wg-row">
      <button type="button" class="wg-btn primary" @click="probeReal">ask the real proxy (GET {{ route.p }})</button>
      <template v-if="real"><span>answered by <LanePill :lane="real.lane as any" /> · {{ real.status }} · {{ real.ms }}ms<template v-if="real.canary"> · X-Laneshift-Canary: {{ real.canary }}</template><template v-if="real.cache"> · X-Laneshift-Cache: {{ real.cache }}</template></span>
        <span :class="real.lane === decided.lane ? 'wg-ok' : 'wg-warn'">{{ real.lane === decided.lane ? '= your rules above' : '≠ your rules above (the running stack uses the demo’s config/laneshift.php, shown in the docs page, plus canary/cache options)' }}</span></template>
      <span v-else class="wg-hint">sends a real GET (GET only, so nothing is changed) and reads <code>X-Laneshift-Lane</code></span>
    </div>
    <p v-if="srv.error.value" class="wg-bad wg-hint">{{ srv.error.value }}</p>
    <p v-else-if="!srv.offline.value" class="wg-hint">rule highlight: <code>Laneshift\RouteMap::match()</code> on the PHP lane, over the rules above</p>
    <div class="wg-flow stack">
      <LaneBox lane="proxy" title="proxy" :sub="`${method} ${route.p}`" on />
      <PacketLine :lane="decided.lane" on :fire="fire" />
      <div class="wg-lanes" style="flex:2 1 0">
        <LaneBox v-for="l in (['php', 'rust', 'go'] as const)" :key="l" :lane="l" :on="decided.lane === l" :off="decided.lane !== l" :sub="l === 'php' ? 'laravel' : l === 'rust' ? ':7001' : ':7002'" />
      </div>
    </div>
    <Takeaway :text="tip" />
    <CodeOut :code="out" file="config/laneshift.php" copy-label="copy as config" />
  </WidgetFrame>
</template>
