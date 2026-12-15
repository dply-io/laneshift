// Link crawler: node scripts/crawl.mjs [base]  — GETs every same-origin page reachable from the seeds, reports non-2xx and broken assets.
const base = (process.argv[2] || 'https://laneshift.test').replace(/\/$/, '')
process.env.NODE_TLS_REJECT_UNAUTHORIZED = '0'
const seeds = ['/', '/demo/home', '/docs/', '/shop', '/cart', '/login']
try { const j = await (await fetch(base + '/shared/demo-pages.json')).json(); for (const p of JSON.stringify(j).match(/"(\/[A-Za-z0-9_\/.\-?=&%]*)"/g) || []) seeds.push(p.slice(1, -1)) } catch {}
const seen = new Map(), q = [...new Set(seeds)], bad = []
const skip = /^\/(logout|cart\/(add|clear)|checkout)|\.(png|jpg|svg|woff2?|ico|webp|gif|mp4|zip)$/i
while (q.length) {
  const batch = q.splice(0, 12)
  await Promise.all(batch.map(async p => {
    if (seen.has(p)) return; seen.set(p, 0)
    let r; try { r = await fetch(base + p, { redirect: 'follow' }) } catch (e) { bad.push([p, 'ERR ' + e.cause?.code, '']); return }
    seen.set(p, r.status)
    if (r.status >= 400) { bad.push([p, r.status, '']); return }
    if (!/html/.test(r.headers.get('content-type') || '')) return
    const html = await r.text()
    for (const m of html.matchAll(/(?:href|src)=["']([^"'#]+)(?:#[^"']*)?["']/g)) {
      let u = m[1]; if (/^(mailto:|tel:|javascript:|data:)/.test(u)) continue
      try { u = new URL(u, base + p) } catch { continue }
      if (u.origin !== base) continue
      const path = u.pathname + u.search
      if (/\$|%24|%7B/.test(u.pathname) || skip.test(u.pathname) && !/\.(png|jpg|svg|woff2?|webp|gif)$/i.test(u.pathname)) continue
      if (!seen.has(path) && !q.includes(path)) { q.push(path); if (!/html|\/$|^[^.]*$/.test(path)) {} }
      if (!bad.find(b => b[0] === path)) bad.__from ??= {}, (bad.__from[path] ??= p)
    }
  }))
}
const out = bad.filter(b => b[0]).map(b => `${b[1]}  ${b[0]}   <- ${bad.__from?.[b[0]] || 'seed'}`)
console.log(`crawled ${seen.size} urls, ${out.length} bad`); console.log(out.join('\n'))
