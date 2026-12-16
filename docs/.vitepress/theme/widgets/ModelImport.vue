<script setup lang="ts">
// Port of Laneshift\Models\Generator (TYPES, castKind, columnKind, goName, rust(), go()) fed by a
// CREATE TABLE or Schema::create parser instead of a live DB.
import { computed, onMounted, ref } from 'vue'
import { useLive, useServer } from './kit/live'
// the column types the real generator writes into each file
import rustPrelude from '../../../../stubs/models/prelude.rs?raw'
import goPrelude from '../../../../stubs/models/prelude.go?raw'

type Kind = 'int' | 'bool' | 'float' | 'string' | 'datetime' | 'date' | 'rawdatetime' | 'rawdate' | 'json' | 'decimal'
const TYPES: Record<Kind, [string, string]> = {
  int: ['i64', 'int64'], bool: ['Bool', 'bool'], float: ['f64', 'float64'], string: ['String', 'string'],
  datetime: ['DateTime', 'DateTime'], date: ['Date', 'Date'], rawdatetime: ['String', 'DateTimeString'], rawdate: ['String', 'DateString'], json: ['Json', 'JSON'], decimal: ['Decimal', 'Decimal'],
}
const RUST_KW = 'type match ref mod use fn impl struct enum loop move box where async await dyn in let self super trait static return crate as break const continue else extern false true for if mut pub unsafe while'.split(' ')

function castKind(cast: string): Kind | null {
  const b = cast.split(':')[0].toLowerCase()
  if (['int', 'integer'].includes(b)) return 'int'
  if (['bool', 'boolean'].includes(b)) return 'bool'
  if (['float', 'double', 'real'].includes(b)) return 'float'
  if (b === 'decimal') return 'decimal'
  if (['datetime', 'immutable_datetime', 'timestamp', 'custom_datetime', 'immutable_custom_datetime'].includes(b)) return 'datetime'
  if (['date', 'immutable_date'].includes(b)) return 'date'
  if (['array', 'json', 'object', 'collection', 'encrypted:array', 'encrypted:json'].includes(b)) return 'json'
  if (['string', 'encrypted', 'hashed'].includes(b)) return 'string'
  return null
}
function columnKind(typeName: string, full: string): Kind {
  const t = typeName.toLowerCase()
  if ((t === 'tinyint' && full.includes('(1)')) || ['bool', 'boolean', 'bit'].includes(t)) return 'bool'
  if (/int|serial/.test(t)) return 'int'
  if (/^(float|double|real|float4|float8)/.test(t)) return 'float'
  if (/^(decimal|numeric|money)/.test(t)) return 'decimal'
  if (/^(datetime|timestamp)/.test(t)) return 'datetime'
  if (t === 'date') return 'date'
  if (['json', 'jsonb'].includes(t)) return 'json'
  return 'string'
}
const goName = (c: string) => c.split('_').map((p) => (['id', 'url', 'uuid', 'ip', 'api'].includes(p.toLowerCase()) ? p.toUpperCase() : p.charAt(0).toUpperCase() + p.slice(1))).join('')
const studly = (s: string) => s.split(/[_\s-]+/).map((p) => p.charAt(0).toUpperCase() + p.slice(1)).join('')
const singular = (s: string) => (/ies$/.test(s) ? s.replace(/ies$/, 'y') : /(ss|us|is)$/.test(s) ? s : /(ses|xes|zes|ches|shes)$/.test(s) ? s.replace(/es$/, '') : s.replace(/s$/, ''))

// Laravel's own timestamp columns: Eloquent treats them as dates without a cast
const DATES = ['created_at', 'updated_at', 'deleted_at']
const rustType = (f: any) => TYPES[f.kind as Kind][0] + (f.kind === 'decimal' ? `<${f.scale}>` : '')
const goType = (f: any) => TYPES[f.kind as Kind][1] + (f.kind === 'decimal' ? f.scale : '')
// one column of `COLUMNS`, as Generator::select writes it for MySQL (backticks in the SQL) or Postgres
function select(mysql: boolean, column: string, type: string) {
  const q = mysql ? `\`${column}\`` : `"${column}"`
  if (mysql) return /date|time|decimal|json|enum/.test(type) ? `CAST(${q} AS CHAR) AS ${q}` : q
  return /^(int2|int4|int8|bool|float4|float8|text|varchar|bpchar|bigint|integer|boolean|bigserial|serial)$/.test(type) ? q : `${q}::text AS ${q}`
}

