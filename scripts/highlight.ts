// Tiny hand-rolled highlighter for code panels: php / rust / go / json / shell / yaml / html / Laravel rule strings / http / redis / env / toml / sql / diff / query strings / nginx-caddy-dockerfile conf. One regex per language, first alternative that
// matches at a position wins; group index -> token class. Not a parser: good enough to colour the demo prints.
export type Lang = 'php' | 'rust' | 'go' | 'json' | 'shell' | 'yaml' | 'html' | 'rules' | 'http' | 'redis' | 'env' | 'toml' | 'sql' | 'diff' | 'query' | 'routes' | 'log' | 'tree' | 'conf' | 'text'
const kw = (s: string) => `\\b(?:${s.trim().split(/\s+/).join('|')})\\b`
const L: Record<Exclude<Lang, 'text'>, [string, string][]> = {
  php: [['c', '//[^\\n]*|#[^\\n]*|/\\*[\\s\\S]*?\\*/'], ['s', `'(?:[^'\\\\]|\\\\.)*'|"(?:[^"\\\\]|\\\\.)*"`], ['v', '\\$\\w+'], ['k', kw('function fn return if else elseif foreach for while match new use namespace class extends implements static public private protected const echo throw try catch null true false array abstract final')], ['t', '\\b[A-Z]\\w*(?=::|\\s*\\(|\\b)'], ['f', '\\b\\w+(?=\\()'], ['n', '\\b\\d[\\d_.]*\\b'], ['p', '->|=>|::']],
  rust: [['c', '//[^\\n]*|/\\*[\\s\\S]*?\\*/'], ['s', `b?"(?:[^"\\\\]|\\\\.)*"|'(?:[^'\\\\]|\\\\.)'`], ['k', kw('fn let mut pub use mod struct enum impl trait for in if else match return async await move ref self Self crate where const static as loop while break continue unsafe dyn true false None Some Ok Err')], ['t', '\\b[A-Z]\\w*\\b|\\b(?:u8|u16|u32|u64|usize|i32|i64|f64|bool|str|String|Vec|Option|Result)\\b'], ['f', '\\b\\w+(?=\\(|!)'], ['n', '\\b\\d[\\d_.]*\\b'], ['p', '->|=>|::|\\?']],
  go: [['c', '//[^\\n]*|/\\*[\\s\\S]*?\\*/'], ['s', '`[^`]*`|"(?:[^"\\\\]|\\\\.)*"'], ['k', kw('func package import return if else for range switch case default go defer chan map struct interface type var const select nil true false break continue')], ['t', '\\b[A-Z]\\w*\\b|\\b(?:string|int|int64|uint|bool|byte|error|any|float64)\\b'], ['f', '\\b\\w+(?=\\()'], ['n', '\\b\\d[\\d_.]*\\b'], ['p', ':=|<-|\\.\\.\\.']],
  json: [['c', '^#[^\\n]*'], ['key', '"(?:[^"\\\\]|\\\\.)*"(?=\\s*:)'], ['s', '"(?:[^"\\\\]|\\\\.)*"'], ['n', '-?\\b\\d[\\d.eE+-]*\\b'], ['k', '\\b(?:true|false|null)\\b']],
  shell: [['c', '(?:^|\\s)#[^\\n]*'], ['s', `'[^']*'|"(?:[^"\\\\]|\\\\.)*"`], ['v', '\\$\\{?\\w+\\}?'], ['f', '^(?:\\$ )?(?:curl|php|artisan|redis-cli|cargo|go|npm|git|laneshift\\S*)\\b'], ['k', '\\s--?[A-Za-z][\\w-]*'], ['n', '\\b\\d+\\b'], ['p', '\\||&&|>>?']],
  html: [['c', '<!--[\\s\\S]*?-->'], ['t', '<!DOCTYPE[^>]*>'], ['k', '</?[A-Za-z][\\w:-]*'], ['f', '\\s[\\w:@.-]+(?==)'], ['s', `"[^"]*"|'[^']*'`], ['p', '/?>'], ['v', '&[#\\w]+;']],
  rules: [['c', '#[^\n]*'], ['key', '^[ \\t]*[\\w.*\\-]+(?=[ \\t]*=>)'], ['p', '=>|\\|'], ['s', '(?<=:)[^|\\n]+'], ['p', ':'], ['f', '\\b[A-Za-z_]+(?=[:|]|[ \\t]*$)']],
  http: [['c', '^#[^\\n]*'], ['k', '^(?:GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)(?= )'], ['f', 'HTTP/[\\d.]+'], ['key', '^[A-Za-z][\\w-]*(?=:)'], ['s', `"(?:[^"\\\\]|\\\\.)*"`], ['v', '[?&][\\w.\\[\\]%-]+(?==)'], ['n', '\\b\\d+(?:\\.\\d+)?\\b'], ['p', '[?&=;]']],
  redis: [['c', '#[^\\n]*'], ['s', `"(?:[^"\\\\]|\\\\.)*"|'[^']*'`], ['k', '^(?:redis\\S*> )?[A-Z][A-Z.]+(?: [A-Z]{2,}\\b)?'], ['f', '\\b(?:NX|XX|PX|EX|EXAT|PXAT|KEEPTTL|WITHSCORES|MATCH|COUNT)\\b'], ['v', '\\((?:integer|nil|error|empty[^)]*)\\)'], ['n', '-?\\b\\d+(?:\\.\\d+)?\\b']],
  env: [['c', '#[^\\n]*'], ['key', '^[ \\t]*(?:export )?[A-Za-z_][\\w.]*(?==)'], ['p', '='], ['s', `"(?:[^"\\\\]|\\\\.)*"|'[^']*'`], ['v', '\\$\\{?\\w+\\}?'], ['n', '(?<==)-?\\d[\\d.]*$'], ['k', '(?<==)(?:true|false|null)$']],
  toml: [['c', '#[^\\n]*'], ['t', '^\\s*\\[\\[?[^\\]\\n]+\\]\\]?'], ['key', '^[ \\t]*[\\w.\\-"]+(?=[ \\t]*=)'], ['s', `"(?:[^"\\\\]|\\\\.)*"|'[^']*'`], ['n', '\\b\\d[\\d_.]*\\b'], ['k', '\\b(?:true|false)\\b'], ['p', '=']],
  sql: [['c', '--[^\\n]*|/\\*[\\s\\S]*?\\*/'], ['s', `'(?:[^'\\\\]|\\\\.|'')*'`], ['t', '`[^`]*`|"[^"]*"'], ['k', kw('select from where and or not insert into values update set delete create table alter add drop index unique primary key foreign references join left right inner outer on group by order limit offset having as in is null like between exists distinct count sum default constraint cascade timestamp varchar bigint int text boolean json')], ['f', '\\b\\w+(?=\\()'], ['n', '\\b\\d[\\d.]*\\b'], ['p', '[=<>!]+|\\*']],
  diff: [['c', '^(?:diff |index |\\+\\+\\+ |--- )[^\\n]*'], ['f', '^@@[^\\n]*'], ['add', '^\\+[^\\n]*'], ['del', '^-[^\\n]*']],
  routes: [['c', '#[^\\n]*'], ['key', '^[ \\t]*\\S+'], ['k', '\\b(?:rust|go|php)\\b'], ['t', '\\b(?:GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)(?:,(?:GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS))*\\b'], ['v', '\\bshadow\\b']],
  log: [['c', '#[^\\n]*'], ['s', `"(?:[^"\\\\]|\\\\.)*"|'[^']*'`], ['k', '\\b(?:GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|SET|DEL|EVAL|INCR|EXPIRE|HSET|HGETALL|LPUSH|RPOP)\\b'], ['f', '(?<![\\w:])/[\\w./{}*:@%-]*(?:\\?\\S*)?'], ['key', '\\b[\\w.-]+(?==)'], ['t', '\\b(?:rust|go|php|proxy|redis)\\b'], ['n', '-?\\b\\d+(?:\\.\\d+)?(?:ms|s|%|KB|MB|B)?(?![\\w])'], ['p', '→|=>|->|=|·|\\|']],
  tree: [['c', '#[^\\n]*|←[^\\n]*'], ['p', '[├└│─]+'], ['t', '[\\w.@-]+/'], ['f', '\\.(?:rs|go|php|toml|mod|json|rb|yml|yaml|md)\\b']],
  query: [['t', '^[ \\t]*https?://[^/\\s?]+'], ['key', '(?<=^|[?&\\s])[\\w.\\[\\]%-]+(?==)'], ['p', '[?&=]'], ['s', '(?<==)[^&\\s]*']],
  conf: [['c', '#[^\\n]*'], ['s', `"(?:[^"\\\\]|\\\\.)*"|'[^']*'`], ['v', '[$@]\\{?\\w+\\}?|\\{[\\w.]+\\}'], ['k', '^[ \\t]*(?:FROM|RUN|CMD|COPY|ADD|ENV|ARG|WORKDIR|EXPOSE|ENTRYPOINT|USER|LABEL|VOLUME|HEALTHCHECK)\\b|^[ \\t]*[a-z_][\\w-]*(?=[ \\t;]|$)'], ['t', '^[ \\t]*(?:https?://)?[\\w.*:/-]+(?=[ \\t]*\\{)'], ['n', '\\b\\d[\\w.]*\\b'], ['p', '[{};]']],
  yaml: [['c', '#[^\\n]*'], ['key', '^[ \\t-]*[\\w.\\-/*]+(?=:)'], ['s', `'[^']*'|"(?:[^"\\\\]|\\\\.)*"`], ['n', '\\b\\d[\\d.]*\\b'], ['k', '\\b(?:true|false|null|yes|no)\\b']],
}
const RE = Object.fromEntries(Object.entries(L).map(([k, v]) => [k, new RegExp(v.map(([, p]) => `(${p})`).join('|'), k === 'sql' ? 'gmi' : 'gm')])) as Record<string, RegExp>
const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

