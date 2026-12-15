<script setup lang="ts">
// Laravel 11/12 paginator JSON: LengthAware (with UrlWindow links), simple, cursor; as Resource::collection or raw.
import { computed, reactive, ref, watch } from 'vue'
import { useLive } from './kit/live'
import { lengthAware, simple, cursor } from './lib/paginate.ts'

type Mode = 'length' | 'simple' | 'cursor'
const init = () => ({ page: 3, perPage: 15, total: 240, path: '/api/users', query: 'sort=name', wrap: true })
const s = reactive(init())
const mode = ref<Mode>('length')
const cur = ref<string | null>(null)
const tab = ref('json')
const preset = ref('')
const modes = [{ id: 'length', label: 'paginate()' }, { id: 'simple', label: 'simple_paginate()' }, { id: 'cursor', label: 'cursor_paginate()' }]
const presets = [
  { id: 'mid', label: '240 rows, page 3' }, { id: 'deep', label: '1500 rows, page 50 (ellipsis)' }, { id: 'small', label: '40 rows (no gaps)' }, { id: 'empty', label: 'empty set' }, { id: 'last', label: 'last page, partial' },
]
function pick(p: { id: string }) {
  preset.value = p.id; Object.assign(s, { path: '/api/users', query: 'sort=name' })
  const m: Record<string, [number, number, number]> = { mid: [3, 15, 240], deep: [50, 15, 1500], small: [2, 15, 40], empty: [1, 15, 0], last: [16, 15, 232] }
  ;[s.page, s.perPage, s.total] = m[p.id]; cur.value = null
}
function reset() { livePage.value = 1; livePer.value = 5; Object.assign(s, init()); mode.value = 'length'; cur.value = null; preset.value = ''; tab.value = 'json' }
const num = (v: unknown, d: number, lo = 0) => Math.max(lo, Math.floor(Number(v)) || d)
const per = computed(() => num(s.perPage, 15, 1)), total = computed(() => num(s.total, 0)), lastPage = computed(() => Math.max(Math.ceil(total.value / per.value), 1))
const page = computed(() => Math.min(num(s.page, 1, 1), lastPage.value))
const query = computed(() => Object.fromEntries(new URLSearchParams(s.query)))
const row = (id: number) => ({ id, name: `User ${id}` })
const ids = computed(() => Array.from({ length: total.value }, (_, i) => i + 1))
const offset = computed(() => (page.value - 1) * per.value)
const items = computed(() => ids.value.slice(offset.value, offset.value + per.value).map(row))
// live mode: fetch the real paginator JSON from the chosen lane (php /lane/php/products/page, rust /lane/rust/products/page, go /lane/go/resources)
const { st, call } = useLive()
const liveOn = computed(() => st.value.mode === 'live')
type L = 'php' | 'rust' | 'go'
const lane = ref<L>('rust')
const livePer = ref(5)
const livePage = ref(1)
const liveData = ref<any>(null)
const liveFail = ref('')
const liveRes = ref<{ status: number; lane: string; ms: number; url: string } | null>(null)
async function fetchLive() {
  if (!liveOn.value) return
  const kind = mode.value === 'length' ? 'length' : mode.value
  const path = lane.value === 'go' ? '/lane/go/resources' : `/lane/${lane.value}/products/page`
  const q = new URLSearchParams({ kind, per_page: String(livePer.value) })
  if (mode.value === 'cursor') { if (cur.value) q.set('cursor', cur.value) } else q.set('page', String(livePage.value))
  const h = await call(`${path}?${q}`)
  if (h?.json) { liveData.value = h.json; liveFail.value = ''; liveRes.value = { status: h.status, lane: h.lane, ms: h.ms, url: h.url } }
  else liveFail.value = h ? `HTTP ${h.status} from ${h.lane} with no JSON` : st.value.why || 'the stack did not answer'
}
watch([lane, mode, livePer, livePage, cur, liveOn], () => { if (liveOn.value) fetchLive() }, { immediate: true })
const showLive = computed(() => liveOn.value && !!liveData.value)
const result = computed<any>(() => {
  if (showLive.value) return liveData.value
  const o = { path: s.path, query: query.value, perPage: per.value, page: page.value }
  if (mode.value === 'length') return lengthAware(items.value, { ...o, total: total.value }, s.wrap)
  if (mode.value === 'simple') return simple(items.value, { ...o, hasMore: total.value > page.value * per.value }, s.wrap)
  const r: any = cursor(ids.value, per.value, cur.value, s.path, s.wrap)
  r.data = r.data.map(row); return r
})
const meta = computed(() => (result.value.meta ?? result.value))
const links = computed<any[]>(() => meta.value.links ?? [])
const dec = (l: string) => l.replace('&laquo;', '«').replace('&raquo;', '»')
function go(url: string | null) { if (!url) return; const m = /[?&]page=(\d+)/.exec(url); if (m) { s.page = +m[1]; livePage.value = +m[1] } }
function curGo(c: string | null) { if (c) cur.value = c }
function setMode(m: string) { mode.value = m as Mode; cur.value = null }
const next = computed(() => (result.value.links ? result.value.links.next : result.value.next_page_url))
const prev = computed(() => (result.value.links ? result.value.links.prev : result.value.prev_page_url))
const json = computed(() => JSON.stringify(result.value, null, 2))
const snippets = computed(() => {
  const fn = { length: 'paginate', simple: 'simple_paginate', cursor: 'cursor_paginate' }[mode.value]
  const phpFn = { length: 'paginate', simple: 'simplePaginate', cursor: 'cursorPaginate' }[mode.value]
  const args = mode.value === 'length' ? 'items, total, per_page, page, path, &query' : mode.value === 'simple' ? 'items, per_page, page, path, &query' : 'items, per_page, cursor, path'
  const goFn = fn.replace(/(^|_)(\w)/g, (_: string, __: string, c: string) => c.toUpperCase())
  const goArgs = args.replace('&query', 'query').replace(/_(\w)/g, (_: string, c: string) => c.toUpperCase())
  return [
    { id: 'json', label: 'JSON', code: json.value },
    { id: 'rust', label: 'Rust', lane: 'rust', code: `let body = laneshift::${fn}(${args});\n// total = ${total.value}, per_page = ${per.value}, page = ${page.value}, path = "${s.path}"\nJson(body)` },
    { id: 'go', label: 'Go', lane: 'go', code: `body := laneshift.${goFn}(${goArgs})\njson.NewEncoder(w).Encode(body)` },
    { id: 'php', label: 'PHP', lane: 'php', code: `// the shape both lanes reproduce\nreturn UserResource::collection(\n    User::query()->orderBy('name')->${phpFn}(${per.value})\n);${s.wrap ? '' : '\n// raw paginator JSON (no data/links/meta wrapper): return the paginator itself'}` },
  ]
})
const take = computed(() => {
  const d: any[] = result.value.data ?? [], range = d.length ? `ids ${d[0].id} to ${d[d.length - 1].id}` : 'no rows'
  const kind = { length: 'full', simple: 'simple', cursor: 'cursor' }[mode.value]
  if (liveOn.value && liveFail.value) return `The request failed: ${liveFail.value}.`
  if (showLive.value && liveRes.value) {
    const m = meta.value
    return `The ${liveRes.value.lane} lane answered (HTTP ${liveRes.value.status}) with ${d.length} row${d.length === 1 ? '' : 's'} (${range})${mode.value === 'length' && m.last_page ? `, page ${m.current_page} of ${m.last_page}` : ''}${mode.value === 'cursor' ? (m.next_cursor ? ', and a cursor for the next page' : ', and no next page') : ''}.`
  }
  if (liveOn.value) return ''
  const more = mode.value === 'cursor' ? (meta.value.next_cursor ? 'a cursor for the next page' : 'no next page') : next.value ? 'a next page' : 'no next page'
  return `Worked out in your browser (${kind} pagination): ${d.length} row${d.length === 1 ? '' : 's'} (${range})${mode.value === 'length' ? `, page ${page.value} of ${lastPage.value}` : ''}, and ${more}.`
})
const ann = computed(() => showLive.value ? `live ${lane.value} page, ${result.value.data.length} items` : mode.value === 'cursor' ? `cursor page, ${result.value.data.length} items` : `page ${page.value} of ${lastPage.value}, ${items.value.length} items`)
</script>