type Col = { column: string; type: string; full: string; nullable: boolean }
function parseSql(src: string): { table: string; cols: Col[] } | string {
  const m = /create\s+table\s+(?:if\s+not\s+exists\s+)?[`"\[]?(?:\w+[`"\]]?\.[`"\[]?)?(\w+)[`"\]]?\s*\(([\s\S]*)\)[^)]*$/i.exec(src.replace(/--.*$/gm, '').trim().replace(/;\s*$/, ''))
  if (!m) return 'expected CREATE TABLE name ( ... )'
  const parts: string[] = []; let depth = 0, cur = ''
  for (const ch of m[2]) { if (ch === '(') depth++; if (ch === ')') depth--; if (ch === ',' && !depth) { parts.push(cur); cur = '' } else cur += ch }
  parts.push(cur)
  const cols: Col[] = []
  for (const p of parts.map((x) => x.trim()).filter(Boolean)) {
    if (/^(primary|key|unique|constraint|foreign|index|fulltext|check)\b/i.test(p)) continue
    const c = /^[`"\[]?(\w+)[`"\]]?\s+(\w+)(\s*\([^)]*\))?(.*)$/is.exec(p); if (!c) continue
    const rest = c[4] || ''
    cols.push({ column: c[1], type: c[2], full: (c[2] + (c[3] || '')).replace(/\s/g, ''), nullable: !/not\s+null|primary\s+key/i.test(rest) && !/serial/i.test(c[2]) })
  }
  return { table: m[1], cols }
}
const MIG: Record<string, [string, boolean?]> = {
  id: ['bigint'], bigIncrements: ['bigint'], increments: ['int'], bigInteger: ['bigint'], integer: ['int'], unsignedBigInteger: ['bigint'], unsignedInteger: ['int'], smallInteger: ['smallint'], tinyInteger: ['tinyint'],
  foreignId: ['bigint'], string: ['varchar'], text: ['text'], longText: ['text'], mediumText: ['text'], char: ['char'], uuid: ['char'], ulid: ['char'], enum: ['varchar'], boolean: ['tinyint(1)'],
  timestamp: ['timestamp'], dateTime: ['datetime'], date: ['date'], json: ['json'], jsonb: ['jsonb'], decimal: ['decimal'], float: ['double'], double: ['double'],
}
function parseMigration(src: string): { table: string; cols: Col[] } | string {
  const h = /Schema::create\(\s*['"](\w+)['"]/.exec(src); if (!h) return 'expected Schema::create(\'table\', ...)'
  const cols: Col[] = []
  for (const stmt of src.slice(src.indexOf('{', h.index) + 1).split(';')) {
    const s = stmt.trim(); const m = /^\$table((?:\s*->\s*\w+\([^)]*\))+)/.exec(s); if (!m) continue
    const calls = [...m[1].matchAll(/->\s*(\w+)\(([^)]*)\)/g)].map((x) => [x[1], x[2].trim()] as const)
    const [fn, args] = calls[0]; const nullable = calls.some(([f]) => f === 'nullable')
    const name = (args.match(/['"](\w+)['"]/) || [])[1]
    const add = (column: string, t: string, nl = nullable) => cols.push({ column, type: t.replace(/\(.*/, ''), full: t, nullable: nl })
    if (fn === 'timestamps' || fn === 'timestampsTz') { add('created_at', 'timestamp', true); add('updated_at', 'timestamp', true) }
    else if (fn === 'softDeletes') add('deleted_at', 'timestamp', true)
    else if (fn === 'rememberToken') add('remember_token', 'varchar', true)
    else if (fn === 'id') add(name || 'id', 'bigint', false)
    else if (fn === 'morphs') { add(`${name}_type`, 'varchar', nullable); add(`${name}_id`, 'bigint', nullable) }
    else if (fn === 'foreignIdFor') { const mdl = (args.match(/(\w+)::class/) || [])[1]; if (mdl) add(`${mdl.replace(/([a-z])([A-Z])/g, '$1_$2').toLowerCase()}_id`, 'bigint') }
    else if (MIG[fn] && name) add(name, MIG[fn][0])
  }
  return { table: h[1], cols }
}
const SAMPLES = {
  mysql: `CREATE TABLE \`posts\` (
  \`id\` bigint unsigned NOT NULL AUTO_INCREMENT,
  \`user_id\` bigint unsigned NOT NULL,
  \`title\` varchar(255) NOT NULL,
  \`body\` text NULL,
  \`published\` tinyint(1) NOT NULL DEFAULT 0,
  \`price\` decimal(8,2) NOT NULL,
  \`meta\` json NULL,
  \`type\` varchar(20) NOT NULL,
  \`published_at\` timestamp NULL,
  \`created_at\` timestamp NULL,
  PRIMARY KEY (\`id\`)
);`,
  migration: `Schema::create('categories', function (Blueprint $table) {
    $table->id();
    $table->foreignId('parent_id')->nullable()->constrained('categories');
    $table->string('name');
    $table->string('slug')->unique();
    $table->boolean('visible')->default(true);
    $table->json('settings')->nullable();
    $table->decimal('weight', 8, 2);
    $table->timestamps();
    $table->softDeletes();
});`,
  pg: `CREATE TABLE public.api_keys (
  id bigserial PRIMARY KEY,
  owner_uuid uuid NOT NULL,
  hits integer NOT NULL,
  ratio double precision,
  active boolean NOT NULL,
  scopes jsonb NOT NULL,
  expires_on date,
  last_used_at timestamp(0) without time zone
);`,
}
const presets = [{ id: 'mysql', label: 'MySQL posts' }, { id: 'migration', label: 'migration' }, { id: 'pg', label: 'Postgres api_keys' }]
const src = ref(SAMPLES.mysql), casts = ref('meta:array, price:decimal:2'), hidden = ref(''), preset = ref('mysql'), lang = ref('rust')
function pick(p: { id: string }) { src.value = (SAMPLES as any)[p.id]; casts.value = p.id === 'mysql' ? 'meta:array, price:decimal:2' : ''; hidden.value = ''; preset.value = p.id }
function reset() { pick({ id: 'mysql' }) }

// Online: the real Laneshift\Models\Generator over the demo app's Eloquent models and database (PHP lane), then the rust and go
// lanes serving a real row through the structs it generated. The SQL paste converter below is the static-hosting fallback.
const gen = useServer<{ models: { name: string; table: string; fields: unknown[] }[]; rust: string; go: string }>(() => '/lane/php/widgets/models')
const { st, call } = useLive()
const app = gen.data
const rows = ref<{ lane: 'rust' | 'go'; status: number; text: string }[]>([])
const appLang = ref('rust')
async function loadRows() {
  const out: typeof rows.value = []
  for (const lane of ['rust', 'go'] as const) {
    const r = await call(`/lane/${lane}/products?limit=1`)
    if (r) out.push({ lane, status: r.status, text: r.text.trim().slice(0, 300) })
  }
  rows.value = out
}
onMounted(loadRows)
function refresh() { gen.load(); loadRows() }
const appTabs = computed(() => [{ id: 'rust', label: 'models.rs', lane: 'rust', code: app.value?.rust ?? '' }, { id: 'go', label: 'models.go', lane: 'go', code: app.value?.go ?? '' }])
const model = computed(() => {
  const p = /Schema::create/.test(src.value) ? parseMigration(src.value) : parseSql(src.value)
  if (typeof p === 'string') return { err: p }
  const cm: Record<string, string> = {}
  for (const x of casts.value.split(',')) { const [k, ...v] = x.trim().split(':'); if (k && v.length) cm[k] = v.join(':') }
  const hid = hidden.value.split(',').map((s) => s.trim()).filter(Boolean)
  const fields = p.cols.map((c) => {
    const cast = cm[c.column] ?? (DATES.includes(c.column) ? 'datetime' : '')
    const ck = cast ? castKind(cast) : null
    let kind: Kind = ck ?? columnKind(c.type, c.full)
    if (!ck && kind === 'datetime') kind = 'rawdatetime'
    if (!ck && kind === 'date') kind = 'rawdate'
    if (!ck && kind === 'decimal') kind = 'string'
    const scale = kind === 'decimal' ? Number(cast.split(':')[1] ?? 2) : 0
    const mysql = src.value.includes('`') || /Schema::create/.test(src.value)
    return { column: c.column, kind, scale, select: select(mysql, c.column, c.type.toLowerCase()), cast: cm[c.column] && ck ? cm[c.column] : '', nullable: c.nullable, hidden: hid.includes(c.column) }
  })
  return { name: studly(singular(p.table)), table: p.table, fields }
})
const rust = computed(() => {
  const m = model.value as any; if (m.err) return ''
  let o = '// @generated by `php artisan laneshift:models` - do not edit.\n#![allow(dead_code)]\nuse serde::{Deserialize, Serialize};\n\n/// `config(\'app.timezone\')`.\nconst APP_TIMEZONE: chrono::Utc = chrono::Utc;\n\n' + rustPrelude
  o += `\n#[derive(Debug, Clone, Serialize, Deserialize, sqlx::FromRow)]\npub struct ${m.name} {\n`
  for (const f of m.fields) {
    const t = rustType(f)
    o += `${f.hidden ? '    #[serde(skip_serializing)]\n' : ''}    pub ${RUST_KW.includes(f.column) ? 'r#' + f.column : f.column}: ${f.nullable ? `Option<${t}>` : t},\n`
  }
  const columns = m.fields.map((f: any) => f.select).join(', ').replace(/["\\]/g, '\\$&')
  return o + `}\n\nimpl ${m.name} {\n    pub const TABLE: &'static str = "${m.table}";\n    /// Select list \`sqlx::Any\` can read: \`format!("select {} from {}", Self::COLUMNS, Self::TABLE)\`.\n    pub const COLUMNS: &'static str = "${columns}";\n}\n`
})
const go = computed(() => {
  const m = model.value as any; if (m.err) return ''
  const kinds = new Set(m.fields.map((f: any) => f.kind))
  let o = '// Code generated by `php artisan laneshift:models`. DO NOT EDIT.\n\npackage models\n\n'
  if (['datetime', 'date', 'rawdatetime', 'rawdate', 'json', 'decimal'].some((k) => kinds.has(k))) {
    o += `import (\n\t"database/sql/driver"\n\t"fmt"\n\t"strconv"\n\t"time"\n)\n\n// appTimezone is config('app.timezone').\nconst appTimezone = "UTC"\n\n${goPrelude}\n`
    for (const s of [...new Set<number>(m.fields.filter((f: any) => f.kind === 'decimal').map((f: any) => f.scale))].sort())
      o += `// Decimal${s} is a \`decimal:${s}\` cast.\ntype Decimal${s} string\n\nfunc (d *Decimal${s}) Scan(v any) error {\n\tx, err := decimal(v, ${s})\n\t*d = Decimal${s}(x)\n\treturn err\n}\n\n`
  }
  const rows = m.fields.map((f: any) => [goName(f.column), (f.nullable && f.kind !== 'json' ? '*' : '') + goType(f), `\`db:"${f.column}" json:"${f.hidden ? '-' : f.column}"\``])
  const w1 = Math.max(...rows.map((r: string[]) => r[0].length)), w2 = Math.max(...rows.map((r: string[]) => r[1].length))
  o += `type ${m.name} struct {\n` + rows.map((r: string[]) => `\t${r[0].padEnd(w1)} ${r[1].padEnd(w2)} ${r[2]}\n`).join('')
  return o + `}\n\nfunc (${m.name}) TableName() string { return "${m.table}" }\n`
})
const tabs = computed(() => [{ id: 'rust', label: 'models.rs', lane: 'rust', code: rust.value }, { id: 'go', label: 'models.go', lane: 'go', code: go.value }])
const take = computed(() => {
  if (!gen.offline.value) {
    if (gen.error.value) return 'The request failed: ' + gen.error.value + '.'
    const a = app.value; if (!a) return ''
    const n = a.models.reduce((t, m) => t + m.fields.length, 0)
    const got = rows.value.map((r) => `${r.lane} ${r.status === 200 ? 'read a real product row' : 'answered HTTP ' + r.status}`).join(', ')
    return `PHP read this app's database and wrote ${a.models.length} model${a.models.length === 1 ? '' : 's'} (${n} fields) for Rust and Go${got ? '; then ' + got + ' using them' : ''}.`
  }
  const m = model.value as any
  if (m.err) return `Nothing was generated: ${m.err}.`
  const hid = m.fields.filter((f: any) => f.hidden).length, cs = m.fields.filter((f: any) => f.cast).length, nl = m.fields.filter((f: any) => f.nullable).length
  return `Worked out in your browser: table "${m.table}" became a ${m.name} struct with ${m.fields.length} field${m.fields.length === 1 ? '' : 's'} in Rust and Go; ${nl} can be empty${cs ? `, ${cs} changed by a cast` : ''}${hid ? `, ${hid} hidden from JSON` : ''}.`
})
const ann = computed(() => ('err' in model.value ? `parse error: ${(model.value as any).err}` : `${(model.value as any).name}: ${(model.value as any).fields.length} fields`))
</script>

<template>
  <WidgetFrame title="Turn a database table into Rust and Go structs" goal="Pick an example or paste your own table definition and see the Rust and Go code made for it. When the demo is running, it reads the real database instead." :live="gen.st.value" :announce="ann" @reset="gen.offline.value ? reset() : refresh()">
    <template v-if="!gen.offline.value">
      <div class="wg-row">
        <button type="button" class="wg-btn sm" :disabled="gen.busy.value" @click="refresh">run laneshift:models again</button>
        <span class="wg-hint">{{ app ? app.models.map((m) => `${m.name} (${m.table}, ${m.fields.length})`).join(' · ') : gen.error.value || "reading this app's database…" }}</span>
      </div>
      <template v-if="app">
        <CodeOut v-model="appLang" :tabs="appTabs" copy-label="copy struct" />
        <ul class="wg-log" style="list-style:none;margin:0;padding:6px 10px">
          <li v-for="r in rows" :key="r.lane" style="overflow-wrap:anywhere"><LanePill :lane="r.lane" /> {{ r.status }} <span class="wg-dim">/lane/{{ r.lane }}/products?limit=1</span> <code>{{ r.text }}</code></li>
        </ul>
      </template>
    </template>
    <template v-else>
    <Presets v-model="preset" :items="presets" label="paste" @pick="pick" />
    <label class="wg-label" for="mi-src">CREATE TABLE or Schema::create migration</label>
    <CodeEdit id="mi-src" v-model="src" rows="9" @input="preset = ''" />
    <div class="wg-two">
      <div><label class="wg-label" for="mi-c">$casts (column:cast, …)</label><input id="mi-c" v-model="casts" class="wg-input" style="width:100%" spellcheck="false" placeholder="meta:array, price:decimal:2" /></div>
      <div><label class="wg-label" for="mi-h">$hidden (columns)</label><input id="mi-h" v-model="hidden" class="wg-input" style="width:100%" spellcheck="false" placeholder="password" /></div>
    </div>
    <p v-if="(model as any).err" class="wg-bad">✘ {{ (model as any).err }}</p>
    <template v-else>
      <div style="overflow-x:auto"><table style="width:100%;font-size:12px">
        <thead><tr><th>column</th><th>kind</th><th>Rust</th><th>Go</th></tr></thead>
        <tbody>
          <tr v-for="f in (model as any).fields" :key="f.column">
            <td><code>{{ f.column }}</code><span v-if="f.hidden" class="wg-warn"> hidden</span></td>
            <td class="wg-dim">{{ f.kind }}<span v-if="f.cast" class="wg-ok"> ← cast {{ f.cast }}</span></td>
            <td><LanePill lane="rust">{{ f.nullable ? `Option<${rustType(f)}>` : rustType(f) }}</LanePill></td>
            <td><LanePill lane="go">{{ (f.nullable && f.kind !== 'json' ? '*' : '') + goType(f) }}</LanePill></td>
          </tr>
        </tbody>
      </table></div>
      <CodeOut v-model="lang" :tabs="tabs" copy-label="copy struct" />
    </template>
    </template>
    <Takeaway :text="take" />
  </WidgetFrame>
</template>

<style>
/* the frame body is a grid with an auto column: one long code line would stretch the whole widget */
.wg[aria-label="Turn a database table into Rust and Go structs"] > .wg-body { grid-template-columns: minmax(0, 1fr); }
</style>
