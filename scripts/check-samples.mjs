// Do the code samples in the docs still hold up?   node scripts/check-samples.mjs   (needs node, php, go, cargo)
//   php        php -l; route maps also go through Laneshift\RouteMap::validate()
//   rust, go   compiled against crates/laneshift and go/ (the contracts samples against the demo's generated code)
//   bash       bash -n
//   json       parsed
//   everywhere `artisan <command> --option` names and dotted `laneshift.*` config keys exist
// A sample that cannot stand alone is marked on the line above its fence:  <!-- not-checked: why -->
// Fragments may use the variables declared in scripts/samples/ (ls, headers, cfg, mux ...).
import fs from 'node:fs'; import path from 'node:path'; import { spawnSync, execFileSync } from 'node:child_process'

const root = path.resolve(import.meta.dirname, '..'), harness = `${root}/scripts/samples`, work = `${root}/docs/.samples`
const read = (f) => fs.readFileSync(f, 'utf8')
const write = (f, s) => { fs.mkdirSync(path.dirname(f), { recursive: true }); if (!fs.existsSync(f) || read(f) !== s) fs.writeFileSync(f, s) }
const internal = /ANY-TO-ANY|ROADMAP-IDEAS|VERIFICATION|plans\//
const files = ['README.md', ...fs.readdirSync(`${root}/docs`, { recursive: true }).map((f) => `docs/${f}`)
  .filter((f) => f.endsWith('.md') && !/node_modules|\/\./.test(f) && !internal.test(f))].sort()

// ---- fences ----
const blocks = []
for (const file of files) {
  const lines = read(`${root}/${file}`).split('\n')
  for (let i = 0; i < lines.length; i++) {
    const m = lines[i].match(/^(\s*)(`{3,}|~{3,})\s*([\w-]*)/)
    if (!m) continue
    let j = i + 1
    while (j < lines.length && !lines[j].trim().startsWith(m[2])) j++
    const code = lines.slice(i + 1, j).map((l) => (l.startsWith(m[1]) ? l.slice(m[1].length) : l)).join('\n')
    const mark = (lines[i - 1] ?? '').match(/<!--\s*not-checked:\s*(.*?)\s*-->/)
    blocks.push({ file, line: i + 2, lang: m[3], code, skip: mark?.[1] })
    i = j
  }
}

const failures = [], fail = (b, msg) => failures.push(`${b.file}:${b.line} [${b.lang}] ${msg}`)
const LANGS = { php: 'php', rust: 'rust', go: 'go', bash: 'shell', sh: 'shell', json: 'json', jsonl: 'json' }
const count = {}, tally = (lang, what) => { count[lang] ??= { checked: 0, marked: 0, comments: 0 }; count[lang][what]++ }
const todo = { php: [], rust: [], go: [], shell: [], json: [] }
let other = 0
for (const b of blocks) {
  const lang = LANGS[b.lang]
  if (!lang) { other++; continue }
  if (b.skip) { tally(lang, 'marked'); continue }
  if ((lang === 'rust' || lang === 'go') && !b.code.replace(/^\s*\/\/.*$/gm, '').trim()) { tally(lang, 'comments'); continue }
  tally(lang, 'checked'); todo[lang].push(b)
}

// ---- shell, json ----
for (const b of todo.shell) {
  const r = spawnSync('bash', ['-n'], { input: b.code, encoding: 'utf8' })
  if (r.status) fail(b, r.stderr.trim())
}
for (const b of todo.json) {
  try { b.lang === 'jsonl' ? b.code.split('\n').filter(Boolean).forEach((l) => JSON.parse(l)) : JSON.parse(b.code) } catch (e) { fail(b, e.message) }
}

// ---- artisan commands and config keys, in code and prose ----
// ponytail: framework and package commands are a hand list; add to it when the docs name a new one
const framework = ['about', 'config:cache', 'config:clear', 'db:seed', 'down', 'up', 'install:api', 'install:broadcasting', 'key:generate', 'make:controller', 'make:event', 'make:middleware', 'make:model',
  'migrate', 'optimize', 'list', 'queue:failed', 'queue:restart', 'queue:retry', 'queue:work', 'reverb:start', 'route:list', 'serve', 'storage:link', 'test', 'tinker', 'vendor:publish', 'schedule:work']
const commands = new Map(fs.readdirSync(`${root}/src/Commands`).flatMap((f) => {
  const sig = read(`${root}/src/Commands/${f}`).match(/\$signature = '((?:\\.|[^'\\])*)'/s)?.[1]
  return sig ? [[sig.split(/\s/)[0], new Set([...sig.matchAll(/\{--(?:\w\|)?([\w-]+)/g)].map((m) => m[1]))]] : []
}))
const redisKeys = /^laneshift:(feature|feature-index|rcache|rctag|features|features:mods|features:calls)$/ // the last three are the marker comments in lane code
const config = JSON.parse(execFileSync('php', [`${harness}/config.php`, root], { encoding: 'utf8' }))
const hasKey = (key) => key.split('.').reduce((o, k) => (o && typeof o === 'object' && k in o ? o[k] : undefined), config) !== undefined
for (const file of files) {
  read(`${root}/${file}`).split('\n').forEach((text, i) => {
    const at = { file, line: i + 1, lang: 'text' }
    // an artisan call, with the options that follow it up to the end of the code span or command
    for (const m of text.matchAll(/\bartisan[ \t]+([a-z][\w:-]*)([^`#;&|\n]*)/g)) {
      const [, name, rest] = m
      if (framework.includes(name)) continue
      if (name.endsWith(':')) continue // `laneshift:<command>`
      if (!commands.has(name)) { if (name.includes(':') || text.includes(`php artisan ${name}`)) fail(at, `no artisan command ${name}`); continue }
      for (const o of rest.matchAll(/(?<=\s)--([\w-]+)/g)) if (!commands.get(name).has(o[1])) fail(at, `${name} has no --${o[1]} option`)
    }
    // a bare `laneshift:name` is a command unless it is one of the Redis keys
    for (const m of text.matchAll(/(?<![\w./-])laneshift:[a-z][a-z:-]*[a-z](?![\w:<-])/g)) if (!commands.has(m[0]) && !redisKeys.test(m[0])) fail(at, `no artisan command ${m[0]}`)
    for (const m of text.matchAll(/(?<![\w./-])laneshift\.((?:[a-z_]+)(?:\.[a-z_]+)*)(?![\w/])/g)) {
      if (/^(test|php|json|local|go)$/.test(m[1])) continue // a host name or a file name
      if (!hasKey(m[1])) fail(at, `no config key laneshift.${m[1]}`)
    }
  })
}

