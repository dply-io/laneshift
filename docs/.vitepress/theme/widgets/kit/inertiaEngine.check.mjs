// node docs/.vitepress/theme/widgets/kit/inertiaEngine.check.mjs  (node >= 22.6: type stripping)
import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { isDeepStrictEqual } from 'node:util'
const { handle } = await import('./inertiaEngine.ts')
const dir = join(dirname(fileURLToPath(import.meta.url)), '../../../../../tests/Fixtures/inertia')
let bad = 0, n = 0
const order = JSON.parse(readFileSync(join(dir, '../../../scripts/inertia-fixtures/cases.json'), 'utf8')).map((c) => c.name + '.json')
for (const f of order) {
  const c = JSON.parse(readFileSync(join(dir, f), 'utf8'))
  // the widget does not model scroll, live or rescued props, big integers or SSR
  if (c.ssr || c.name.startsWith('big-integers') || /"\$":"(scroll|live|rescue)"|"live":\[/.test(JSON.stringify(c.props ?? {}))) continue
  const exp = c.response, got = handle(c, c.request)
  const errs = []
  if (got.status !== exp.status) errs.push(`status ${got.status} != ${exp.status}`)
  const gh = {}; for (const k of Object.keys(exp.headers)) gh[k] = got.headers[k]
  for (const k of Object.keys(got.headers)) if (!(k in exp.headers) && ['vary', 'x-inertia', 'x-inertia-location', 'x-inertia-version', 'x-inertia-redirect', 'location', 'content-type'].includes(k)) gh[k] = got.headers[k]
  if (!isDeepStrictEqual(gh, exp.headers)) errs.push(`headers ${JSON.stringify(gh)} != ${JSON.stringify(exp.headers)}`)
  if (exp.headers['content-type']?.startsWith('application/json') || exp.headers['content-type']?.startsWith('text/html') && exp.status === 200 && exp.body) {
    // JSON bodies: parse + compare; html: exact string (it embeds the page JSON in php-escaped form)
    if (exp.headers['content-type'].startsWith('application/json')) { if (!isDeepStrictEqual(JSON.parse(got.body), JSON.parse(exp.body))) errs.push(`body ${got.body} != ${exp.body}`); else if (got.body !== exp.body) errs.push(`key order/encoding: ${got.body}\n   vs ${exp.body}`) }
    else if (got.body !== exp.body) errs.push(`html ${got.body}\n   vs ${exp.body}`)
  } else if (got.body !== exp.body) errs.push(`body ${JSON.stringify(got.body).slice(0, 200)} != ${JSON.stringify(exp.body).slice(0, 200)}`)
  n++; if (errs.length) { bad++; console.log('FAIL', f, '\n  ', errs.join('\n  ')) }
}
console.log(`${n - bad}/${n} fixtures match`); process.exit(bad ? 1 : 0)
