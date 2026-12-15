// Browser sweep: node scripts/sweep.mjs [base] — loads every demo/docs page in Chromium, clicks every button in <main>,
// and reports any request >= 400 (except the demo's intended refusals, EXPECTED below) and any console/page error. Needs playwright (set PW to its node_modules dir).
process.env.NODE_TLS_REJECT_UNAUTHORIZED = "0"
import { createRequire } from 'module'
const PW = process.env.PW || '/Users/tomshafer/Projects/Apps/dply-project/dply-edge/node_modules'
const { chromium } = createRequire(PW + '/')('playwright')
const base = (process.argv[2] || 'https://laneshift.test').replace(/\/$/, '')
const j = await (await fetch(base + '/shared/demo-pages.json', { })).json()
const paths = new Set(['/demo/home', '/shop', '/shop/brass-lamp', '/cart', '/login'])
for (const m of JSON.stringify(j).matchAll(/"(\/(?:demo|lane|shop|cart|login)[A-Za-z0-9_\/.\-]*)"/g)) paths.add(m[1])
const docs = await (await fetch(base + '/docs/llms.txt')).text().catch(() => '')
for (const m of docs.matchAll(/\((?:https?:\/\/[^/)]+)?(\/docs\/[^)\s]+?)(?:\.md)?\)/g)) paths.add(m[1])
const b = await chromium.launch({ executablePath: process.env.CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' }), ctx = await b.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1400, height: 900 } })
const problems = []
// Refusals the demo makes on purpose: [status, path, what the request must look like, why].
const from = (r, page) => (r.headers().referer || '').includes(page)
const EXPECTED = [
  [401, /^\/lane\/(php|rust|go)\/(tokens|protected|me|me\/export)$/, () => true, 'protected routes, asked while logged out'],
  [403, /^\/lane\/(php|rust|go)\/protected$/, r => r.url().includes('ability='), 'token without the asked ability'],
  [403, /^\/lane\/go\/broadcast\/auth$/, () => true, 'private channel, asked while logged out'],
  [422, /\/validate$/, () => true, 'validation demo'],
  [429, /^\/lane\/(rust|go)\/(ping|limited|rate-limit)$/, () => true, 'rate-limit demo'],
  [500, /^\/demo\/canary-live\/hit$/, r => from(r, '/demo/canary-live'), '"Make the Go canary fail"'],
  [503, /^\/(shop|search|export\/products\.json|lane\/rust\/flags|lane\/go\/features)$/, r => from(r, '/demo/ops'), 'probing while in maintenance'],
  [419, /\/csrf$/, r => r.headers()['x-csrf-token'] === 'wrong-token', '"POST with wrong token"'],
  [403, /./, r => /signature=0/.test(r.url()), 'tampered signed URL'],
  [403, /^\/lane\/go\/me\/export$/, () => true, 'token without the "export" ability'],
]
let expected = 0
const isExpected = r => EXPECTED.some(([s, path, when]) => r.status() === s && path.test(new URL(r.url()).pathname) && when(r.request())) && ++expected
const only = process.argv[3] ? new RegExp(process.argv[3]) : null
for (const p of [...paths].filter(p => !only || only.test(p))) {
  if (process.env.PROGRESS) console.error(new Date().toISOString().slice(11, 19), p)
  const page = await ctx.newPage(), here = []
  page.on('response', r => { if (r.status() >= 400 && !/favicon/.test(r.url()) && !isExpected(r)) here.push(`${r.status()} ${r.request().method()} ${new URL(r.url()).pathname}`) })
  page.on('pageerror', e => here.push('JS ' + String(e.message).slice(0, 140)))
  page.on('dialog', d => d.dismiss())
  try {
    const r = await page.goto(base + p, { waitUntil: 'load', timeout: 25000 })
    await page.waitForLoadState('networkidle', { timeout: 5000 }).catch(() => {}) // pages with a live SSE stream never go idle
    if (r.status() >= 400) here.push(`${r.status()} GET ${p} (the page)`)
    if (!p.startsWith('/docs')) {
      const n = await page.locator('main button:visible, #main button:visible').count()
      for (let i = 0; i < Math.min(n, 25); i++) {
        const btn = page.locator('main button:visible, #main button:visible').nth(i)
        if (i >= await page.locator('main button:visible, #main button:visible').count()) break // clicks can hide buttons; don't wait 30 s for each
        const t = (await btn.innerText({ timeout: 1500 }).catch(() => '')).trim()
        if (/log ?out|delete|reset all|wipe/i.test(t)) continue
        await btn.click({ timeout: 1500 }).catch(() => {}); await page.waitForTimeout(350)
        if (!page.url().includes(p.split('?')[0])) await page.goto(base + p, { waitUntil: 'load' }).catch(() => {})
      }
      // pages with a "go down" button: bring the site back before the next page
      const up = page.getByRole('button', { name: /^(php artisan up|Bring back up)$/ })
      if (await up.count()) {
        await page.waitForLoadState('networkidle', { timeout: 15000 }).catch(() => {})
        const done = page.waitForResponse(r => /maintenance(\/up)?$/.test(new URL(r.url()).pathname) && r.request().method() === 'POST', { timeout: 30000 }).catch(() => {})
        await up.click(); await done
      }
    }
  } catch (e) { here.push('LOAD ' + String(e.message).split('\n')[0]) }
  if (here.length) problems.push([p, [...new Set(here)]])
  await page.close()
}
await b.close()
console.log(`swept ${paths.size} pages, ${problems.length} with problems (${expected} intended refusals ignored)`)
for (const [p, h] of problems) console.log(p + '\n  ' + h.join('\n  '))
