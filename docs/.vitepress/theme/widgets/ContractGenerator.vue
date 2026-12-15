<script setup lang="ts">
// Online: the PHP lane runs the real Reader, Generator and Differ over a copy of the demo's billing contract with the
// picked edit applied (no submitted PHP is ever run). Offline (static hosting): lib/contractgen.mjs, a line-for-line port of those
// classes checked byte-for-byte by scripts/contracts-golden.mjs, over a smaller contract you can edit freely.
import { computed, ref } from 'vue'
import { useServer } from './kit/live'
// @ts-ignore plain ES module shared with the node golden test
import { diff, go, isBreaking, openApi, openApiJson, readModel, rust } from './lib/contractgen.mjs'

const DEFAULT = String.raw`#[Doc('Lifecycle of an invoice.')]
enum InvoiceStatus: string
{
    case Draft = 'draft';
    case Open = 'open';
    case Paid = 'paid';
    case Void = 'void';
}

final class LineItem
{
    public string $sku;
    public int $qty;
    #[Doc('Price of one unit in cents.')]
    public int $unit_cents;
}

#[Contract('billing.invoice.find', method: 'GET', path: '/api/billing/invoices/{id}', response: FindResponse::class,
    name: 'FindInvoice', sideEffects: 'none', shadowSafe: true, timeoutMs: 2000)]
#[MapError(ModelNotFoundException::class, 404, 'invoice.not_found', 'Invoice :id was not found.')]
#[Doc('Fetch one invoice with its lines.')]
final class FindRequest
{
    #[Field(rules: 'required|integer|min:1', example: 1)]
    public int $id;
}

final class FindResponse
{
    public int $id;
    public string $number;
    public InvoiceStatus $status;
    public int $total_cents;
    #[Doc('Free text, null when none.')]
    public ?string $note;
    #[Field(items: LineItem::class)]
    public array $lines;
}
`
const rep = (a: string, b: string) => (s: string) => s.replace(a, b)
const presets = [
  { id: 'pristine', label: 'unchanged', f: (s: string) => s },
  { id: 'remove', label: 'remove a response field', f: rep('    public string $number;\n', '') },
  { id: 'rename', label: 'rename a response field', f: rep('public int $total_cents;', 'public int $total;') },
  { id: 'type', label: 'change a type', f: rep('public int $total_cents;', 'public string $total_cents;') },
  { id: 'req', label: 'add a required request field', f: rep('    public int $id;\n', '    public int $id;\n    public string $tenant;\n') },
  { id: 'opt', label: 'add an optional field (safe)', f: rep('    public int $total_cents;\n', '    public int $total_cents;\n    public ?string $currency;\n') },
  { id: 'status', label: 'change the 404 to 410', f: rep("404, 'invoice.not_found'", "410, 'invoice.not_found'") },
]
const text = ref(DEFAULT), tab = ref('schema'), preset = ref('')

const PRELUDE_RS = '// ... runtime prelude omitted in this playground: input merge, coercion, validation, error shapes\n//     (stubs/contracts/rust-prelude.rs, embedded in the real file)'
const PRELUDE_GO = '// ... runtime prelude omitted in this playground: serve(), coercion, validation, error shapes\n//     (stubs/contracts/go-prelude.go, embedded in the real file)'

type Finding = { level: string; op: string; message: string }
const edit = ref('pristine')
const srv = useServer<{ php: string; schema: string; rust: string; go: string; findings: Finding[]; breaking: boolean }>(() => `/lane/php/widgets/contracts?edit=${edit.value}`)
const offline = srv.offline, server = srv.data
const touched = ref(false)
function pickEdit(id: string) { touched.value = true; edit.value = id; if (offline.value) text.value = presets.find((x) => x.id === id)!.f(DEFAULT) }