<template>
  <WidgetFrame title="Page through a long list" goal="Choose a style of paging, then press the page buttons or change the numbers. The row numbers and the JSON below show exactly what an API would send for that page." :announce="ann" :live="st" @reset="reset">
    <Presets :model-value="mode" :items="modes" label="method" @pick="setMode($event.id)" />
    <div v-if="liveOn" class="wg-row">
      <label class="wg-check"><span class="wg-label">answered by</span><Select v-model="lane" aria-label="lane" @change="livePage = 1; cur = null"><option>php</option><option>rust</option><option>go</option></Select></label>
      <label class="wg-check"><span class="wg-label">per_page</span><input v-model.number="livePer" type="number" min="1" max="50" class="wg-input" style="width:72px" @change="livePage = 1; cur = null" /></label>
      <span v-if="liveRes" class="wg-dim"><code>GET {{ liveRes.url }}</code> → <b :class="liveRes.status === 200 ? 'wg-ok' : 'wg-bad'">{{ liveRes.status }}</b> <LanePill :lane="(liveRes.lane as any)" /> {{ liveRes.ms }}ms · real rows from the products table</span>
    </div>
    <Presets v-if="!liveOn" v-model="preset" :items="presets" label="try" @pick="pick" />
    <div v-if="!liveOn" class="wg-row">
      <template v-if="mode !== 'cursor'"><label class="wg-label" for="rp-page">page</label><input id="rp-page" v-model="s.page" class="wg-input" style="width:72px" inputmode="numeric" /></template>
      <label class="wg-label" for="rp-per">per_page</label><input id="rp-per" v-model="s.perPage" class="wg-input" style="width:72px" inputmode="numeric" />
      <label class="wg-label" for="rp-total">{{ mode === 'cursor' ? 'rows' : 'total' }}</label><input id="rp-total" v-model="s.total" class="wg-input" style="width:84px" inputmode="numeric" />
      <label class="wg-label" for="rp-path">path</label><input id="rp-path" v-model="s.path" class="wg-input" style="width:130px" spellcheck="false" />
      <template v-if="mode !== 'cursor'"><label class="wg-label" for="rp-q">query</label><input id="rp-q" v-model="s.query" class="wg-input" style="width:120px" spellcheck="false" /></template>
      <label class="wg-check"><input v-model="s.wrap" type="checkbox" /> Resource::collection wrapper</label>
    </div>
    <p v-if="mode === 'simple'" class="wg-hint">simple_paginate never runs COUNT(*); it fetches per_page + 1 rows to learn whether a next page exists. “total” here is only the demo table size.</p>
    <nav class="wg-row" aria-label="paginator links" style="gap:4px">
      <template v-if="mode === 'length'">
        <button v-for="(l, i) in links" :key="i" type="button" class="wg-btn sm" :disabled="!l.url" :aria-pressed="l.active" :aria-current="l.active ? 'page' : undefined" @click="go(l.url)">{{ dec(l.label) }}</button>
      </template>
      <template v-else-if="mode === 'simple'">
        <button type="button" class="wg-btn sm" :disabled="!prev" @click="go(prev)">« Previous</button>
        <span class="wg-dim">page {{ showLive ? livePage : page }}</span>
        <button type="button" class="wg-btn sm" :disabled="!next" @click="go(next)">Next »</button>
      </template>
      <template v-else>
        <button type="button" class="wg-btn sm" :disabled="!meta.prev_cursor" @click="curGo(meta.prev_cursor)">« prev_cursor</button>
        <span class="wg-dim">ids {{ result.data[0]?.id ?? '–' }}–{{ result.data.at(-1)?.id ?? '–' }}</span>
        <button type="button" class="wg-btn sm" :disabled="!meta.next_cursor" @click="curGo(meta.next_cursor)">next_cursor »</button>
        <button v-if="cur" type="button" class="wg-btn sm ghost" @click="cur = null">first page</button>
      </template>
    </nav>
    <div class="wg-row" style="gap:4px" aria-label="items on this page">
      <span v-for="r in result.data.slice(0, 40)" :key="r.id" class="wg-pill" data-lane="none" style="min-width:34px;text-align:center">{{ r.id }}</span>
      <span v-if="!result.data.length" class="wg-dim">no rows: data is [] and from/to are null</span>
    </div>
    <Takeaway :text="take" />
    <CodeOut v-model="tab" :tabs="snippets" copy-label="copy" />
  </WidgetFrame>
</template>

<style>
/* the frame body is a grid with an auto column: one long code line would stretch the whole widget */
.wg[aria-label="Page through a long list"] > .wg-body { grid-template-columns: minmax(0, 1fr); }
</style>
