import { chromium } from 'playwright-core'
// Headless Chrome pass over every reachable page (docs, site, demo, /lane/*): fails on console errors/warnings, hydration
// warnings, page errors, failed requests and any 4xx/5xx subresource. Needs: npm i playwright-core, Chrome at CHROME.
// BASE=http://localhost:8190 node scripts/browser-pass.mjs   (SEEDS=/a,/b to start elsewhere; exit 1 on any finding)
// Allowed: the validation widgets deliberately POST an invalid sample and show the real 422.
const BASE = process.env.BASE || 'http://localhost:8190'
const browser = await chromium.launch({ executablePath: '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless: true })
const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } })
const page = await ctx.newPage()
if (!process.env.NOLOGIN) { await page.goto(BASE + '/login'); await page.fill('input[name=email]', 'demo@example.com'); await page.fill('input[name=password]', 'password')
await Promise.all([page.waitForNavigation(), page.locator('form[action="/login"] button, main button[type=submit], main button').first().click()]) }
const seen = new Set(), queue = (process.env.SEEDS || '/,/site/,/demo/home,/docs/,/docs/quick-start,/docs/login,/shop,/cart,/lane/php/shop,/lane/rust/shop,/lane/go/shop,/lane/rust/cart,/lane/go/cart,/lane/go/round2,/lane/rust/inertia,/lane/go/inertia').split(','), bad = []
const skip = u => /\/(logout)|__laneshift\/(stream|console)|\/lane\/(rust|go)\/(sse|ws)|\.(csv|json|png|svg|jpg|ico|css|js|xml|txt|webp)(\?|$)|\/storage\/|\/export\/|^\/demo\/(events|edge\/log)|\/rust-storage\/file/.test(u)
let n = 0
while (queue.length && n < 900) {
  const u = queue.shift(); const key = u.split('?')[0]; if (seen.has(key) || skip(u)) continue; seen.add(key); n++
  const errs = []
  const onc = m => { if (['error', 'warning'].includes(m.type())) { const t = m.text(); if (!/favicon|Download the Vue Devtools|\[Intervention\]/.test(t)) errs.push(m.type() + ': ' + t.slice(0, 200) + (m.location().url ? ' @' + m.location().url.replace(BASE, '') : '')) } }
  const onp = e => errs.push('pageerror: ' + String(e.message).slice(0, 200))
  const onr = r => { const s = r.status(); if (s >= 400 && r.url().startsWith(BASE)) errs.push(`HTTP ${s} ${r.url().replace(BASE, '')}`) }
  const onf = r => { if (r.url().startsWith(BASE) && !/aborted/i.test(r.failure()?.errorText || '')) errs.push('requestfailed ' + r.url().replace(BASE, '') + ' ' + r.failure()?.errorText) }
  page.on('console', onc); page.on('pageerror', onp); page.on('response', onr); page.on('requestfailed', onf)
  let status = 0
  try { const r = await page.goto(BASE + u, { waitUntil: 'load', timeout: 25000 }); status = r?.status() ?? 0 } catch (e) { errs.push('goto: ' + e.message.slice(0, 120)) }
  if (status >= 400) errs.push('HTTP ' + status + ' (page)')
  await page.waitForTimeout(700)
  const body = await page.evaluate(() => document.body?.innerText?.length ?? 0).catch(() => 0)
  if (body < 80) errs.push('near-empty body')
  const links = await page.evaluate(() => [...document.querySelectorAll('a[href]')].map(a => a.getAttribute('href'))).catch(() => [])
  page.off('console', onc); page.off('pageerror', onp); page.off('response', onr); page.off('requestfailed', onf)
  const okErr = e => /^\/docs\/features\/(validation|resources)/.test(u) && /422|\/validate/.test(e)
  for (let i = errs.length - 1; i >= 0; i--) if (okErr(errs[i])) errs.splice(i, 1)
  if (errs.length) bad.push({ u, errs: [...new Set(errs)] })
  for (let l of links) {
    if (!l || l.startsWith('#') || /^(mailto|javascript|tel):/.test(l)) continue
    if (/^https?:/.test(l)) { if (!l.startsWith(BASE)) continue; l = l.slice(BASE.length) }
    if (!l.startsWith('/')) { const x = new URL(l, BASE + u); l = x.pathname + x.search }
    l = l.split('#')[0]
    if (l && !seen.has(l.split('?')[0])) queue.push(l)
  }
}
console.log(`pages: ${n}, broken: ${bad.length}`)
for (const b of bad) { console.log('\n' + b.u); b.errs.forEach(e => console.log('   ' + e)) }
await browser.close()
process.exit(bad.length ? 1 : 0)