// ---- php ----
fs.mkdirSync(work, { recursive: true })
for (const b of todo.php) {
  const head = b.code.startsWith('<?php') ? '' : '<?php\n'
  // as written, else as entries of an array (a piece of config), else as members of a class
  const tries = [head + b.code, `<?php\nreturn [\n${b.code}\n];`, `<?php\nclass Sample {\n${b.code}\n}`]
  const lint = tries.map((src) => spawnSync('php', ['-l'], { input: src, encoding: 'utf8' }))
  const ok = lint.findIndex((r) => r.status === 0)
  if (ok < 0) { fail(b, lint[0].stdout.trim().split('\n')[0]); continue }
  const map = ok === 1 ? tries[1] : /^return \[/m.test(b.code) && /'(routes|lanes)'\s*=>/.test(b.code) ? tries[0] : null
  if (!map || !/'(routes|lanes)'\s*=>/.test(b.code)) continue
  write(`${work}/map.php`, map)
  const errors = execFileSync('php', [`${harness}/config.php`, root, `${work}/map.php`], { encoding: 'utf8' })
  for (const e of JSON.parse(errors)) fail(b, e)
}

// ---- go ----
const GO_IMPORTS = { context: 'context', errors: 'errors', fmt: 'fmt', io: 'io', log: 'log', os: 'os', time: 'time', slog: 'log/slog', json: 'encoding/json', sql: 'database/sql', http: 'net/http',
  laneshift: 'github.com/dply-io/laneshift/go', helpers: 'github.com/dply-io/laneshift/go/helpers', contracts: 'samples/contracts', models: 'samples/models' }
// top-level declarations stay at the top, everything else goes into a function body
function splitGo(code) {
  const top = [], body = []
  let depth = 0, into = body
  code.split('\n').forEach((line, i) => {
    if (depth === 0) into = /^(import|func|type)\b/.test(line) ? top : body
    into.push([i, line])
    const bare = line.replace(/`[^`]*`|"(\\.|[^"\\])*"|'(\\.|[^'\\])*'/g, '""').replace(/\/\/.*/, '')
    for (const c of bare) depth += '{(['.includes(c) ? 1 : '})]'.includes(c) ? -1 : 0
  })
  return { top, body }
}
const SCAFFOLD = /make:lane|\(generated, abridged\)/
function goBuild() {
  if (!todo.go.length) return
  const dir = `${work}/go`, seen = new Map()
  for (const d of fs.existsSync(dir) ? fs.readdirSync(dir) : []) if (/^s\d+$/.test(d)) fs.rmSync(`${dir}/${d}`, { recursive: true })
  write(`${dir}/go.mod`, read(`${root}/go/go.mod`).replace(/^module .*$/m, 'module samples') + `\nrequire github.com/dply-io/laneshift/go v0.0.0\n\nreplace github.com/dply-io/laneshift/go => ${root}/go\n`)
  write(`${dir}/go.sum`, read(`${root}/go/go.sum`))
  write(`${dir}/contracts/contracts.go`, read(`${root}/demo/lanes/go/contracts/contracts.go`))
  // plus the Post of the models page's example
  write(`${dir}/models/models.go`, read(`${root}/demo/lanes/go/models/models.go`) + '\ntype Post struct{ ID int64 }\n')
  const prelude = read(`${harness}/prelude.go.txt`)
  todo.go.forEach((b, n) => {
    const id = `s${n}`, at = (i) => `//line ${root}/${b.file}:${b.line + i}`
    seen.set(id, b)
    if (/^package /m.test(b.code)) return write(`${dir}/${id}/s.go`, `${at(0)}\n${b.code}\n`) // a whole program
    const { top, body } = splitGo(b.code)
    // a fragment of a `make:lane` project compiles against what make:lane writes
    const scaffold = SCAFFOLD.test(b.code) ? read(`${root}/stubs/lane/go/laneshift.go.stub`).replace(/^package main/m, `package ${id}`) : ''
    if (scaffold) write(`${dir}/${id}/scaffold.go`, scaffold + '\nfunc writeJSON(http.ResponseWriter, int, any) {}\n')
    const own = (name) => new RegExp(`^(func|type) ${name}\\b`, 'm').test(b.code + scaffold)
    const imports = Object.entries(GO_IMPORTS).filter(([name, p]) => new RegExp(`(?<![\\w.])${name}\\.`).test(b.code.replace(/^\s*\/\/.*$|\s\/\/ .*$/gm, '')) && !b.code.includes(`"${p}"`))
    const emit = (lines) => lines.map(([i, l], k) => (k === 0 || lines[k - 1][0] !== i - 1 ? `${at(i)}\n` : '') + l).join('\n')
    const own_imports = top.filter(([, l], k) => /^import\b/.test(l) || (k && inImport(top, k)))
    const decls = top.filter((x) => !own_imports.includes(x))
    const returns = /^\s*return (?!nil\b)\S|^\s*return (err|nil)\b/m.test(body.map(([, l]) => l).join('\n'))
    write(`${dir}/${id}/s.go`, `package ${id}\n\n${imports.map(([, p]) => `import "${p}"`).join('\n')}\n${emit(own_imports)}\n${emit(decls)}\n` +
      (body.some(([, l]) => l.trim()) ? `\nfunc _()${returns ? ' error' : ''} {\n${emit(body)}\n${returns ? 'return nil\n' : ''}}\n` : ''))
    // drop the prelude's version of anything the sample declares itself
    write(`${dir}/${id}/prelude.go`, `package ${id}\n\n` + prelude.split('\n').filter((l) => { const d = l.match(/^(?:func|type|var) (\w+)/); return !d || !own(d[1]) }).join('\n'))
  })
  const r = spawnSync('go', ['build', '-gcflags=samples/...=-e', './...'], { cwd: dir, encoding: 'utf8', env: { ...process.env, GOFLAGS: '-mod=mod', GOWORK: 'off' } })
  if (!r.status) return
  const before = failures.length
  for (const m of r.stderr.matchAll(/^(.*?):(\d+):(?:\d+:)? (.*)$/gm)) {
    if (/declared (and|but) not used|imported and not used/.test(m[3])) continue // a fragment stops before it uses its result
    const doc = path.resolve(dir, m[1]).replace(`${root}/`, '')
    failures.push(`${doc}:${m[2]} [go] ${m[3]}`)
  }
  if (failures.length === before && !/declared (and|but) not used|imported and not used/.test(r.stderr)) failures.push(`go build failed:\n${r.stderr}`)
}
// is top[k] inside an `import (` block?
function inImport(top, k) {
  for (let j = k; j >= 0; j--) {
    if (/^import \($/.test(top[j][1])) return true
    if (j < k && /^\)/.test(top[j][1])) return false
    if (/^(func|type)\b/.test(top[j][1])) return false
  }
  return false
}
goBuild()

// ---- rust ----
function rustBuild() {
  if (!todo.rust.length) return
  const dir = `${work}/rust`, at = new Map(), mods = []
  fs.rmSync(`${dir}/src`, { recursive: true, force: true })
  write(`${dir}/Cargo.toml`, read(`${harness}/Cargo.toml.in`).replaceAll('{root}', root))
  if (!fs.existsSync(`${dir}/Cargo.lock`)) write(`${dir}/Cargo.lock`, read(`${root}/demo/lanes/rust/Cargo.lock`))
  todo.rust.forEach((b, n) => {
    const whole = /\bfn main\(/.test(b.code), name = whole ? `bin/s${n}.rs` : `s${n}.rs`
    const [open, close] = whole ? ['', ''] : [read(`${harness}/prelude.rs`), '\n    };\n    Ok(())\n}\n']
    const use = !whole && SCAFFOLD.test(b.code) ? 'use crate::scaffold as laneshift;\nuse std::net::TcpListener;\nlet cfg: laneshift::Config = todo!();\n' : ''
    at.set(`src/${name}`, { b, offset: (open + use).split('\n').length - 1 })
    write(`${dir}/src/${name}`, open + use + b.code + close)
    if (!whole) mods.push(`mod s${n};`)
  })
  write(`${dir}/src/lib.rs`, read(`${harness}/lib.rs`).replaceAll('{root}', root) + mods.join('\n') + '\n')
  console.log('compiling the Rust samples (the first run builds the dependencies)…')
  const r = spawnSync('cargo', ['check', '--quiet', '--all-targets', '--message-format=json'], { cwd: dir, encoding: 'utf8', maxBuffer: 1 << 28 })
  let n = 0
  for (const line of r.stdout.split('\n').filter(Boolean)) {
    const m = JSON.parse(line).message
    if (m?.level !== 'error') continue
    const span = m.spans.find((s) => s.is_primary)
    if (!span) continue
    n++
    const hit = at.get(span.file_name)
    failures.push(hit ? `${hit.b.file}:${hit.b.line + span.line_start - 1 - hit.offset} [rust] ${m.message}` : `${span.file_name}:${span.line_start} [rust harness] ${m.message}`)
  }
  if (r.status && !n) failures.push(`cargo check failed:\n${r.stderr}`)
}
rustBuild()

// ---- report ----
const total = (k) => Object.values(count).reduce((n, c) => n + c[k], 0)
console.log(`${blocks.length} code blocks in ${files.length} files`)
for (const [lang, c] of Object.entries(count)) console.log(`  ${lang.padEnd(6)} ${String(c.checked).padStart(3)} checked, ${c.marked} marked not-checked, ${c.comments} only comments`)
console.log(`  other  ${other} in languages that are not checked (yaml, nginx, text ...)`)
console.log(`${total('checked')} checked, ${total('marked')} skipped by marker, ${failures.length} problems`)
for (const f of [...new Set(failures)]) console.log(f)
// a clean run leaves its mark for the docs footer (theme/verified.json)
if (!failures.length) write(new URL('../docs/.vitepress/theme/verified.json', import.meta.url).pathname, JSON.stringify({ checked: total('checked'), date: new Date().toISOString().slice(0, 10) }) + '\n')
process.exit(failures.length ? 1 : 0)
