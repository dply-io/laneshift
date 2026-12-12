import './style.css'
import { APPS, LANES as LANG, DOCS, INSTALL, NEEDS, DEMO, CODE, routeMap, steps } from './stacks.js'
import { icon, FEATURE_ICON } from './art.js'
import { tile, scene, platform } from './iso.js'

const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const esc = s => String(s).replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]))
const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches


/* ---------- theme ---------- */
function toggleTheme() {
  const el = document.documentElement
  const dark = (el.dataset.theme || (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark')) === 'dark'
  el.dataset.theme = dark ? 'light' : 'dark'
  try { localStorage.setItem('vitepress-theme-appearance', el.dataset.theme) } catch {}
}
$$('#theme,#theme2').forEach(b => b.addEventListener('click', toggleTheme))

/* ---------- copy ---------- */
addEventListener('click', async e => {
  const b = e.target.closest('[data-copy]'); if (!b) return
  try { await navigator.clipboard.writeText($(b.dataset.copy).textContent); b.textContent = 'Copied' } catch { b.textContent = '⌘C' }
  setTimeout(() => (b.textContent = 'Copy'), 1500)
})

/* ---------- features ---------- */
const FEATURES = [
  ['Route map', 'One PHP config assigns paths and methods to lanes. First match wins, PHP is the fallback.'],
  ['Shared sessions', 'Decrypts Laravel cookies; reads Redis and database sessions.'],
  ['Auth', 'Resolves the logged-in user id from the session in any lane.'],
  ['CSRF checks', 'Validates X-CSRF-TOKEN, X-XSRF-TOKEN or _token the way Laravel does.'],
  ['Cache', 'Same keys and serialization as Laravel, so lanes and PHP share hits.'],
  ['Locks', 'Redis locks with owner tokens and safe release, compatible with RedisLock.'],
  ['Queue bridge', 'Push and consume Laravel-format jobs from Rust or Go; failures land in failed_jobs.'],
  ['Model import', 'laneshift:models emits Rust and Go structs from your Eloquent schema.'],
  ['Shadow requests', 'Replay sampled GETs against PHP and diff status, body and latency.'],
  ['Doctor and proxy', 'laneshift:doctor audits setup; proxy binary or Caddy, Nginx and Traefik rules.'],
]
// Features 11 onward, keyed by feature number (17 and 20 were never assigned, so they are simply absent).
const MORE = {
  11: ['Sanctum tokens', 'Bearer id|secret checked against personal_access_tokens with Sanctum\'s expiry and ability rules; Go can mint tokens too.'],
  12: ['Shared rate limiting', 'Laravel RateLimiter keys, so PHP, lanes and the proxy spend one counter. Optional edge limit in the route map.'],
  13: ['Tracing and JSON logs', 'Request id, W3C traceparent, one JSON log line per request, optional OTLP export.'],
  14: ['Benchmarks', 'laneshift-bench writes machine, methodology and p50/p95/p99 to results.json. The docs render the file.'],
  15: ['make:lane and suggest', 'Scaffold a lane with health, maintenance and flags wired, and rank which routes to move first.'],
  16: ['SSE and WebSocket', 'The proxy flushes event streams per write and tunnels WebSocket upgrades. Lanes need no change.'],
  18: ['Flags and maintenance', 'php artisan down and shared feature flags with percentage rollouts, honoured by every lane.'],
  19: ['Docker compose', 'laneshift:compose writes a compose file and Dockerfiles for PHP, Rust, Go and the proxy.'],
  21: ['Canary rollout', 'Send a percentage of a route to another lane; the proxy rolls it back by itself when errors pass your limit.'],
  22: ['Response cache', 'The proxy caches a route in Redis and any lane or PHP drops entries by tag.'],
  23: ['Live console', 'Lane latency, route hits, canary and cache state in the browser, and as laneshift:top.'],
  24: ['Signed URLs', 'Make and verify Laravel signed and temporary signed URLs in Rust and Go.'],
  25: ['Crypt and Hash', 'Encrypter payloads and bcrypt/argon2id hashes that Laravel reads and writes.'],
  26: ['Validation', 'Laravel rules and English messages, with the same 422 body.'],
  27: ['Resources and pagination', 'JsonResource wrapping and the length, simple and cursor paginators.'],
  28: ['Storage and broadcasting', 'Local and S3 disks, multipart uploads, and Pusher/Reverb events and auth.'],
}
// [docs page, demo page] for every feature card; paths are relative to the site like the nav links.
const LINKS = {
  1: ['route-map', 'routes'], 2: ['sessions', 'session'], 3: ['sessions', 'session'], 4: ['sessions', 'session'],
  5: ['cache', 'cache'], 6: ['cache', 'cache'], 7: ['queue', 'queue'], 8: ['models', 'models'], 9: ['shadow', 'shadow'], 10: ['doctor', 'doctor'],
  11: ['sanctum', '../lane/rust/lab'], 12: ['rate-limit', 'edge'], 13: ['tracing', 'edge'], 14: ['bench', 'bench'], 15: ['make-lane', 'ops'],
  16: ['streaming', 'edge'], 18: ['flags-maintenance', 'ops'], 19: ['compose', 'ops'], 21: ['canary', 'canary'], 22: ['response-cache', 'rcache'],
  23: ['console', 'console'], 24: ['signed-urls', 'signed'], 25: ['crypt-hash', 'crypt'], 26: ['validation', 'validation'],
  27: ['resources', 'resources'], 28: ['storage', 'storage'],
}
const featLinks = n => { const l = LINKS[n]; if (!l) return ''; const demo = l[1].startsWith('../') ? l[1] : `../demo/${l[1]}`; return `<div class="go"><a href="../docs/features/${l[0]}">Docs <i>→</i></a><a href="${demo}">Demo <i>→</i></a></div>` }
// Each card wears the isometric logo of the demo that shows it (symbols from art/demo-iso.svg, the same art as the Demo menu).
const LOGO = { 1: 'routes', 2: 'session', 3: 'f-auth', 4: 'f-csrf', 5: 'cache', 6: 'f-locks', 7: 'queue', 8: 'models', 9: 'shadow', 10: 'doctor',
  11: 'sanctum', 12: 'f-rate', 13: 'f-trace', 14: 'bench', 15: 'f-scaffold', 16: 'f-sse', 18: 'f-flags', 19: 'f-compose', 21: 'canary', 22: 'rcache', 23: 'console',
  24: 'signed', 25: 'crypt', 26: 'validation', 27: 'resources', 28: 'storage' }
const logo = n => LOGO[n] ? `<svg class="dm-ico iso fl" viewBox="0 0 64 54" data-dmi="${LOGO[n]}" aria-hidden="true"><g class="ic"></g></svg>` : ''
const cell = (n, t, d, soon) => `<div class="cell${soon ? ' soon' : ''}"><div class="no">${soon ? '<span class="dot off"></span>' : '<span class="dot"></span>'}</div>${logo(n)}<h3>${esc(t)}</h3><p>${esc(d)}</p>${featLinks(n)}</div>`
const loadLogos = async () => {
  try {
    const t = await (await fetch('art/demo-iso.svg')).text(), sym = {}
    for (const m of t.matchAll(/<symbol id="dmi-([^"]+)"[^>]*>([\s\S]*?)<\/symbol>/g)) sym[m[1]] = m[2]
    $$('svg[data-dmi] .ic').forEach(g => { g.innerHTML = sym[g.parentNode.dataset.dmi] || '' })
  } catch {}
}
const ALL = Object.fromEntries([...FEATURES.map((f, i) => [i + 1, f]), ...Object.entries(MORE)])
$('#feat').innerHTML = Object.keys(ALL).map(Number).sort((a, b) => a - b).map(n => cell(n, ...ALL[n])).join('')
loadLogos()

/* ---------- route matching (shared by hero + playground) ---------- */
const globRe = g => new RegExp('^' + g.split('*').map(s => s.replace(/[.+?^${}()|[\]\\]/g, '\\$&')).join('.*') + '$')
function parseMap(text) {
  const rules = [], errors = []
  text.split('\n').forEach((raw, i) => {
    const line = raw.replace(/#.*/, '').trim()
    if (!line) return
    const [path, lane, ...rest] = line.split(/\s+/)
    if (!path.startsWith('/')) return errors.push(`line ${i + 1}: path must start with /`)
    if (!['rust', 'go', 'php'].includes(lane)) return errors.push(`line ${i + 1}: lane must be rust, go or php`)
    const r = { path, lane, methods: null, shadow: false, line: i + 1, re: globRe(path) }
    for (const x of rest) x === 'shadow' ? (r.shadow = true) : (r.methods = x.toUpperCase().split(','))
    rules.push(r)
  })
  return { rules, errors }
}
function route(rules, method, path) {
  const p = path.split(/[?#]/)[0] || '/'
  const trace = []
  for (const r of rules) {
    const okPath = r.re.test(p), okM = !r.methods || r.methods.includes(method)
    trace.push({ r, okPath, okM, hit: okPath && okM })
    if (okPath && okM) return { hit: r, trace }
  }
  return { hit: null, trace }
}

/* ---------- hero platform: each tile is a route; click cycles its lane, the route map below follows ---------- */
const TILES = [
  ['/search', '/search', '/search*'], ['/export', '/export/orders', '/export/*', 'GET'], ['/api/v2/products', '/api/v2/products', '/api/v2/*'], ['/webhooks', '/webhooks/stripe', '/webhooks/*', 'POST'],
  ['/shop', '/shop/desk-lamp', '/shop/*'], ['/login', '/login', '/login', 'POST'], ['/cart', '/cart/add', '/cart*', 'POST'], ['/lane/rust/ping', '/lane/rust/ping', '/lane/rust/ping'],
].map(([label, sample, pattern, method = 'GET'], i) => ({ label, sample, pattern, method, i, lane: 'php', gx: .3 + (i % 2) * 3.1, gy: .4 + Math.floor(i / 2) * 1.3 }))
const platEl = $('#plat'), tip = $('#ptip'), rtEl = $('#rt'), NEXT = { php: 'rust', rust: 'go', go: 'php' }
const tileOpts = t => ({ gx: t.gx, gy: t.gy, w: 2.6, d: 1, s: 50, ox: 254, oy: 20, label: t.label, lane: t.lane, attrs: ` data-i="${t.i}" tabindex="0" role="button" aria-label="${t.label}: ${t.lane} lane. Press to move to ${NEXT[t.lane]}" style="--n:${t.i}"` })
platEl.innerHTML = platform({ cols: 5.9, rows: 5.6, s: 50, ox: 254, oy: 20, thick: 14 }) + scene(TILES.map(tileOpts))
if (!reduced) { platEl.classList.add('pre'); new IntersectionObserver((e, o) => { if (e[0].isIntersecting) { platEl.classList.remove('pre'); platEl.classList.add('build'); setTimeout(() => platEl.classList.remove('build'), 1800); o.disconnect() } }, { threshold: .2 }).observe(platEl) }
const tileEl = t => platEl.querySelector(`.tile[data-i="${t.i}"]`)
function setLane(t, lane, pop) {
  if (t.lane === lane) return
  t.lane = lane
  const old = tileEl(t), tmp = document.createElementNS(NS, 'g'); tmp.innerHTML = tile({ ...tileOpts(t), cls: pop && !reduced ? 'pop' : '' })
  old.replaceWith(tmp.firstChild)
}
const NS = 'http://www.w3.org/2000/svg'
function syncTiles(pop) { // map text -> tile lanes
  const { rules } = parseMap($('#map').value)
  for (const t of TILES) { const { hit } = route(rules, t.method, t.sample); setLane(t, hit ? hit.lane : 'php', pop) }
}
function cycle(t) { // tile -> map text
  const el = $('#map'), next = NEXT[t.lane], lines = el.value.split('\n')
  const at = lines.findIndex(l => l.replace(/#.*/, '').trim().split(/\s+/)[0] === t.pattern)
  if (next === 'php') { if (at >= 0) lines.splice(at, 1) } else {
    const tail = t.method === 'POST' ? '  POST' : ''
    if (at >= 0) lines[at] = lines[at].replace(/^(\s*\S+\s+)(rust|go|php)/, `$1${next}`)
    else lines.push(`${t.pattern}  ${next}${tail}`)
  }
  el.value = lines.join('\n').replace(/\n+$/, ''); el.dispatchEvent(new Event('input', { bubbles: true }))
}
platEl.addEventListener('click', e => { const g = e.target.closest('.tile'); if (g) cycle(TILES[g.dataset.i]) })
platEl.addEventListener('keydown', e => { const g = e.target.closest('.tile'); if (g && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); cycle(TILES[g.dataset.i]) } })
function showTip(g) {
  const t = TILES[g.dataset.i], { rules } = parseMap($('#map').value), { hit } = route(rules, t.method, t.sample)
  tip.innerHTML = `<b>${esc(t.method)} ${esc(t.sample)}</b><span class="tag ${t.lane}">${t.lane}</span><small>${hit ? `${esc(hit.path)}${hit.methods ? ' [' + hit.methods.join(',') + ']' : ''}${hit.shadow ? ' shadow' : ''} · line ${hit.line}` : 'no rule · PHP fallback'}</small><em>click: ${t.lane} → ${NEXT[t.lane]}</em>`
  const r = g.getBoundingClientRect(), w = $('#plat-wrap').getBoundingClientRect()
  tip.hidden = false; tip.style.left = Math.min(Math.max(r.left - w.left + r.width / 2, 100), w.width - 100) + 'px'; tip.style.top = (r.top - w.top - 6) + 'px'
}
platEl.addEventListener('pointerover', e => { const g = e.target.closest('.tile'); g ? showTip(g) : (tip.hidden = true) })
platEl.addEventListener('pointerleave', () => (tip.hidden = true))
platEl.addEventListener('focusin', e => { const g = e.target.closest('.tile'); if (g) showTip(g) }); platEl.addEventListener('focusout', () => (tip.hidden = true))

// ambient traffic: a request lands on its tile (port flashes, tile lifts) and is logged below
const STREAM = [['GET', '/search?q=lamp'], ['GET', '/shop/desk-lamp'], ['GET', '/export/orders'], ['POST', '/cart/add'], ['GET', '/api/v2/products'], ['GET', '/search?q=desk'], ['POST', '/webhooks/stripe'], ['POST', '/login']]
let routed = 0
function tick(i) {
  const [m, p] = STREAM[i % STREAM.length], { rules } = parseMap($('#map').value), { hit } = route(rules, m, p), lane = hit ? hit.lane : 'php'
  const t = TILES.find(x => x.method === m && x.sample.split('?')[0].startsWith(x.pattern.replace('*', '')) && p.startsWith(x.pattern.replace('*', '')))
  if (t) { const g = tileEl(t); g.classList.remove('hit'); void g.getBoundingClientRect(); g.classList.add('hit'); setTimeout(() => g.classList.remove('hit'), 1100) }
  const li = document.createElement('li'); li.className = 'new'
  li.innerHTML = `<span class="dot ${lane}"></span><span class="m">${m}</span><span>${esc(p)}</span><span class="tag ${lane}">${lane}</span><b>${hit && hit.shadow ? '<span class="tag shadow">+php</span>' : ''}</b>`
  rtEl.prepend(li); setTimeout(() => li.classList.remove('new'), 900)
  while (rtEl.children.length > 5) rtEl.lastChild.remove()
  $('#rt-count').textContent = `${++routed} routed`
}
if (reduced) { for (let i = 4; i >= 0; i--) tick(i) } else {
  let i = 0, vis = true
  const loop = () => { if (vis && !document.hidden) tick(i++); setTimeout(loop, 1700) }
  new IntersectionObserver(e => (vis = e[0].isIntersecting)).observe($('#router'))
  tick(i++); setTimeout(loop, 1700)
}

/* ---------- playground ---------- */
const mapEl = $('#map'), pathEl = $('#path'), methEl = $('#meth')
mapEl.value = `# first match wins; PHP is the fallback
/search*     rust
/export/*    go    GET,POST
/api/v2/*    rust  shadow
/webhooks/*  go    POST`
const SAMPLES = [['GET', '/search?q=lamp'], ['GET', '/export/orders.csv'], ['PUT', '/export/orders'], ['POST', '/webhooks/stripe'], ['GET', '/api/v2/products'], ['GET', '/shop/desk-lamp'], ['POST', '/login']]
$('#chips').innerHTML = SAMPLES.map(([m, p], i) => `<button data-i="${i}">${m} ${esc(p)}</button>`).join('')
$('#chips').addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; const [m, p] = SAMPLES[b.dataset.i]; methEl.value = m; pathEl.value = p; render() })
function render() {
  const { rules, errors } = parseMap(mapEl.value), m = methEl.value, p = pathEl.value.trim() || '/'
  const err = $('#pg-err'); err.hidden = !errors.length; err.textContent = errors.join(' · ')
  $('#pg-rules').textContent = `${rules.length} rule${rules.length === 1 ? '' : 's'}`
  const { hit, trace } = route(rules, m, p), lane = hit ? hit.lane : 'php'
  $('#verdict').innerHTML = `<span class="dot ${lane}"></span><div><span class="big" style="color:var(--lane-${lane})">${lane}</span><small>${m} ${esc(p.split(/[?#]/)[0])} ${hit ? `· rule on line ${hit.line}` : '· no rule matched, PHP fallback'}${hit && hit.shadow ? (['GET', 'HEAD'].includes(m) ? ' · sampled replay to php, diffed' : ' · shadow skipped: only GET/HEAD are replayed') : ''}</small></div>`
  $('#trace').innerHTML = trace.map(t => `<li class="${t.hit ? 'hit' : ''}"><span>${t.hit ? '✓' : '·'}</span><span>${esc(t.r.path)}${t.r.methods ? ' [' + t.r.methods.join(',') + ']' : ''}</span><span class="tag ${t.r.lane}">${t.r.lane}</span></li>`).join('')
    + (hit ? '' : `<li class="hit"><span>✓</span><span>fallback</span><span class="tag php">php</span></li>`)
  + trace.filter(t => !t.hit && t.okPath && !t.okM).map(t => `<li class="skip2"><span></span><span>${esc(t.r.path)} matched path, not method ${m}</span><span></span></li>`).join('')
}
;[mapEl, pathEl, methEl].forEach(e => e.addEventListener('input', render)); render()
mapEl.addEventListener('input', () => syncTiles(true)); syncTiles(false)

/* ---------- tabs: code examples ---------- */
function tabbed(box) {
  const tabs = $$('[role=tab]', box)
  function pick(i) {
    tabs.forEach((t, j) => { t.setAttribute('aria-selected', i === j); t.tabIndex = i === j ? 0 : -1; $('#' + t.getAttribute('aria-controls')).hidden = i !== j })
    tabs[i].focus()
  }
  tabs.forEach((t, i) => { t.addEventListener('click', () => pick(i)); t.addEventListener('keydown', e => { const d = { ArrowRight: 1, ArrowLeft: -1 }[e.key]; if (d) { e.preventDefault(); pick((i + d + tabs.length) % tabs.length) } else if (e.key === 'Home') pick(0), e.preventDefault(); else if (e.key === 'End') pick(tabs.length - 1), e.preventDefault() }) })
}
tabbed($('#codebox'))

/* ---------- one choice of framework + lane language (the docs read the same two keys) ---------- */
const stored = k => { try { return localStorage.getItem(k) } catch { return null } }
const choice = { framework: stored('ls-framework'), lane: stored('ls-lane') }
function show() {
  const fw = APPS[choice.framework] ? choice.framework : 'laravel'
  let lane = LANG[choice.lane] ? choice.lane : 'rust'
  if (fw === 'laravel' && lane === 'php') lane = 'rust' // PHP is the app itself: show Rust, keep what was stored
  document.documentElement.dataset.framework = fw
  $(`input[name=fw][value=${fw}]`).checked = $(`input[name=lane][value=${lane}]`).checked = true
  $('input[name=lane][value=php]').disabled = fw === 'laravel'
  const [mapFile, map] = routeMap(fw, lane), [file, hl, code] = CODE[fw][lane]
  const text = { app: APPS[fw], lane: LANG[lane], map: mapFile }
  $$('[data-t]').forEach(e => (e.textContent = text[e.dataset.t]))
  $$('[data-only]').forEach(e => (e.hidden = (e.dataset.only === 'laravel') !== (fw === 'laravel')))
  $$('[data-docs]').forEach(a => (a.href = DOCS[fw]))
  $('#inst').textContent = INSTALL[fw]
  $('#needs').textContent = NEEDS[fw][lane]
  $('#run').innerHTML = steps(fw, lane).map(([title, cmd], i) => `<li><h3>${i + 1}. ${title}</h3><div class="shot"><pre data-hl="${title.startsWith('In ') ? 'php' : 'shell'}"><code id="run${i}">${esc(cmd)}</code></pre><button class="copy" data-copy="#run${i}">Copy</button></div></li>`).join('')
  $('#demo-cmd').textContent = DEMO[fw][0]
  $('#demo-note').textContent = `${DEMO[fw][1]} It runs every lane at once.`
  $('#t0').textContent = mapFile; $('#t1').textContent = file
  $('#c0 code').textContent = map
  $('#c0 pre').dataset.hl = fw === 'adonis' ? 'js' : fw === 'rails' ? 'ruby' : 'php'
  $('#c1 pre').dataset.hl = hl; $('#c1 code').textContent = code
}
$('#pick').addEventListener('change', e => {
  const key = e.target.name === 'fw' ? 'framework' : 'lane'
  choice[key] = e.target.value
  try { localStorage.setItem(`ls-${key}`, e.target.value) } catch {}
  show()
})
addEventListener('storage', e => { if (e.key === 'ls-framework' || e.key === 'ls-lane') { choice[e.key.slice(3)] = e.newValue; show() } }) // changed in another tab
show()

/* ---------- which lane works beside which origin ---------- */
// One row per origin. When a combination lands, add the lane to its origin's row: 'yes', or what it is limited to.
const READ = 'read-only session, CSRF check'
const BESIDE = {
  Laravel: { Rust: 'yes', Go: 'yes', Rails: READ, AdonisJS: READ },
  Rails: { Rust: 'yes', Go: 'yes', Laravel: READ, AdonisJS: READ },
  AdonisJS: { Rust: 'yes', Go: 'yes', Laravel: READ, Rails: READ },
}
const LANES = ['Rust', 'Go', 'Laravel', 'Rails', 'AdonisJS']
$('#beside').innerHTML = `<thead><tr><th scope="col">origin \\ lane</th>${LANES.map(l => `<th scope="col">${l}</th>`).join('')}</tr></thead><tbody>${Object.entries(BESIDE).map(([origin, can]) => `<tr><th scope="row">${origin}</th>${LANES.map(l => `<td>${can[l] || (l === origin ? '—' : 'not yet')}</td>`).join('')}</tr>`).join('')}</tbody>`

/* ---------- bench: show real results if the harness wrote them, else the measure-it-yourself block ---------- */
const found = Object.values(import.meta.glob('../../docs/bench/results.json', { eager: true, import: 'default' }))[0]
if (found) {
  const rows = (Array.isArray(found) ? found : found.results || found.rows || []).filter(r => r && typeof r === 'object')
  const meta = Array.isArray(found) ? {} : Object.fromEntries(Object.entries(found).filter(([, v]) => v === null || typeof v !== 'object'))
  $('#bench-h').textContent = 'Measured'
  $('#bench-p').innerHTML = 'From <code>docs/bench/results.json</code>, written by the bench harness. ' + Object.entries(meta).map(([k, v]) => `<code>${esc(k)}=${esc(v)}</code>`).join(' ')
  const cols = [...new Set(rows.flatMap(r => Object.keys(r).filter(k => typeof r[k] !== 'object')))]
  $('#bench-body').className = ''
  $('#bench-body').innerHTML = rows.length
    ? `<div class="tablewrap"><table><thead><tr>${cols.map(c => `<th>${esc(c)}</th>`).join('')}</tr></thead><tbody>${rows.map(r => `<tr>${cols.map(c => `<td>${esc(r[c] ?? '')}</td>`).join('')}</tr>`).join('')}</tbody></table></div>`
    : `<div class="frame"><pre class="jl">${esc(JSON.stringify(found, null, 2))}</pre></div>`
}

/* ---------- command bar ---------- */
const CMDS = [['Run it all', '#how'], ['Playground', '#playground'], ['Code', '#code'], ['Features', '#features'], ['Shadow migration', '#shadow'], ['Numbers', '#bench'], ['Lane comparison', '#lanes'], ['FAQ', '#faq'], ['Docs', '../docs/'], ['Live demo', '../demo/home'], ['GitHub', 'https://github.com/dply-io/laneshift'], ['Toggle theme', null]]
const dlg = $('#palette'), pq = $('#pq'), pl = $('#plist'); let sel = 0, shown = CMDS
function drawPal() {
  const q = pq.value.toLowerCase(); shown = CMDS.filter(c => c[0].toLowerCase().includes(q)); sel = Math.min(sel, Math.max(0, shown.length - 1))
  pl.innerHTML = shown.map((c, i) => `<li role="option"><a href="${c[1] || '#'}" data-i="${i}" aria-selected="${i === sel}">${esc(c[0])}<span>${c[1] ? (c[1][0] === '#' ? c[1] : '↗') : '◐'}</span></a></li>`).join('')
}
function go(c) { dlg.close(); if (!c) return toggleTheme(); if (c[1][0] === '#') location.hash = c[1]; else location.href = c[1] }
function openPal() { pq.value = ''; sel = 0; drawPal(); dlg.showModal(); pq.focus() }
document.documentElement.dataset.lshSearch = '' // the header's search opens this palette
$('#cmd').addEventListener('click', openPal)
addEventListener('keydown', e => {
  if (((e.metaKey || e.ctrlKey) && e.key === 'k') || (e.key === '/' && !/input|textarea|select/i.test(document.activeElement.tagName) && !dlg.open)) { e.preventDefault(); dlg.open ? dlg.close() : openPal() }
})
pq.addEventListener('input', () => { sel = 0; drawPal() })
pq.addEventListener('keydown', e => {
  if (e.key === 'ArrowDown') { sel = Math.min(sel + 1, shown.length - 1); drawPal(); e.preventDefault() }
  else if (e.key === 'ArrowUp') { sel = Math.max(sel - 1, 0); drawPal(); e.preventDefault() }
  else if (e.key === 'Enter' && shown[sel]) { e.preventDefault(); go(shown[sel]) }
})
pl.addEventListener('click', e => { const a = e.target.closest('a'); if (a) { e.preventDefault(); go(shown[a.dataset.i]) } })
dlg.addEventListener('click', e => { if (e.target === dlg) dlg.close() })

/* ---------- scroll reveals ---------- */
const io = new IntersectionObserver(es => es.forEach(e => { if (e.isIntersecting) { e.target.classList.remove('pre'); io.unobserve(e.target) } }), { threshold: .12 })
// a reload, back/forward or #anchor lands mid-page after this runs: hide nothing then
const freshTop = !location.hash && performance.getEntriesByType('navigation')[0]?.type === 'navigate'
if (freshTop) $$('.reveal').forEach(el => { if (el.getBoundingClientRect().top > innerHeight) { el.classList.add('pre'); io.observe(el) } })
