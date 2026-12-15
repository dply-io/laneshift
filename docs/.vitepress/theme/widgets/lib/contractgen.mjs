// Feature 31 in the browser: a line-for-line port of src/Contracts/{Reader,Rules,OpenApi,Differ}.php and
// src/Contracts/Emit/{Rust,Go}.php. The PHP side reflects real classes; this reads the same PHP source text
// (a subset: attributes, classes with typed public properties, backed enums). scripts/contracts-golden.mjs proves
// the output is byte-identical to what `laneshift:contracts:generate` committed for the demo billing contracts.

// ---------- PHP source subset -> classes ----------
const short = (n) => String(n).replace(/^.*\\/, '')
const ucfirst = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s)

function skipWs(s, i) {
  for (;;) {
    while (i < s.length && /\s/.test(s[i])) i++
    if (s.startsWith('//', i) || (s[i] === '#' && s[i + 1] !== '[')) { while (i < s.length && s[i] !== '\n') i++ }
    else if (s.startsWith('/*', i)) { const e = s.indexOf('*/', i + 2); i = e < 0 ? s.length : e + 2 }
    else return i
  }
}
function skipString(s, i) { const q = s[i]; i++; while (i < s.length && s[i] !== q) i += s[i] === '\\' ? 2 : 1; return i + 1 }
// index just past the bracket that closes the one at s[i]
function balanced(s, i) {
  const open = s[i], close = { '(': ')', '[': ']', '{': '}' }[open]; let d = 0
  for (; i < s.length; i++) {
    const c = s[i]
    if (c === "'" || c === '"') { i = skipString(s, i) - 1; continue }
    if (c === open) d++
    else if (c === close && --d === 0) return i + 1
  }
  throw new Error('unbalanced ' + open)
}
function splitTop(s, sep = ',') {
  const out = []; let d = 0, cur = ''
  for (let i = 0; i < s.length; i++) {
    const c = s[i]
    if (c === "'" || c === '"') { const e = skipString(s, i); cur += s.slice(i, e); i = e - 1; continue }
    if ('([{'.includes(c)) d++
    else if (')]}'.includes(c)) d--
    if (c === sep && d === 0) { out.push(cur); cur = '' } else cur += c
  }
  if (cur.trim() !== '') out.push(cur)
  return out.map((x) => x.trim()).filter((x) => x !== '')
}
function value(raw) {
  const v = raw.trim()
  if (/^'/.test(v)) return v.slice(1, -1).replace(/\\(['\\])/g, '$1')
  if (/^"/.test(v)) return v.slice(1, -1).replace(/\\(["\\])/g, '$1')
  if (/^-?\d+$/.test(v)) return parseInt(v, 10)
  if (/^-?\d*\.\d+$/.test(v)) return parseFloat(v)
  if (/^true$/i.test(v)) return true
  if (/^false$/i.test(v)) return false
  if (/^null$/i.test(v)) return null
  let m
  if ((m = v.match(/^([\w\\]+)::class$/))) return { cls: short(m[1]) }
  if ((m = v.match(/^([\w\\]+)::(\w+)$/))) return { konst: [short(m[1]), m[2]] }
  if (v[0] === '[') {
    const parts = splitTop(v.slice(1, -1)), keyed = parts.some((p) => /=>/.test(p) && splitTop(p, '=')[0] !== undefined && /^('[^']*'|"[^"]*"|\w+)\s*=>/.test(p))
    if (!keyed) return parts.map(value)
    const o = {}
    for (const p of parts) { const k = p.match(/^('[^']*'|"[^"]*"|\w+)\s*=>\s*([\s\S]*)$/); o[value(k[1])] = value(k[2]) }
    return o
  }
  return v
}
const ARGS = {
  Contract: ['id', 'method', 'path', 'response', 'request', 'name', 'status', 'sideEffects', 'shadowSafe', 'timeoutMs', 'lane', 'shadow', 'canary', 'cache', 'rateLimit'],
  Field: ['rules', 'in', 'items', 'example'], MapError: ['exception', 'status', 'code', 'message'], Doc: ['text'], Handles: ['id'],
}
function attrGroup(inner) {
  return splitTop(inner).map((a) => {
    const m = a.match(/^([\w\\]+)\s*(?:\(([\s\S]*)\))?$/), name = short(m[1]), args = {}
    splitTop(m[2] ?? '').forEach((p, i) => {
      const n = p.match(/^(\w+)\s*:(?!:)\s*([\s\S]*)$/)
      if (n) args[n[1]] = value(n[2])
      else args[(ARGS[name] || [])[i] ?? i] = value(p)
    })
    return { name, args }
  })
}
// attributes + the statement that follows, for class bodies and the file top level
function members(s, topLevel) {
  const out = []; let i = 0, attrs = []
  while ((i = skipWs(s, i)) < s.length) {
    if (s.startsWith('#[', i)) { const e = balanced(s, i + 1); attrs.push(...attrGroup(s.slice(i + 2, e - 1))); i = e; continue }
    let j = i, d = 0
    for (; j < s.length; j++) {
      const c = s[j]
      if (c === "'" || c === '"') { j = skipString(s, j) - 1; continue }
      if ('([' .includes(c)) d++
      else if (')]'.includes(c)) d--
      else if (d === 0 && (c === ';' || c === '{')) break
    }
    const head = s.slice(i, j).trim()
    let body = null
    if (s[j] === '{') { const e = balanced(s, j); body = s.slice(j + 1, e - 1); j = e } else j++
    out.push({ head, body, attrs })
    attrs = []; i = j
  }
  return out
}
export function parsePhp(src) {
  const classes = {}
  for (const st of members(src.replace(/^<\?php/, ''), true)) {
    const m = st.head.match(/^(?:(?:final|abstract|readonly)\s+)*(class|enum)\s+(\w+)(?:\s*:\s*(\w+))?/)
    if (!m || st.body === null) continue
    const c = { kind: m[1], name: m[2], backing: m[3], attrs: st.attrs, props: [], cases: [] }
    for (const mem of members(st.body)) {
      let p
      if (c.kind === 'enum' && (p = mem.head.match(/^case\s+(\w+)\s*=\s*([\s\S]+)$/))) c.cases.push({ name: p[1], value: value(p[2]) })
      else if ((p = mem.head.match(/^public\s+(?:readonly\s+)?(\??)([\w\\]+)\s+\$(\w+)\s*(?:=\s*([\s\S]+))?$/)) && mem.body === null) {
        c.props.push({ name: p[3], type: short(p[2]), nullable: p[1] === '?', attrs: mem.attrs, hasDefault: p[4] !== undefined, def: p[4] !== undefined ? value(p[4]) : null })
      }
    }
    classes[c.name] = c
  }
  return classes
}

// ---------- Reader.php + Rules.php ----------
const STATUS = { 400: 'Bad Request', 401: 'Unauthorized', 402: 'Payment Required', 403: 'Forbidden', 404: 'Not Found', 405: 'Method Not Allowed', 406: 'Not Acceptable', 408: 'Request Timeout', 409: 'Conflict', 410: 'Gone', 412: 'Precondition Failed', 413: 'Content Too Large', 415: 'Unsupported Media Type', 418: "I'm a teapot", 423: 'Locked', 429: 'Too Many Requests', 500: 'Internal Server Error', 501: 'Not Implemented', 502: 'Bad Gateway', 503: 'Service Unavailable', 504: 'Gateway Timeout' }
export const pascal = (s) => s.replace(/[_-]/g, ' ').split(' ').map(ucfirst).join('')
const PRESENCE = ['required', 'nullable', 'sometimes']
const TYPES = ['string', 'integer', 'numeric', 'boolean', 'array', 'email', 'url', 'uuid', 'alpha', 'alpha_num', 'alpha_dash', 'date', 'in', 'digits', 'size']
const typeRules = (t) => ({ int: ['integer'], float: ['numeric'], string: ['string'], bool: ['boolean'], list: ['array'], dto: ['array'], enum: [] })[t.k]

function ownRules(f, explicit) {
  const parts = explicit == null || explicit === '' ? [] : explicit.split('|')
  const names = parts.map((p) => p.split(':')[0])
  const presence = f.in === 'path' || f.required ? 'required' : f.nullable ? 'nullable' : 'sometimes'
  let out = names.some((n) => PRESENCE.includes(n)) ? [] : [presence]
  if (!names.some((n) => TYPES.includes(n))) out = out.concat(typeRules(f.type))
  return out.concat(parts).join('|')
}
function flatten(model, dto, prefix = '', optionalParent = false, depth = 0) {
  const out = {}
  for (const f of model.dtos[dto]?.fields ?? []) {
    const path = prefix + f.name
    let own = f.rules ?? ownRules({ ...f, in: f.in ?? 'body' }, null)
    if (optionalParent) own = own.replace(/^required\b/, 'sometimes')
    const t = f.type
    if (t.k === 'enum') {
      const e = model.enums[t.ref]
      if (e && !/(^|\|)in:/.test(own)) own += (e.backing === 'int' ? '|integer' : '|string') + '|in:' + e.cases.map((c) => c.value).join(',')
    }
    out[path] = own
    const opt = optionalParent || !f.required
    if (t.k === 'dto' && depth < 6) Object.assign(out, flatten(model, t.ref, path + '.', opt, depth + 1))
    else if (t.k === 'list') {
      const i = t.items
      if (i.k === 'dto' && depth < 6) Object.assign(out, flatten(model, i.ref, path + '.*.', opt, depth + 1))
      else if (i.k === 'enum' && model.enums[i.ref]) { const e = model.enums[i.ref]; out[path + '.*'] = (e.backing === 'int' ? 'integer' : 'string') + '|in:' + e.cases.map((c) => c.value).join(',') }
      else if (i.k !== 'dto') out[path + '.*'] = typeRules(i).join('|')
    }
  }
  return out
}

const attr = (list, name) => list.filter((a) => a.name === name)
const docOf = (list) => attr(list, 'Doc')[0]?.args.text ?? null

export function readModel(src) {
  const classes = typeof src === 'string' ? parsePhp(src) : src
  const model = { operations: {}, dtos: {}, enums: {} }, problems = [], names = {}, side = {}
  const SCALARS = ['int', 'float', 'string', 'bool']
  const claim = (alias, cls) => { if (names[alias] && names[alias] !== cls) problems.push(`type name ${alias} is used by both ${names[alias]} and ${cls}; generated code needs unique short names`); names[alias] = cls }
  function type(n, items, ctx, input) {
    if (SCALARS.includes(n)) return { k: n }
    if (n === 'array') {
      if (items == null) { problems.push(`${ctx}: array needs #[Field(items: ...)]`); return { k: 'list', items: { k: 'string' } } }
      return { k: 'list', items: type(typeof items === 'object' ? items.cls : items, null, ctx, input) }
    }
    const c = classes[n]
    if (c?.kind === 'enum') {
      if (!c.backing) { problems.push(`${ctx}: enum ${n} must be backed`); return { k: 'string' } }
      claim(n, n)
      model.enums[n] ??= { doc: docOf(c.attrs), class: n, backing: c.backing, cases: c.cases.map((x) => ({ name: x.name, value: x.value })) }
      return { k: 'enum', ref: n }
    }
    if (c) { dto(n, n, input, false, null, [], ctx); return { k: 'dto', ref: n } }
    problems.push(`${ctx}: unsupported type ${n}`); return { k: 'string' }
  }
  function dto(cls, alias, input, top, method, pathParams, ctx) {
    if (side[alias] !== undefined && side[alias] !== input) problems.push(`${ctx}: ${alias} is used both in a request and in a response; give each side its own class`)
    side[alias] = input
    if (model.dtos[alias]) return
    const c = classes[cls]
    if (!c) { problems.push(`${ctx}: class ${cls} not found`); return }
    claim(alias, cls)
    const d = (model.dtos[alias] = { doc: docOf(c.attrs), class: cls, fields: [] })
    for (const p of c.props) d.fields.push(field(p, input, top, method, pathParams, `${ctx} / ${cls}::$${p.name}`))
  }
  function field(p, input, top, method, pathParams, ctx) {
    const f = attr(p.attrs, 'Field')[0]?.args ?? null
    const nullable = p.nullable || attr(p.attrs, 'Nullable').length > 0
    const t = type(p.type, f?.items, ctx, input)
    let dv = p.def
    if (dv && dv.konst) dv = classes[dv.konst[0]]?.cases.find((c) => c.name === dv.konst[1])?.value ?? null
    const has = p.hasDefault, name = p.name
    let inn = null
    if (input && top) {
      inn = f?.in ?? (pathParams.includes(name) ? 'path' : ['GET', 'DELETE'].includes(method) ? 'query' : 'body')
      if (!['path', 'query', 'body'].includes(inn)) problems.push(`${ctx}: in must be path|query|body`)
      if (pathParams.includes(name) && inn !== 'path') problems.push(`${ctx}: path parameter must be in: 'path'`)
      if (inn !== 'body' && ['list', 'dto'].includes(t.k)) problems.push(`${ctx}: lists and nested objects can only travel in the JSON body`)
      if (inn === 'path' && (nullable || has)) problems.push(`${ctx}: a path parameter cannot be nullable or have a default`)
    }
    if (input && has && ['dto', 'list'].includes(t.k)) problems.push(`${ctx}: defaults are only supported on scalar and enum fields`)
    if (input && !top && has) problems.push(`${ctx}: defaults are only supported on the request's own fields`)
    const out = { name, type: t, nullable, required: input ? !nullable && !has : true, in: inn, default: has ? { value: dv } : null, doc: docOf(p.attrs), example: f?.example ?? null, rules: null }
    if (input) out.rules = ownRules({ ...out, in: inn ?? 'body' }, f?.rules)
    else if (f?.rules != null) problems.push(`${ctx}: rules only apply to request fields`)
    return out
  }
  for (const c of Object.values(classes)) {
    const ca = attr(c.attrs, 'Contract')[0]
    if (!ca) continue
    const k = ca.args, id = k.id, p = `contract '${id}'`
    if (model.operations[id]) { problems.push(`${p} declared twice`); continue }
    if (!/^[a-z][a-z0-9]*(\.[a-z][a-z0-9_]*){2,}$/.test(id)) problems.push(`${p}: id must look like domain.noun.verb`)
    const sideEffects = k.sideEffects ?? 'none', method = String(k.method).toUpperCase()
    if (!['none', 'idempotent', 'writes'].includes(sideEffects)) problems.push(`${p}: sideEffects must be none|idempotent|writes`)
    if (!['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(method)) problems.push(`${p}: method must be GET|POST|PUT|PATCH|DELETE`)
    if (k.shadow && (!k.shadowSafe || sideEffects === 'writes' || method !== 'GET')) problems.push(`${p}: shadow needs shadowSafe: true, sideEffects other than writes, and a GET`)
    const parts = id.split('.'), name = k.name ?? pascal(parts[parts.length - 1]) + pascal(parts[parts.length - 2])
    const reqCls = k.request?.cls ?? c.name, request = name + 'Request', response = name + 'Response'
    const pathParams = [...k.path.matchAll(/\{(\w+)\}/g)].map((m) => m[1])
    dto(reqCls, request, true, true, method, pathParams, p)
    dto(k.response.cls, response, false, true, null, [], p)
    for (const pp of pathParams) if (!(model.dtos[request]?.fields ?? []).some((f) => f.name === pp)) problems.push(`${p}: path parameter ${pp} has no property on ${reqCls}`)
    const errors = attr(classes[reqCls]?.attrs ?? [], 'MapError').map((a) => {
      const e = a.args
      if (e.status < 400 || e.status === 422 || e.status > 599) problems.push(`${p}: MapError status ${e.status} (use 4xx/5xx other than 422, which is validation)`)
      return { exception: e.exception?.cls ?? e.exception, status: e.status, code: e.code, message: e.message ?? STATUS[e.status] ?? 'Error' }
    })
    model.operations[id] = { id, name, method, path: k.path, status: k.status ?? 200, sideEffects, shadowSafe: k.shadowSafe ?? false, timeoutMs: k.timeoutMs ?? null,
      doc: docOf(c.attrs) ?? docOf(classes[reqCls]?.attrs ?? []), request, response, pathParams, errors, rules: flatten(model, request) }
  }
  if (problems.length) throw new Error('Invalid contracts:\n - ' + problems.join('\n - '))
  const sorted = (o) => Object.fromEntries(Object.keys(o).sort((a, b) => (a < b ? -1 : a > b ? 1 : 0)).map((k) => [k, o[k]]))
  model.operations = sorted(model.operations); model.dtos = sorted(model.dtos); model.enums = sorted(model.enums)
  return model
}

// ---------- OpenApi.php ----------
const compact = (o) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== null && v !== undefined))
const ref = (n) => ({ $ref: '#/components/schemas/' + n })
function oaType(t, nullable) {
  const sc = { int: 'integer', float: 'number', string: 'string', bool: 'boolean' }
  if (sc[t.k]) return { type: nullable ? [sc[t.k], 'null'] : sc[t.k] }
  if (t.k === 'list') return { type: nullable ? ['array', 'null'] : 'array', items: oaType(t.items, false) }
  return nullable ? { oneOf: [ref(t.ref), { type: 'null' }] } : ref(t.ref)
}
const oaField = (f, withIn) => ({ ...oaType(f.type, f.nullable), ...compact({ description: f.doc, 'x-laneshift-rules': f.rules, 'x-laneshift-in': withIn ? f.in : null, example: f.example, default: f.default?.value ?? null }) })

export function openApi(model) {
  const paths = {}
  for (const op of Object.values(model.operations)) {
    const req = model.dtos[op.request], params = [], body = { type: 'object', properties: {}, required: [] }
    for (const f of req.fields) {
      if (f.in === 'body') { body.properties[f.name] = oaField(f, false); if (f.required) body.required.push(f.name) }
      else params.push({ name: f.name, in: f.in, required: f.in === 'path' || f.required, schema: oaType(f.type, f.nullable), ...(f.doc ? { description: f.doc } : {}) })
    }
    const o = { operationId: op.id, summary: op.doc ?? op.name }
    o['x-laneshift'] = compact({ name: op.name, sideEffects: op.sideEffects, shadowSafe: op.shadowSafe, timeoutMs: op.timeoutMs, status: op.status })
    if (params.length) o.parameters = params
    if (Object.keys(body.properties).length) {
      const required = body.required.length > 0
      o.requestBody = { required, content: { 'application/json': { schema: compact({ type: 'object', properties: body.properties, required: required ? body.required : null }) } } }
    }
    const responses = new Map() // a Map: JS objects reorder integer-like keys, PHP keeps insertion order
    responses.set(String(op.status), { description: 'OK', content: { 'application/json': { schema: ref(op.response) } } })
    if (req.fields.length) responses.set('422', { description: 'Validation failed', content: { 'application/json': { schema: ref('ValidationError') } } })
    const byStatus = {}
    for (const e of op.errors) (byStatus[e.status] ??= []).push(compact({ code: e.code, message: e.message }))
    for (const status of Object.keys(byStatus).map(Number).sort((a, b) => a - b)) {
      const codes = byStatus[status]
      responses.set(String(status), { description: codes.map((c) => c.code).join('; '), content: { 'application/json': { schema: ref('ErrorResponse') } }, 'x-laneshift-errors': codes })
    }
    o.responses = responses
    ;(paths[op.path] ??= {})[op.method.toLowerCase()] = o
  }
  const schemas = {
    ErrorResponse: { type: 'object', required: ['message', 'code'], properties: { message: { type: 'string' }, code: { type: 'string' } } },
    ValidationError: { type: 'object', required: ['message', 'errors'], properties: { message: { type: 'string' }, errors: { type: 'object', additionalProperties: { type: 'array', items: { type: 'string' } } } } },
  }
  for (const [name, d] of Object.entries(model.dtos)) {
    const props = {}, required = []
    for (const f of d.fields) { props[f.name] = oaField(f, true); if (f.required) required.push(f.name) }
    schemas[name] = compact({ type: 'object', description: d.doc, properties: props, required: required.length ? required : null })
  }
  for (const [name, e] of Object.entries(model.enums)) {
    schemas[name] = compact({ type: e.backing === 'int' ? 'integer' : 'string', description: e.doc, enum: e.cases.map((c) => c.value), 'x-enum-varnames': e.cases.map((c) => c.name) })
  }
  const sortKeys = (o) => Object.fromEntries(Object.keys(o).sort((a, b) => (a < b ? -1 : a > b ? 1 : 0)).map((k) => [k, o[k]]))
  return { openapi: '3.1.0', info: { title: 'laneshift contracts', version: '1' }, paths: sortKeys(paths), components: { schemas: sortKeys(schemas) } }
}
// PHP's JSON_PRETTY_PRINT | UNESCAPED_SLASHES | UNESCAPED_UNICODE (4 spaces, `[]`/`{}` when empty)
export function phpJson(v, ind = '') {
  if (v === null || v === undefined) return 'null'
  if (typeof v !== 'object') return JSON.stringify(v)
  const next = ind + '    '
  if (Array.isArray(v)) return v.length ? '[\n' + v.map((x) => next + phpJson(x, next)).join(',\n') + '\n' + ind + ']' : '[]'
  const entries = v instanceof Map ? [...v.entries()] : Object.entries(v)
  return entries.length ? '{\n' + entries.map(([k, x]) => next + JSON.stringify(k) + ': ' + phpJson(x, next)).join(',\n') + '\n' + ind + '}' : '{}'
}
export const openApiJson = (model) => phpJson(openApi(model)) + '\n'

// ---------- Emit/Rust.php ----------
const RUST_KW = ['type', 'match', 'move', 'ref', 'self', 'use', 'mod', 'fn', 'let', 'loop', 'impl', 'trait', 'struct', 'enum', 'in', 'as', 'where', 'box', 'dyn', 'async', 'await', 'static', 'const', 'crate', 'super', 'pub', 'mut', 'return', 'if', 'else', 'for', 'while', 'true', 'false', 'unsafe', 'extern', 'yield', 'try', 'final', 'abstract', 'override', 'macro']
const lit = (s) => JSON.stringify(String(s))
const rpascal = (s) => s.replace(/[^A-Za-z0-9]+/g, ' ').split(' ').map(ucfirst).join('')
const rdoc = (t, ind = '') => (t == null ? '' : ind + '/// ' + t.replace(/\n/g, '\n' + ind + '/// ') + '\n')
const rtype = (t, nullable) => {
  const r = { int: 'i64', float: 'f64', string: 'String', bool: 'bool' }[t.k] ?? (t.k === 'list' ? 'Vec<' + rtype(t.items, false) + '>' : t.ref)
  return nullable ? `Option<${r}>` : r
}
const snake = (s) => s.replace(/(?<!^)[A-Z]/g, '_$&').toLowerCase()

function rustEnum(name, e) {
  let s = rdoc(e.doc) + `#[derive(Debug, Clone, Copy, PartialEq, Eq)]\npub enum ${name} {\n`
  for (const c of e.cases) s += `    ${rpascal(c.name)},\n`
  s += '}\n'
  let ser = '', de = ''
  const str = e.backing === 'string'
  for (const c of e.cases) {
    const v = str ? lit(c.value) : String(c.value)
    ser += `            ${name}::${rpascal(c.name)} => ${str ? v : '&' + v},\n`
    de += `            ${v} => ${name}::${rpascal(c.name)},\n`
  }
  const get = str ? 'String::deserialize(d)?' : 'i64::deserialize(d)?', unit = str ? 'serializer.serialize_str(s)' : 'serializer.serialize_i64(*s)', ty = str ? 'str' : 'i64'
  return s + `\nimpl Serialize for ${name} {\n    fn serialize<S: serde::Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {\n`
    + `        let s: &${ty} = match self {\n${ser}        };\n        ${unit}\n    }\n}\n`
    + `\nimpl<'de> Deserialize<'de> for ${name} {\n    fn deserialize<D: serde::Deserializer<'de>>(d: D) -> Result<Self, D::Error> {\n`
    + `        Ok(match ${get}.${str ? 'as_str()' : 'to_owned()'} {\n${de}`
    + `            other => return Err(serde::de::Error::custom(format!("invalid ${name}: {other}"))),\n        })\n    }\n}\n`
}
function rustDto(name, d) {
  let s = rdoc(d.doc) + `#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]\npub struct ${name} {\n`
  for (const f of d.fields) s += rdoc(f.doc, '    ') + `    pub ${RUST_KW.includes(f.name) ? 'r#' + f.name : f.name}: ${rtype(f.type, f.nullable)},\n`
  return s + '}\n'
}
function rustOp(op, model) {
  const n = op.name, sn = snake(n), req = op.request, res = op.response, upper = sn.toUpperCase(), m = op.method.toLowerCase()
  const kind = (t) => ({ int: 'int', float: 'float', bool: 'bool' })[t.k] ?? (t.k === 'enum' && model.enums[t.ref].backing === 'int' ? 'int' : 'string')
  const loc = { path: 0, query: 1, body: 2 }
  let s = `// --- ${op.id}: ${op.method} ${op.path}\n\n`
  s += `static ${upper}_SPEC: Spec = Spec {\n    id: ${lit(op.id)},\n    status: ${op.status},\n    fields: &[\n`
  let defaults = ''
  for (const f of model.dtos[req].fields) {
    s += `        Field { name: ${lit(f.name)}, loc: ${loc[f.in]}, kind: ${lit(kind(f.type))} },\n`
    if (f.default !== null) defaults += `        (${lit(f.name)}, ${lit(JSON.stringify(f.default.value))}),\n`
  }
  s += '    ],\n    rules: &[\n'
  for (const [field, rule] of Object.entries(op.rules)) s += `        (${lit(field)}, ${lit(rule)}),\n`
  s += `    ],\n    defaults: &[\n${defaults}    ],\n};\n\n`
  let variants = '', arms = ''
  for (const e of op.errors) {
    const v = rpascal(e.code)
    variants += `    ${v},\n`
    arms += `            ${n}Error::${v} => Failure::Mapped { status: ${e.status}, code: ${lit(e.code)}, message: ${lit(e.message)} },\n`
  }
  s += `/// Everything \`${n}::handle\` may fail with. Mapped variants answer \`{"message","code"}\` with their status.\n#[derive(Debug)]\npub enum ${n}Error {\n${variants}    Validation(ValidationErrors),\n    Internal(String),\n}\n\n`
    + `impl ${n}Error {\n    fn into_failure(self) -> Failure {\n        match self {\n${arms}`
    + `            ${n}Error::Validation(e) => Failure::Validation(e),\n            ${n}Error::Internal(e) => Failure::Internal(e),\n        }\n    }\n}\n\n`
  return s + rdoc(op.doc) + `pub trait ${n}: Send + Sync + 'static {
    fn handle(&self, req: ${req}) -> impl Future<Output = Result<${res}, ${n}Error>> + Send;
}

/// Mounts \`${op.method} ${op.path}\` (${op.id}) on an axum router.
pub fn register_${sn}<S, H>(router: Router<S>, h: Arc<H>) -> Router<S>
where
    S: Clone + Send + Sync + 'static,
    H: ${n},
{
    router.route(
        "${op.path}",
        ${m}(move |path: RawPathParams, Query(query): Query<Vec<(String, String)>>, body: Bytes| {
            let h = h.clone();
            async move { serve(&${upper}_SPEC, path, query, body, |req| async move { h.handle(req).await.map_err(${n}Error::into_failure) }).await }
        }),
    )
}
`
}
/** @param prelude the runtime (stubs/contracts/rust-prelude.rs); the widget passes a one-line stand-in */
export function rust(model, { prelude }) {
  let out = '// @generated by laneshift:contracts:generate. Do not edit; change the #[Contract] classes and regenerate.\n#![allow(dead_code, unused_imports, clippy::all)]\n\n' + prelude.replace(/\s+$/, '') + '\n'
  for (const [n, e] of Object.entries(model.enums)) out += '\n' + rustEnum(n, e)
  for (const [n, d] of Object.entries(model.dtos)) out += '\n' + rustDto(n, d)
  for (const op of Object.values(model.operations)) out += '\n' + rustOp(op, model)
  return out
}

// ---------- Emit/Go.php ----------
const goField = (n) => n.split('_').map((s) => (s === 'id' ? 'ID' : ucfirst(s))).join('')
const goType = (t, nullable) => {
  const b = { int: 'int64', float: 'float64', string: 'string', bool: 'bool' }[t.k] ?? (t.k === 'list' ? '[]' + goType(t.items, false) : t.ref)
  return nullable ? '*' + b : b
}
const goDoc = (name, doc) => (doc ? `// ${name}: ${doc}\n` : `// ${name} is part of the generated contracts.\n`)
function goErrors(model) {
  const out = {}
  for (const op of Object.values(model.operations)) for (const e of op.errors) {
    const v = 'Err' + pascal(e.code.replace(/\./g, '_')), val = { code: e.code, status: e.status, message: e.message }
    if (out[v] && JSON.stringify(out[v]) !== JSON.stringify(val)) throw new Error(`error code ${e.code} is declared twice with a different status or message`)
    out[v] = val
  }
  return Object.fromEntries(Object.keys(out).sort().map((k) => [k, out[k]]))
}
function goOp(model, op) {
  const n = op.name, v = n[0].toLowerCase() + n.slice(1)
  let fields = '', rules = ''
  for (const f of model.dtos[op.request].fields) {
    let kind = { int: 'int', float: 'float', bool: 'bool' }[f.type.k] ?? 'string'
    if (f.type.k === 'enum' && model.enums[f.type.ref]?.backing === 'int') kind = 'int'
    let def = ''
    if (f.default !== null && f.default.value !== null) {
      const x = f.default.value
      def = ', Default: ' + (typeof x === 'boolean' ? String(x) : Number.isInteger(x) ? `int64(${x})` : typeof x === 'number' ? `float64(${JSON.stringify(x)})` : lit(x))
    }
    fields += `\t{Name: ${lit(f.name)}, In: ${lit(f.in)}, Kind: ${lit(kind)}${def}},\n`
  }
  for (const [field, rule] of Object.entries(op.rules)) rules += `\t{Field: ${lit(field)}, Rules: ${lit(rule)}},\n`
  const doc = op.doc ? ': ' + op.doc : '.', timeout = op.timeoutMs ? op.timeoutMs + '*time.Millisecond' : '0'
  return `// ${n} serves ${op.id}${doc}\ntype ${n} interface {\n\tHandle(ctx context.Context, req ${op.request}) (${op.response}, error)\n}\n\n`
    + `var ${v}Fields = []inField{\n${fields}}\n\nvar ${v}Rules = []laneshift.FieldRule{\n${rules}}\n\n`
    + `// Register${n} mounts ${op.method} ${op.path} on mux.\nfunc Register${n}(mux *http.ServeMux, h ${n}) {\n`
    + `\tmux.HandleFunc(${lit(op.method + ' ' + op.path)}, func(w http.ResponseWriter, r *http.Request) {\n`
    + `\t\tserve(w, r, ${v}Fields, ${v}Rules, ${op.status}, ${timeout}, h.Handle)\n\t})\n}\n\n`
}
/** @param prelude the text after `//--prelude--` in stubs/contracts/go-prelude.go */
export function go(model, { prelude, pkg = 'contracts' }) {
  let o = `// Code generated by laneshift:contracts:generate. DO NOT EDIT.\n\npackage ${pkg}\n\n`
  o += 'import (\n\t"context"\n\t"encoding/json"\n\t"errors"\n\t"fmt"\n\t"net/http"\n\t"reflect"\n\t"regexp"\n\t"strconv"\n\t"strings"\n\t"time"\n\n\tlaneshift "github.com/dply-io/laneshift/go"\n)\n\n'
  for (const [name, e] of Object.entries(model.enums)) {
    const w = Math.max(...e.cases.map((c) => (name + c.name).length))
    o += goDoc(name, e.doc) + `type ${name} ${e.backing === 'int' ? 'int64' : 'string'}\n\nconst (\n`
    for (const c of e.cases) o += `\t${(name + c.name).padEnd(w)} ${name} = ${e.backing === 'int' ? c.value : lit(c.value)}\n`
    o += ')\n\n'
  }
  for (const [name, d] of Object.entries(model.dtos)) {
    const rows = d.fields.map((f) => [goField(f.name), goType(f.type, f.nullable), '`json:"' + f.name + '"`'])
    o += goDoc(name, d.doc) + `type ${name} struct {\n`
    if (rows.length) { const w1 = Math.max(...rows.map((r) => r[0].length)), w2 = Math.max(...rows.map((r) => r[1].length)); for (const r of rows) o += `\t${r[0].padEnd(w1)} ${r[1].padEnd(w2)} ${r[2]}\n` }
    o += '}\n\n'
  }
  for (const [v, e] of Object.entries(goErrors(model))) o += `// ${v} is declared by #[MapError] (${e.code}).\nvar ${v} = &ContractError{Status: ${e.status}, Code: ${lit(e.code)}, Message: ${lit(e.message)}}\n\n`
  for (const op of Object.values(model.operations)) o += goOp(model, op)
  return o + prelude.trim() + '\n'
}

// ---------- Differ.php ----------
const F = (level, op, message) => ({ level, op, message })
const base = (s) => String(s).replace(/^.*\//, '')
function desc(s) {
  if (s.oneOf) for (const m of s.oneOf) if (m.$ref) return [base(m.$ref), true]
  if (s.$ref) return [base(s.$ref), false]
  const t = [].concat(s.type ?? 'any'), nul = t.includes('null')
  let b = t.filter((x) => x !== 'null')[0] ?? 'any'
  if (b === 'array') b = 'list<' + desc(s.items ?? {})[0] + '>'
  return [b, nul]
}
const refOf = (s) => s.$ref ? base(s.$ref) : (s.oneOf?.find((m) => m.$ref) ? base(s.oneOf.find((m) => m.$ref).$ref) : s.items?.$ref ? base(s.items.$ref) : null)
function renamed(name, schema, added) {
  const t = desc(schema)[0]
  for (const [n, s] of Object.entries(added)) if (desc(s.schema ?? s)[0] === t) return ` (renamed to ${n}?)`
  return ''
}
function dops(doc) {
  const out = {}
  for (const [path, methods] of Object.entries(doc.paths ?? {})) for (const [method, o] of Object.entries(methods)) {
    let status = null, response = null; const errors = {}
    for (const [code, r] of Object.entries(o.responses ?? {})) {
      const c = parseInt(code, 10)
      if (c >= 200 && c < 300) { status = c; response = base(r.content?.['application/json']?.schema?.$ref ?? '') }
      else if (c !== 422) errors[c] = (r['x-laneshift-errors'] ?? []).map((e) => e.code)
    }
    out[o.operationId] = { method: method.toUpperCase(), path, status, errors, response, request: (o['x-laneshift']?.name ?? '') + 'Request', params: Object.fromEntries((o.parameters ?? []).map((p) => [p.name, p])) }
  }
  return out
}
const without = (a, b) => Object.fromEntries(Object.entries(a).filter(([k]) => !(k in b)))
function diffErrors(id, a, b) {
  const out = []
  for (const [status, codes] of Object.entries(a)) {
    if (!b[status]) { out.push(F('breaking', id, `error status ${status} removed (${codes.join(', ')})`)); continue }
    for (const c of codes.filter((x) => !b[status].includes(x))) out.push(F('breaking', id, `error code ${c} no longer returned with status ${status}`))
  }
  for (const [status, codes] of Object.entries(b)) for (const c of codes.filter((x) => !(a[status] ?? []).includes(x))) out.push(F('info', id, `error ${status} ${c} added`))
  for (const [s1, c1] of Object.entries(a)) for (const [s2, c2] of Object.entries(b)) for (const c of c1.filter((x) => c2.includes(x))) if (s1 !== s2) out.push(F('breaking', id, `error code ${c} status changed ${s1} -> ${s2}`))
  return out
}
function diffParams(id, a, b) {
  const out = []
  for (const [name, p] of Object.entries(a)) {
    if (!b[name]) { out.push(F('breaking', id, `request ${p.in} parameter ${name} removed` + renamed(name, p.schema, without(b, a)))); continue }
    const q = b[name]
    if (p.in !== q.in) out.push(F('breaking', id, `parameter ${name} moved from ${p.in} to ${q.in}`))
    if (desc(p.schema)[0] !== desc(q.schema)[0]) out.push(F('breaking', id, `parameter ${name} type changed ${desc(p.schema)[0]} -> ${desc(q.schema)[0]}`))
    if (!(p.required ?? false) && (q.required ?? false)) out.push(F('breaking', id, `parameter ${name} became required`))
  }
  for (const [name, q] of Object.entries(without(b, a))) if (q.required ?? false) out.push(F('breaking', id, `new required request parameter ${name}`))
  return out
}
function diffSchemas(id, oldDoc, newDoc, a, b, request) {
  const out = [], side = request ? 'request' : 'response', oldS = oldDoc.components?.schemas ?? {}, newS = newDoc.components?.schemas ?? {}, seen = {}
  const walk = (x, y, where) => {
    if (x == null || y == null || seen[x + '>' + y]) return
    seen[x + '>' + y] = true
    const s = oldS[x], t = newS[y]
    if (!s || !t) return
    if (s.enum || t.enum) {
      for (const v of (s.enum ?? []).filter((v) => !(t.enum ?? []).includes(v))) out.push(F(request ? 'breaking' : 'info', id, `${side} enum ${y} lost value ${JSON.stringify(v)}`))
      for (const v of (t.enum ?? []).filter((v) => !(s.enum ?? []).includes(v))) out.push(F(request ? 'info' : 'warning', id, `${side} enum ${y} gained value ${JSON.stringify(v)}${request ? '' : ': clients may not handle it'}`))
      return
    }
    const sp = s.properties ?? {}, tp = t.properties ?? {}, sr = s.required ?? [], tr = t.required ?? []
    for (const [name, p] of Object.entries(sp)) {
      const label = where + name
      if (!tp[name]) { out.push(F('breaking', id, `${side} field ${label} removed` + renamed(name, p, without(tp, sp)))); continue }
      const q = tp[name], [pt, pn] = desc(p), [qt, qn] = desc(q)
      if (pt !== qt) out.push(F('breaking', id, `${side} field ${label} type changed ${pt} -> ${qt}`))
      else {
        if (!pn && qn) out.push(F(request ? 'info' : 'breaking', id, `${side} field ${label} became nullable`))
        else if (pn && !qn) out.push(F(request ? 'warning' : 'info', id, `${side} field ${label} no longer nullable`))
        walk(refOf(p), refOf(q), label + '.')
      }
      if (request && !sr.includes(name) && tr.includes(name)) out.push(F('breaking', id, `request field ${label} became required`))
      if (request && (p['x-laneshift-rules'] ?? null) !== (q['x-laneshift-rules'] ?? null)) out.push(F('warning', id, `request field ${label} rules changed: ${p['x-laneshift-rules'] ?? '-'} -> ${q['x-laneshift-rules'] ?? '-'}`))
    }
    for (const name of Object.keys(without(tp, sp))) out.push(request && tr.includes(name) ? F('breaking', id, `new required request field ${where}${name}`) : F('info', id, `${side} field ${where}${name} added`))
  }
  walk(a, b, '')
  return out
}
/** @param oldDoc @param newDoc parsed openapi.json documents */
export function diff(oldDoc, newDoc) {
  const out = [], o = dops(oldDoc), n = dops(newDoc)
  for (const [id, a] of Object.entries(o)) {
    if (!n[id]) { out.push(F('breaking', id, `operation removed (${a.method} ${a.path})`)); continue }
    const b = n[id]
    if (a.method !== b.method || a.path !== b.path) out.push(F('breaking', id, `route changed ${a.method} ${a.path} -> ${b.method} ${b.path}`))
    if (a.status !== b.status) out.push(F('breaking', id, `success status changed ${a.status} -> ${b.status}`))
    out.push(...diffErrors(id, a.errors, b.errors), ...diffParams(id, a.params, b.params), ...diffSchemas(id, oldDoc, newDoc, a.request, b.request, true), ...diffSchemas(id, oldDoc, newDoc, a.response, b.response, false))
  }
  for (const [id, b] of Object.entries(n)) if (!o[id]) out.push(F('info', id, `operation added (${b.method} ${b.path})`))
  const seen = new Set()
  return out.filter((f) => { const k = JSON.stringify(f); return seen.has(k) ? false : (seen.add(k), true) })
}
export const isBreaking = (findings) => findings.some((f) => f.level === 'breaking')
