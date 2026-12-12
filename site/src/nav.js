/* Mega-menu: content is data, behaviour is ~80 lines. Docs links are the pages that exist under docs/ (vitepress, cleanUrls). */
import { emblem, NAV_ICON } from './art.js'
const D = '../docs/'
const ICONS = {
  route: 'M3 5h5l4 5h5M3 10h5M3 15h5l4-5', proxy: 'M2 10h5M13 10h5M7 5h6v10H7z', health: 'M2 10h4l2-5 3 10 2-5h5',
  key: 'M8 13a4 4 0 1 1 3.5-2.2L17 11v3h-2v2h-2v-2h-1.5', shield: 'M10 2l7 3v5c0 4-3 7-7 8-4-1-7-4-7-8V5z',
  db: 'M4 5c0-1.5 3-2.5 6-2.5s6 1 6 2.5-3 2.5-6 2.5S4 6.5 4 5zM4 5v10c0 1.5 3 2.5 6 2.5s6-1 6-2.5V5M4 10c0 1.5 3 2.5 6 2.5s6-1 6-2.5',
  gauge: 'M3 14a7 7 0 1 1 14 0M10 14l3-5', flag: 'M5 18V3M5 4h10l-2 3.5 2 3.5H5', queue: 'M3 5h14M3 10h14M3 15h9',
  models: 'M4 4h12v12H4zM4 8h12M8 8v8', term: 'M3 4h14v12H3zM6 8l3 2-3 2M11 13h3', spark: 'M10 2l1.8 5.2L17 9l-5.2 1.8L10 16l-1.8-5.2L3 9l5.2-1.8z',
  layers: 'M10 3l7 4-7 4-7-4zM3 11l7 4 7-4', doctor: 'M8 3h4v5h5v4h-5v5H8v-5H3V8h5z', trace: 'M3 16l4-7 4 4 6-9',
  shadow: 'M3 3h9v9H3zM8 8h9v9H8z', bench: 'M4 16V9M9 16V4M14 16v-5', stream: 'M2 7c3 0 3 3 6 3s3-3 6-3 2 1 4 1M2 14c3 0 3-3 6-3s3 3 6 3',
  book: 'M4 3h9a3 3 0 0 1 3 3v11H7a3 3 0 0 1-3-3zM4 14a3 3 0 0 1 3-3h9', bolt: 'M11 2L4 11h5l-1 7 7-9h-5z',
  nodes: 'M5 5h3v3H5zM12 12h3v3h-3zM6.5 8v4.5H12', code: 'M7 6l-4 4 4 4M13 6l4 4-4 4', swap: 'M3 7h12l-3-3M17 13H5l3 3', warn: 'M10 3l8 14H2zM10 8v4M10 14.5v.5',
}
const ic = (n, c = '') => `<svg class="ic ${c}" viewBox="0 0 24 24" width="20" height="20" aria-hidden="true"><use href="./art/icons.svg#ls-${NAV_ICON[n]}"/></svg>`
const item = ([i, t, d, h, lane]) => `<a class="mm-card" href="${h}"${lane ? ` style="--c:var(--lane-${lane})"` : ''}>${ic(i)}<span><b>${t}</b><small>${d}</small></span></a>`
const group = (label, items) => `<div class="mm-group"><p class="mm-label">${label}</p>${items.map(item).join('')}</div>`

/* original isometric cube: three faces. s = edge in px, (x,y) = top vertex */
const cube = (x, y, s, c, o = 1) => { const w = s * .87, h = s * .5
  return `<g style="color:${c}" opacity="${o}"><path d="M${x} ${y}l${w} ${h}l-${w} ${h}l-${w}-${h}z" fill="currentColor" fill-opacity=".9"/><path d="M${x - w} ${y + h}l${w} ${h}v${s}l-${w}-${h}z" fill="currentColor" fill-opacity=".28"/><path d="M${x + w} ${y + h}l-${w} ${h}v${s}l${w}-${h}z" fill="currentColor" fill-opacity=".5"/></g>` }