const base = readModel(DEFAULT)
const baseDoc = JSON.parse(openApiJson(base))
const gen = computed(() => {
  try {
    const m = readModel(text.value)
    const json = openApiJson(m)
    return { m, json, doc: JSON.parse(json), error: '' }
  } catch (e: any) {
    return { m: null, json: '', doc: null, error: String(e.message || e) }
  }
})
const findings = computed<Finding[]>(() => (!offline.value ? server.value?.findings ?? [] : gen.value.doc ? diff(baseDoc, gen.value.doc) : []))
const report = computed(() => {
  if (offline.value ? !gen.value.doc : !server.value) return ''
  const f = findings.value
  const lines = f.map((x) => `${x.level.toUpperCase().padEnd(8)} ${x.op}: ${x.message}`)
  const b = f.filter((x) => x.level === 'breaking').length
  return `$ php artisan laneshift:contracts:diff --git=main\n${lines.join('\n')}${lines.length ? '\n' : ''}${b ? `${b} breaking change(s)  (exit code 1)` : 'No breaking changes  (exit code 0)'}\n`
})
const breaking = computed(() => (!offline.value ? !!server.value?.breaking : isBreaking(findings.value)))
const wait = '// waiting for the PHP lane…', fix = '// fix the description on the left'
const code = computed(() => offline.value
  ? { schema: gen.value.json || fix, rust: gen.value.m ? rust(gen.value.m, { prelude: PRELUDE_RS }) : fix, go: gen.value.m ? go(gen.value.m, { prelude: PRELUDE_GO }) : fix }
  : { schema: server.value?.schema ?? wait, rust: server.value?.rust ?? wait, go: server.value?.go ?? wait })
const tabs = computed(() => [
  { id: 'schema', label: 'OpenAPI 3.1 / JSON Schema', code: code.value.schema },
  { id: 'rust', label: 'Rust', lane: 'rust', code: code.value.rust },
  { id: 'go', label: 'Go', lane: 'go', code: code.value.go },
  { id: 'diff', label: breaking.value ? 'breaking changes !' : 'breaking changes', code: report.value || (offline.value ? fix : wait) },
])
const reset = () => { touched.value = false; text.value = DEFAULT; edit.value = 'pristine'; tab.value = 'schema'; preset.value = '' }
const tip = computed(() => {
  if (!touched.value) return ''
  if (offline.value && gen.value.error) return `The description has an error, so nothing was generated: ${gen.value.error}`
  if (!offline.value && srv.error.value) return `The request failed: ${srv.error.value}`
  if (!offline.value && !server.value) return ''
  const f = findings.value, b = f.filter((x) => x.level === 'breaking')
  const made = 'Generated a JSON Schema plus Rust and Go code from your description.'
  if (b.length) return `${made} It breaks clients in ${b.length} way${b.length > 1 ? 's' : ''}, for example: ${b[0].message}`
  return `${made} ` + (f.length ? `Compared with the saved version there ${f.length > 1 ? 'are ' + f.length + ' changes' : 'is 1 change'}, none of which break a client.` : 'It is identical to the saved version, so nothing changed.')
})
const ann = computed(() => (offline.value && gen.value.error ? 'the description has errors' : breaking.value ? 'breaking change detected' : 'generated'))
</script>

<template>
  <WidgetFrame title="Change an endpoint, see what it breaks" goal="Pick an edit, or change the PHP description yourself. The widget writes the Rust and Go code for it and tells you whether existing clients would break."  :live="srv.st.value" :announce="ann" @reset="reset">
    <Presets v-model="preset" :items="presets" label="edit" @pick="(p: any) => pickEdit(p.id)" />
    <div class="wg-two">
      <div style="min-width:0">
        <template v-if="offline">
          <label class="wg-label" for="cg-src">description (PHP, attributes + typed classes)</label>
          <CodeEdit id="cg-src" v-model="text" lang="php" rows="34" @input="touched = true" />
          <p v-if="gen.error" class="wg-bad wg-hint" style="white-space:pre-wrap">{{ gen.error }}</p>
        </template>
        <template v-else>
          <span class="wg-label">app/Contracts/Billing/FindInvoice.php, with the picked edit</span>
          <Hl block class="wg-log" lang="php" :text="server?.php ?? wait" />
          <p v-if="srv.error.value" class="wg-bad wg-hint">{{ srv.error.value }}</p>
        </template>
        <p v-if="breaking" class="wg-bad wg-hint">Breaking against the committed schema: see the last tab. CI would fail here.</p>
        <p v-else-if="offline ? !gen.error : server" class="wg-hint">Compared with the committed schema: nothing that breaks a client.</p>
      </div>
      <div style="min-width:0;overflow-x:auto"><CodeOut v-model="tab" :tabs="tabs" copy-label="copy output" /></div>
    </div>
    <Takeaway :text="tip" />
  </WidgetFrame>
</template>
