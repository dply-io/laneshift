// Docs link and anchor check, on the built site: cd docs && npm run build && node ../scripts/anchors.mjs
// Every internal href (and every id behind a #fragment) on every page, plus the docs links the demo, widgets and site hard-code.
import fs from 'node:fs'; import path from 'node:path'
const root = path.resolve(import.meta.dirname, '..'), dist = `${root}/docs/.vitepress/dist`
const read = f => fs.readFileSync(f, 'utf8')
const walk = d => fs.readdirSync(d, { withFileTypes: true }).flatMap(e => e.isDirectory() ? walk(`${d}/${e.name}`) : [`${d}/${e.name}`])
const pages = new Map(walk(dist).filter(f => f.endsWith('.html') && !f.endsWith('404.html')).map(f => {
  const url = '/docs/' + path.relative(dist, f).replace(/(^|\/)index\.html$/, '$1').replace(/\.html$/, '')
  return [url, read(f)]
}))
const ids = new Map([...pages].map(([u, h]) => [u, new Set([...h.matchAll(/\sid="([^"]*)"/g)].map(m => m[1]))]))
const bad = []; let n = 0
function check(href, from) {
  const u = new URL(href.replace(/&amp;/g, '&'), 'http://x' + from)
  if (u.host !== 'x' || !u.pathname.startsWith('/docs/')) return
  const p = u.pathname.replace(/(\.html|\.md)$/, ''), frag = decodeURIComponent(u.hash.slice(1))
  n++
  if (!pages.has(p)) { if (!fs.existsSync(dist + u.pathname.slice(5))) bad.push(`${from}: no page ${href}`) }
  else if (frag && !ids.get(p).has(frag)) bad.push(`${from}: no anchor ${href}`)
}
for (const [u, h] of pages) for (const m of h.matchAll(/<a\s[^>]*?href="([^"]+)"/g)) check(m[1], u)
for (const f of walk(`${root}/docs/.vitepress/theme/widgets/meta`)) {
  check('/docs' + JSON.parse(read(f)).link, f.replace(root, ''))
  const shot = `widget-shots/${path.basename(f, '.json')}.webp`; if (!fs.existsSync(`${dist}/${shot}`)) bad.push(`/docs/playground: no image ${shot}`)
}
for (const m of read(`${root}/demo/config/demo-pages.php`).matchAll(/'docs' => '([^']+)'/g)) check('/docs/' + m[1], '/demo-pages.php')
for (const m of read(`${root}/site/src/main.js`).matchAll(/\d+: \['([a-z#-]+)', '/g)) check('/docs/features/' + m[1], '/site/src/main.js')
for (const m of (read(`${root}/site/index.html`) + read(`${root}/site/src/nav.js`)).matchAll(/(?:href="\.\.\/docs\/|D \+ ')([^"'$]*)/g)) check('/docs/' + m[1], '/site')
// the README's docs links are read on GitHub, from the repo root
for (const m of read(`${root}/README.md`).matchAll(/(?:\]\(|href=")(docs\/[^)"]+)/g)) /\.md(#|$)/.test(m[1]) ? check('/' + m[1], '/README.md') : fs.existsSync(`${root}/${m[1]}`) || bad.push(`/README.md: no file ${m[1]}`)
console.log(`${pages.size} pages, ${n} internal links, ${bad.length} broken`)
for (const b of [...new Set(bad)]) console.log(b)
process.exit(bad.length ? 1 : 0)