const FEATURED = `<a class="mm-feat" href="#playground">
<svg viewBox="0 0 260 150" role="img" aria-label="Animated route diagram: one request enters the proxy and is sent to the Rust, Go or PHP lane">
 <g fill="none" stroke-width="1.5"><path class="flow" d="M44 75H104" stroke="var(--signal)"/>
 <path class="flow" d="M132 75C160 75 160 28 190 28H216" stroke="var(--lane-rust)"/><path class="flow" d="M132 75H216" stroke="var(--lane-go)"/><path class="flow" d="M132 75C160 75 160 122 190 122H216" stroke="var(--lane-php)"/></g>
 ${cube(30, 62, 12, 'var(--foreground)', .8)}${cube(118, 56, 14, 'var(--signal)')}
 <circle class="halo" cx="118" cy="70" r="20" fill="none" stroke="var(--signal)"/>
 ${cube(230, 14, 12, 'var(--lane-rust)')}${cube(230, 61, 12, 'var(--lane-go)')}${cube(230, 108, 12, 'var(--lane-php)')}
</svg>
<b>Route map playground</b><small>Paste a route map, type a path, see which lane wins. First match, PHP fallback.</small><span class="mm-go">Try it <i aria-hidden="true">→</i></span></a>`

const FEATURES = `${FEATURED}<div class="mm-cols">${
  group('Routing &amp; proxy', [['route', 'Route map', 'Paths and methods to lanes, first match wins.', D + 'features/route-map'], ['proxy', 'Proxy rules', 'Binary, Caddy, Nginx or Traefik.', D + 'features/proxy'], ['health', 'Health contract', 'What every lane must answer.', D + 'features/health'], ['stream', 'Streaming', 'SSE flushed per write, websockets tunnelled.', D + 'features/proxy']])}${
  group('Auth &amp; state', [['key', 'Sessions &amp; CSRF', 'Reads Laravel cookies and verifies tokens.', D + 'features/sessions'], ['shield', 'Sanctum', 'Bearer tokens resolved in any lane.', D + 'features/sessions'], ['db', 'Cache + locks', 'Same keys, same lock protocol.', D + 'features/cache'], ['gauge', 'Rate limiting', 'One counter shared with Laravel.', D + 'features/cache'], ['flag', 'Flags + maintenance', 'Shared flags, one maintenance switch.', D + 'features/cache']])}${
  `<div class="mm-stack">${group('Types &amp; tooling', [['models', 'Model import', 'Eloquent to Rust and Go structs.', D + 'features/models'], ['term', 'make:lane', 'Scaffold a lane in one command.', D + 'features/scaffolding'], ['spark', 'suggest', 'Which routes to move first.', D + 'reference/commands'], ['layers', 'compose', 'Run PHP and lanes together.', D + 'reference/commands'], ['doctor', 'doctor', 'Audit your setup.', D + 'features/doctor']])}${group('Jobs', [['queue', 'Queue bridge', 'Push and consume Laravel jobs.', D + 'features/queue']])}</div>`}${
  group('Observability', [['trace', 'Tracing', 'Request id and W3C traceparent.', D + 'features/proxy'], ['shadow', 'Shadow requests', 'Replay GETs on PHP and diff.', D + 'features/shadow'], ['bench', 'Benchmarks', 'Measured, not claimed.', '#bench']])}</div>`

const DOCS = `<div class="mm-cols docs">${
  group('Start', [['bolt', 'Quick start', 'Install, route one path, ship.', D + 'quick-start'], ['nodes', 'Concepts', 'Lanes, route map, the contract.', D + 'concepts']])}${
  group('Reference', [['code', 'Rust API', 'Session, cache, queue, models.', D + 'reference/rust'], ['code', 'Go API', 'The same surface in Go.', D + 'reference/go'], ['term', 'Command reference', 'Every artisan and proxy flag.', D + 'reference/commands']])}${
  group('Guides', [['swap', 'Migration guide', 'Move a route without a big bang.', D + 'migration'], ['book', 'Compatibility', 'What matches Laravel, and gotchas.', D + 'compatibility'], ['warn', 'Troubleshooting', 'When a lane does not answer.', D + 'troubleshooting']])}</div>
<div class="mm-feat static"><svg viewBox="0 0 260 150" aria-hidden="true">${cube(130, 20, 20, 'var(--signal)')}${cube(88, 70, 20, 'var(--lane-rust)', .9)}${cube(172, 70, 20, 'var(--lane-go)', .9)}<path class="flow" d="M130 62v10M104 90h-4M156 90h4" stroke="var(--signal)" fill="none"/></svg>
<b>Start in three commands</b><code>composer config repositories.laneshift git https://github.com/dply-io/laneshift</code><code>composer require dply-io/laneshift:dev-main</code><code>php artisan laneshift:install</code><a class="mm-go" href="${D}quick-start">Quick start <i aria-hidden="true">→</i></a></div>`

