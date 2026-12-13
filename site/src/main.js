import './style.css'
import './iso.css'
import { APPS, LANES as LANG, DOCS, NEEDS, steps } from './stacks.js'
import { tile, scene, platform } from './iso.js'

const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const esc = s => String(s).replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]))

$('#theme').addEventListener('click', () => {
  const el = document.documentElement
  const dark = (el.dataset.theme || (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark')) === 'dark'
  el.dataset.theme = dark ? 'light' : 'dark'
  try { localStorage.setItem('vitepress-theme-appearance', el.dataset.theme) } catch {}
})

addEventListener('click', async e => {
  const b = e.target.closest('[data-copy]'); if (!b) return
  try { await navigator.clipboard.writeText($(b.dataset.copy).textContent); b.textContent = 'Copied' } catch { b.textContent = '⌘C' }
  setTimeout(() => (b.textContent = 'Copy'), 1500)
})

/* ---------- route diagram: each tile is a route; a click moves it between your app (grey) and the lane ---------- */
const TILES = ['/search', '/export', '/api/v2/products', '/webhooks', '/shop', '/feed', '/reports', '/admin']
  .map((label, i) => ({ label, i, moved: i < 3, gx: .3 + (i % 2) * 3.1, gy: .4 + Math.floor(i / 2) * 1.3 }))
const plat = $('#plat'), reduced = matchMedia('(prefers-reduced-motion: reduce)').matches
let lane = 'rust'
const opts = t => ({
  gx: t.gx, gy: t.gy, w: 2.6, d: 1, s: 50, ox: 254, oy: 20, label: t.label, lane: t.moved ? lane : 'none',
  attrs: ` data-i="${t.i}" tabindex="0" role="button" aria-pressed="${t.moved}" aria-label="${t.label}: ${t.moved ? LANG[lane] : 'your app'}" style="--n:${t.i}"`,
})
const draw = () => (plat.innerHTML = platform({ cols: 5.9, rows: 5.6, s: 50, ox: 254, oy: 20, thick: 14 }) + scene(TILES.map(opts)))
function move(g) {
  const t = TILES[g.dataset.i]; t.moved = !t.moved
  const tmp = document.createElementNS('http://www.w3.org/2000/svg', 'g')
  tmp.innerHTML = tile({ ...opts(t), cls: reduced ? '' : 'pop' })
  g.replaceWith(tmp.firstChild)
  plat.querySelector(`.tile[data-i="${t.i}"]`).focus({ preventScroll: true })
}
plat.addEventListener('click', e => { const g = e.target.closest('.tile'); if (g) move(g) })
plat.addEventListener('keydown', e => { const g = e.target.closest('.tile'); if (g && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); move(g) } })

/* ---------- one choice of app + lane (the docs read the same two keys) ---------- */
const stored = k => { try { return localStorage.getItem(k) } catch { return null } }
const choice = { framework: stored('ls-framework'), lane: stored('ls-lane') }
function show() {
  const fw = APPS[choice.framework] ? choice.framework : 'laravel'
  lane = LANG[choice.lane] ? choice.lane : 'rust'
  if (fw === 'laravel' && lane === 'php') lane = 'rust' // PHP is the app itself: show Rust, keep what was stored
  $(`input[name=fw][value=${fw}]`).checked = $(`input[name=lane][value=${lane}]`).checked = true
  const php = $('input[name=lane][value=php]')
  php.disabled = fw === 'laravel'
  php.parentNode.title = php.disabled ? 'Your Laravel app is already PHP' : ''
  const text = { app: APPS[fw], lane: LANG[lane] }
  $$('[data-t]').forEach(e => (e.textContent = text[e.dataset.t]))
  $$('[data-docs]').forEach(a => (a.href = DOCS[fw]))
  $('#needs').textContent = NEEDS[fw][lane]
  $('#run').innerHTML = steps(fw, lane).map(([title, cmd], i) => `<li><h3>${i + 1}. ${title}</h3><div class="shot"><pre data-hl="${title.startsWith('In ') ? 'php' : 'shell'}"><code id="run${i}">${esc(cmd)}</code></pre><button class="copy" data-copy="#run${i}">Copy</button></div></li>`).join('')
  draw()
}
$('#pick').addEventListener('change', e => {
  const key = e.target.name === 'fw' ? 'framework' : 'lane'
  choice[key] = e.target.value
  try { localStorage.setItem(`ls-${key}`, e.target.value) } catch {}
  show()
})
addEventListener('storage', e => { if (e.key === 'ls-framework' || e.key === 'ls-lane') { choice[e.key.slice(3)] = e.newValue; show() } }) // changed in another tab
show()
if (!reduced) { plat.classList.add('build'); setTimeout(() => plat.classList.remove('build'), 1800) }

/* ---------- what works: one row per app. When a combination lands, add the lane to its app's row: 'yes', or its limit. ---------- */
const READ = 'read-only session, CSRF check'
const BESIDE = {
  Laravel: { Rust: 'yes', Go: 'yes', Rails: READ, AdonisJS: READ },
  Rails: { Rust: 'yes', Go: 'yes', Laravel: READ, AdonisJS: READ },
  AdonisJS: { Rust: 'yes', Go: 'yes', Laravel: READ, Rails: READ },
}
const LANES = ['Rust', 'Go', 'Laravel', 'Rails', 'AdonisJS']
$('#beside').innerHTML = `<thead><tr><th scope="col">your app \\ lane</th>${LANES.map(l => `<th scope="col">${l}</th>`).join('')}</tr></thead><tbody>${Object.entries(BESIDE).map(([app, can]) => `<tr><th scope="row">${app}</th>${LANES.map(l => `<td>${can[l] || (l === app ? '—' : 'not yet')}</td>`).join('')}</tr>`).join('')}</tbody>`