/** pick a language from an explicit hint (tab id / lane / file name / lang) or sniff the text */
export function guess(hint: string | undefined, text: string): Lang {
  const h = (hint || '').toLowerCase()
  if (/\.php|^php$|blade/.test(h)) return 'php'
  if (/^(rules?|validation)$/.test(h)) return 'rules'
  if (/^(http|headers?|request|response|req|res)$|response headers|request headers/.test(h)) return 'http'
  if (/^(redis|redis-cli)$/.test(h)) return 'redis'
  if (/\.env|^env$|^dotenv$/.test(h)) return 'env'
  if (/\.toml|^toml$/.test(h)) return 'toml'
  if (/\.sql|^sql$|failed_jobs/.test(h)) return 'sql'
  if (/^diff$|\.diff|\.patch/.test(h)) return 'diff'
  if (/^query$/.test(h)) return 'query'
  if (/^routes?-rules$|^routes$/.test(h)) return 'routes'
  if (/^(log|tree)$/.test(h)) return h as Lang
  if (/nginx|caddy|dockerfile|^conf$/.test(h)) return 'conf'
  if (/\.rs|^rust$/.test(h)) return 'rust'
  if (/\.go$|^go$/.test(h)) return 'go'
  if (/json/.test(h)) return 'json'
  if (/\.html?$|^html$/.test(h)) return 'html'
  if (/ya?ml|compose/.test(h)) return 'yaml'
  if (/^(sh|shell|bash|curl|cli|artisan|terminal)$/.test(h)) return 'shell'
  const t = text.trimStart().replace(/^(?:#[^\n]*\n)+/, '')  // leading # comment lines don't hide what follows
  if (/^<!doctype html|^<html|^<(?:div|p|ul|section|body|head|form|span|a|svg|script)\b/i.test(t)) return 'html'
  if (/^(?:GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS) \S+(?: HTTP\/[\d.]+)?$/m.test(t.split('\n')[0]) || /^HTTP\/[\d.]+ \d{3}/.test(t)) return 'http'
  if (/^[A-Za-z_][\w.*]*\s*=>\s*[a-z_]+(?:[:|\n]|$)/.test(t)) return 'rules'
  if (/^(?:diff --git|@@ |--- a\/)/m.test(t)) return 'diff'
  if (/^(?:SELECT|INSERT INTO|UPDATE|DELETE FROM|CREATE TABLE|ALTER TABLE)\b/i.test(t)) return 'sql'
  if (/^(?:export )?[A-Z][A-Z0-9_]+=/m.test(t) && !/[{}]/.test(t)) return 'env'
  if (/^\[[\w.]+\]\s*$/m.test(t) && /^\w+ = /m.test(t)) return 'toml'
  if (/^(?:[A-Z][a-z]+(?:-[A-Za-z]+)+|x-[\w-]+|traceparent|tracestate): /m.test(t)) return 'http'
  if (/^[{[]/.test(t) && (/["\]}]\s*$/.test(t.trimEnd()) || /^\s*"[^"\n]+":/m.test(t))) return 'json'  // also JSON followed by a '# run' shell line
  if (/^<\?php|\$\w+\s*=|::\w+\(|->\w+\(/m.test(t)) return 'php'
  if (/\bfn \w+|let mut |::new\(|\bimpl\b|\.await/.test(t)) return 'rust'
  if (/\bfunc \w*\(|:= |\bpackage \w+/.test(t)) return 'go'
  if (/^(\$ )?(curl|redis-cli|php artisan|cargo|go |npm|GET |SET |TTL |ZRANGE|HGETALL|SMEMBERS|LRANGE)/m.test(t)) return /^(?:GET|SET|TTL|ZRANGE|HGETALL|SMEMBERS|LRANGE) /m.test(t) ? 'redis' : 'shell'
  if (/^[\w-]+:( |$)/m.test(t) && !/[;{]/.test(t)) return 'yaml'
  return 'text'
}

export function highlight(text: string, lang: Lang): string {
  if (lang === 'text') return esc(text)
  const re = RE[lang], names = L[lang].map(([c]) => c)
  let out = '', last = 0
  re.lastIndex = 0
  for (let m: RegExpExecArray | null; (m = re.exec(text)); ) {
    if (m[0] === '') { re.lastIndex++; continue }
    const i = m.findIndex((x, j) => j > 0 && x !== undefined) - 1
    out += esc(text.slice(last, m.index)) + `<span class="tk-${names[i]}">${esc(m[0])}</span>`
    last = m.index + m[0].length
  }
  return out + esc(text.slice(last))
}

/** JSON that is valid gets two-space indentation; anything else (or JSON Lines) is left alone. */
export function prettyJson(text: string): string {
  const t = text.trim()
  if (!/^[{[]/.test(t)) return text
  try { const o = JSON.stringify(JSON.parse(t), null, 2); return t.includes('\\/') ? o.replace(/\//g, '\\/') : o } catch { return text }  // keeps PHP's escaped slashes when the input had them
}

/** what the panel shows: valid JSON pretty-printed, and JSON inside <script type="...json"> blocks pretty-printed and indented one level */
export function format(text: string, lang: Lang): string {
  if (lang === 'json') return prettyJson(text)
  if (lang !== 'html') return text
  return text.replace(/(<script\b[^>]*json[^>]*>)([\s\S]*?)(<\/script>)/gi, (m, open, body, close) => {
    const p = prettyJson(body)
    return p === body ? m : `${open}\n${p.split('\n').map((l) => '  ' + l).join('\n')}\n${close}`
  })
}

/** highlight, colouring the JSON inside json <script> blocks as JSON and the rest as HTML */
export function highlightAny(text: string, lang: Lang): string {
  if (lang === 'http') {  // head as http; a body after the blank line is coloured by what it looks like
    const i = text.search(/\r?\n\r?\n/)
    if (i < 0) return highlight(text, 'http')
    const head = text.slice(0, i), sep = text.slice(i).match(/^\s+/)![0], body = text.slice(i + sep.length), bl = guess(undefined, body)
    return highlight(head, 'http') + sep + (bl === 'http' || bl === 'text' ? esc(body) : highlightAny(format(body, bl), bl))
  }
  if (lang !== 'html') return highlight(text, lang)
  const re = /(<script\b[^>]*json[^>]*>)([\s\S]*?)(<\/script>)/gi
  let out = '', last = 0
  for (let m: RegExpExecArray | null; (m = re.exec(text)); ) {
    out += highlight(text.slice(last, m.index), 'html') + highlight(m[1], 'html') + highlight(m[2], 'json') + highlight(m[3], 'html')
    last = m.index + m[0].length
  }
  return out + highlight(text.slice(last), 'html')
}

/** one call for the common case: sniff (or use the hint), pretty-print, colour -> HTML */
export const hl = (text: string, hint?: string) => { const l = guess(hint, text); return highlightAny(format(text, l), l) }

/** where invalid JSON first goes wrong (engines word their messages differently, and some give no position): null when valid */
export function jsonError(t: string): { at: number; msg: string } | null {
  try { JSON.parse(t); return null } catch {}
  let i = 0
  const bad = (msg: string, at = i): never => { throw { at, msg } }
  const ws = () => { while (/\s/.test(t[i] ?? '')) i++ }
  const eat = (c: string, msg: string) => { ws(); t[i] === c ? i++ : bad(i >= t.length ? 'Unexpected end of input' : msg) }
  const str = () => {
    i++
    for (; i < t.length; i++) { if (t[i] === '\\') i++; else if (t[i] === '"') return void i++; else if (t[i] === '\n') bad('Unterminated string') }
    bad('Unterminated string', t.length)
  }
  const val = (): void => {
    ws(); const c = t[i]
    if (c === '"') return str()
    if (c === '{') {
      i++; ws(); if (t[i] === '}') return void i++
      for (;;) { ws(); t[i] === '"' ? str() : bad(i >= t.length ? 'Unexpected end of input' : 'Expected a "quoted" property name'); eat(':', 'Expected ":"'); val(); ws(); if (t[i] === ',') { i++; continue } return eat('}', 'Expected "," or "}"') }
    }
    if (c === '[') {
      i++; ws(); if (t[i] === ']') return void i++
      for (;;) { val(); ws(); if (t[i] === ',') { i++; continue } return eat(']', 'Expected "," or "]"') }
    }
    const m = /-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|true|false|null/y; m.lastIndex = i
    if (m.test(t)) return void (i = m.lastIndex)
    bad(i >= t.length ? 'Unexpected end of input' : `Unexpected token ${c}`)
  }
  try { val(); ws(); if (i < t.length) bad(`Unexpected token ${t[i]}`) } catch (e: any) { if (e && typeof e.at === 'number') return e; throw e }
  return { at: t.length, msg: 'Invalid JSON' }
}