/* Demo panel: the shared renderer (site/public/shared/demo-menu.js, data from demo/config/demo-pages.php); until it loads, one plain link */
const DEMO_FALLBACK = `<a class="mm-feat" href="../demo/home"><b>Demo hub</b><small>Every demo page, with the lane that answers it.</small><span class="mm-go">Open the hub <i aria-hidden="true">→</i></span></a>`
const loadDemoMenu = () => { const box = document.querySelector('#mm-demo .mm-in'); if (!box) return
  const s = document.createElement('script'); s.src = new URL('../shared/demo-menu.js', location.href).href
  s.onload = async () => { try { const m = window.LSDemoMenu, d = await m.data(); await Promise.all([m.css(), m.sprite()]); box.innerHTML = m.inner(d); m.wireServeAll(box) } catch {} }
  document.head.append(s) }

const LANES = [
  ['rust', 'Rust', 'CPU-bound and latency-sensitive: search, parsing, serialization.', 'Session::load(&amp;req)?', D + 'reference/rust'],
  ['go', 'Go', 'I/O-heavy and streaming: exports, fan-out, webhooks.', 'LoadSession(r)', D + 'reference/go'],
  ['php', 'PHP', 'Everything else. Stays the fallback for every unmatched route.', "Cache::lock('x')", D + 'concepts'],
]
const lanes = stat => `<div class="mm-lanes">${LANES.map(([k, n, d, code, h]) => `<a class="mm-lane" href="${h}" style="--c:var(--lane-${k})">${emblem[k]}<span><b>${n} lane</b><small>${d}</small><code>${code}</code><em class="stat" data-lane="${k}">${stat[k] || 'measure it: oha'}</em></span></a>`).join('')}</div>
<div class="mm-foot"><a href="#lanes">Compare the lanes <i aria-hidden="true">→</i></a><a href="#how">How routing works <i aria-hidden="true">→</i></a></div>`

export function initNav(bench) {
  const stat = {}
  for (const r of bench?.results || []) if (r.via === 'proxy') stat[r.lane] = `${Math.round(r.rps).toLocaleString('en-US')} req/s · p50 ${r.latency_ms.p50.toFixed(2)} ms`
  const panels = { features: ['Features', FEATURES, 'wide'], lanes: ['Lanes', lanes(stat), ''], docs: ['Docs', DOCS, 'docs'], demo: ['Demo', DEMO_FALLBACK, 'wide dm'] }
  const list = document.getElementById('mm-list')
  list.innerHTML = Object.entries(panels).map(([k, [t, html, cls]]) => `<li class="mm-item"><button class="mm-top" type="button" aria-expanded="false" aria-controls="mm-${k}">${t}<svg class="chev" viewBox="0 0 10 6" width="10" height="6" aria-hidden="true"><path d="M1 1l4 4 4-4" fill="none" stroke="currentColor" stroke-width="1.5"/></svg></button><div class="mm-panel ${cls}" id="mm-${k}"><div class="wrap mm-in">${html}</div></div></li>`).join('')
    + `<li><a class="mm-top" href="#bench">Benchmarks</a></li><li class="mm-m"><a class="btn" href="https://github.com/dply-io/laneshift">GitHub ↗</a></li>`

  loadDemoMenu()
  const nav = document.getElementById('nav'), burger = document.getElementById('burger'), scrim = document.getElementById('mm-scrim')
  const items = [...list.querySelectorAll('.mm-item')], wide = matchMedia('(min-width:900px)')
  let timer, mobileOpen = false, quiet = false
  const refocus = el => { quiet = true; el.focus(); quiet = false } // Esc returns focus without reopening
  const btn = li => li.querySelector('.mm-top')
  const set = (li, on) => { li.classList.toggle('open', on); btn(li).setAttribute('aria-expanded', on); if (!on) delete li.dataset.pin }
  const closeAll = except => { items.forEach(li => li !== except && set(li, false)); scrim.classList.toggle('on', !!except && wide.matches) }
  const show = li => { clearTimeout(timer); closeAll(li); set(li, true); scrim.classList.add('on') }
  const setMobile = on => { mobileOpen = on; document.body.classList.toggle('mm-open', on); burger.setAttribute('aria-expanded', on); if (!on) closeAll() }
  burger.addEventListener('click', () => setMobile(!mobileOpen))
  addEventListener('scroll', () => nav.classList.toggle('scrolled', scrollY > 4), { passive: true }); nav.classList.toggle('scrolled', scrollY > 4)
  wide.addEventListener('change', () => { setMobile(false); closeAll() })

  items.forEach(li => {
    const b = btn(li), panel = li.querySelector('.mm-panel'), links = () => [...panel.querySelectorAll('a')]
    li.addEventListener('pointerenter', e => { if (wide.matches && e.pointerType === 'mouse') { clearTimeout(timer); timer = setTimeout(() => show(li), 90) } })
    li.addEventListener('pointerleave', e => { if (wide.matches && e.pointerType === 'mouse' && !li.dataset.pin) { clearTimeout(timer); timer = setTimeout(() => closeAll(), 160) } })
    b.addEventListener('click', () => {
      if (!wide.matches) return set(li, !li.classList.contains('open')) // accordion
      if (li.classList.contains('open') && !li.dataset.pin) li.dataset.pin = 1 // opened by hover: a click pins it
      else if (li.classList.contains('open')) closeAll(); else { show(li); li.dataset.pin = 1 }
    })
    b.addEventListener('focus', () => { if (!quiet && wide.matches && b.matches(':focus-visible')) show(li) })
    b.addEventListener('keydown', e => {
      const i = items.indexOf(li)
      if (e.key === 'ArrowDown' && wide.matches) { e.preventDefault(); show(li); links()[0].focus() }
      else if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') { const t = [...list.querySelectorAll('.mm-top')], j = t.indexOf(b) + (e.key === 'ArrowRight' ? 1 : -1); if (wide.matches && t[j]) { e.preventDefault(); t[j].focus() } }
    })
    panel.addEventListener('keydown', e => {
      const l = links(), i = l.indexOf(document.activeElement)
      if (e.key === 'ArrowDown' || e.key === 'ArrowRight') { e.preventDefault(); l[(i + 1) % l.length].focus() }
      else if (e.key === 'ArrowUp' || e.key === 'ArrowLeft') { e.preventDefault(); l[(i - 1 + l.length) % l.length].focus() }
      else if (e.key === 'Home') { e.preventDefault(); l[0].focus() } else if (e.key === 'End') { e.preventDefault(); l.at(-1).focus() }
    })
  })
  nav.addEventListener('focusout', e => { if (wide.matches && !nav.contains(e.relatedTarget)) closeAll() })
  nav.addEventListener('click', e => { if (e.target.closest('.mm-panel a, .mm-list a') && (closeAll(), mobileOpen)) setMobile(false) })
  addEventListener('keydown', e => {
    if (e.key !== 'Escape') return
    const open = items.find(li => li.classList.contains('open'))
    if (open) { closeAll(); if (wide.matches || nav.contains(document.activeElement)) refocus(btn(open)) }
    if (mobileOpen) { setMobile(false); burger.focus() }
  })
  document.addEventListener('pointerdown', e => { if (!nav.contains(e.target)) closeAll() })
  scrim.addEventListener('click', () => closeAll())
}
