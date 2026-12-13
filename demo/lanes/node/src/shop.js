// /shop, /cart, /checkout and /order/{id}, rendered here: the same markup as the Blade views (demo/render-pages.md).
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { DEMO, LANE } from './env.js'
import { sessionOf, userOf, cartOf } from './laravel.js'
import { db, products, like } from './db.js'
import { escape as e, urlencode } from './html.js'
import { boot } from './pages.js'

const PREFIX = `/lane/${LANE}`
const PER_PAGE = 12

/** Lane::query(): fixed order tag, q, page; empty values and page 1 dropped. */
export function query(tag, q, page) {
  const out = []
  if (tag) out.push(`tag=${urlencode(tag)}`)
  if (q) out.push(`q=${urlencode(q)}`)
  if (page > 1) out.push(`page=${page}`)
  return out.length ? `?${out.join('&')}` : ''
}

const prefix = (request) => (request.url().startsWith(`${PREFIX}/`) ? PREFIX : '')
const token = (csrf) => `<input type="hidden" name="_token" value="${csrf}" autocomplete="off">`
const money = (cents) => `${Math.floor(cents / 100)}.${String(cents % 100).padStart(2, '0')}`

// The one shared header, with this visitor's account block where <!--acct--> is.
const [head, , tail] = readFileSync(path.join(DEMO, '../site/public/shared/header.html'), 'utf8').split(/<!--\/?acct-->/)

async function render(ctx, started, title, sw, content) {
  const { request, response } = ctx
  const session = await sessionOf(request)
  const csrf = e(session?.csrfToken ?? '')
  const email = userOf(session)?.email
  const count = cartOf(session).reduce((n, [, qty]) => n + qty, 0)
  const account = `${email
    ? `<span class="who-am-i">${e(email)}</span>
<form method="post" action="/logout">${token(csrf)} <button class="lsh-btn logout" type="submit">log out</button></form>
`
    : `<a class="lsh-btn logout" href="/login">log in</a>
`}<a class="lsh-btn logout" href="${prefix(request)}/shop">Shop</a>
<a class="lsh-btn logout" href="${prefix(request)}/cart">Cart${count > 0 ? ` (${count})` : ''}</a>`
  const pills = ['php', 'rust', 'go'].map((l) => `<a class="pill ${l}" data-lane="${l}" href="/lane/${l}${e(sw)}">${l}</a>`).join('')
  const badge = `<span class="badge ${LANE}">${LANE}</span>`
  const html = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="csrf-token" content="${csrf}">
<meta name="color-scheme" content="dark light">
<title>${e(title)} · laneshift</title>
<script>document.documentElement.classList.add('js');try{var t=localStorage.getItem('vitepress-theme-appearance');if(t==='light'||t==='dark')document.documentElement.dataset.theme=t}catch(e){}</script>
<link rel="stylesheet" href="/demo/demo.css">
<link rel="stylesheet" href="/shared/header.css">
<link rel="stylesheet" href="/shared/highlight.css">
</head>
<body>
<a class="skip" href="#main">Skip to content</a>
${head}${account}${tail}
<main id="main">
${content({ csrf, badge, p: prefix(request) })}
</main>
<footer class="statusbar" role="status" aria-label="Lane and timing">
  <div class="statusbar-in">
    <span title="Lane that rendered this page"><span class="badge ${LANE}" id="sb-lane">${LANE}</span> <span class="hide-s">built this page</span></span>
    <span class="pills" role="group" aria-label="Render this page with"><span class="hide-s mut">switch to</span>${pills}</span>
    <span title="Time until the first byte of this page arrived: proxy hop plus the lane building the page">first byte <b class="ms" id="sb-ttfb">…</b></span>
    <span class="hide-s" title="Time until the page and all its files finished loading">fully loaded <b class="ms" id="sb-load">…</b></span>
    <span class="hide-s" id="sb-hist" title="Your last 5 loads of this page per lane: first byte (server render)"></span>
    <button type="button" class="alt cmp-btn" id="sb-help" aria-expanded="false" aria-controls="sb-explain" title="What do these numbers mean?">?</button>
    <button type="button" class="alt cmp-btn" id="cmp-btn" aria-expanded="false" aria-controls="cmp">Compare</button>
    <span id="sb-last" class="push" aria-live="polite"><span class="mut">no lane calls yet</span></span>
    <span class="hide-s"><kbd>t</kbd> theme</span>
  </div>
  <div class="cmp" id="cmp" hidden data-path="${e(sw)}">
    <div class="cmp-head"><b>Same page, every lane</b> <span class="mut">fetched 3 warm-up + 20 timed times per lane from this browser; dev machine, includes proxy hop; no caching</span></div>
    <div class="cmp-body" id="cmp-body"><span class="mut">press Compare</span></div>
  </div>
  <div class="sb-explain" id="sb-explain" hidden>
    <b>Reading the bar</b>
    <dl>
      <dt><span class="badge php">lane</span> built this page</dt><dd>Which lane rendered the HTML you are looking at. Use <i>switch to</i> to render the same page with another lane.</dd>
      <dt>first byte</dt><dd>Milliseconds from your browser asking for this page until the first byte came back (proxy hop + the lane building the page).</dd>
      <dt>fully loaded</dt><dd>Milliseconds until the page and its CSS, JS and images had all finished.</dd>
      <dt>php 17 <i>(14)</i> 33 <i>(22)</i> …</dt><dd>Your last 5 loads of this page with that lane, oldest first. The big number is the first byte; the small one in brackets is how long the lane itself spent rendering (the <code>Server-Timing: render</code> header). The gap between them is the network and the proxy. A dash means that lane has not been tried yet: click its pill.</dd>
      <dt>last call</dt><dd>The most recent API request this page made: which lane answered it and how long it took.</dd>
    </dl>
  </div>
</footer>
<script src="/demo/demo.js"></script>
<script src="/shared/header.js" defer></script>
<script src="/shared/highlight.js" defer></script>
</body></html>`
  response
    .header('content-type', 'text/html; charset=UTF-8')
    .header('cache-control', 'no-store')
    .header('x-served-by', LANE)
    .header('server-timing', `render;dur=${(performance.now() - started).toFixed(2)}`)
  return response.send(html)
}

const params = (request) => new URL(request.url(true), 'http://lane').searchParams
const page = (value) => Math.max(1, Number.parseInt(value, 10) || 1)

export async function shopIndex(ctx) {
  const started = performance.now()
  if (await boot(ctx)) return
  const input = params(ctx.request)
  const tag = (input.get('tag') ?? '').trim()
  const q = (input.get('q') ?? '').trim()
  const where = []
  const args = []
  if (tag) where.push('tags LIKE ?'), args.push(`%"${tag}"%`) // LIKE wildcards in a tag are not escaped in PHP either
  if (q) where.push(`(name LIKE ? ESCAPE '\\' OR description LIKE ? ESCAPE '\\')`), args.push(like(q), like(q))
  const sql = where.length ? `WHERE ${where.join(' AND ')} ` : ''
  const total = db.prepare(`SELECT COUNT(*) AS n FROM products ${sql}`).get(...args).n
  const current = page(input.get('page'))
  const last = Math.max(1, Math.ceil(total / PER_PAGE))
  const list = products(`${sql}ORDER BY name LIMIT ? OFFSET ?`, ...args, PER_PAGE, (current - 1) * PER_PAGE)
  return render(ctx, started, 'Shop', `/shop${query(tag, q, current)}`, ({ csrf, badge, p }) => {
    const href = (t, search, n) => e(`${p}/shop${query(t, search, n)}`)
    const cards = list.map((x) => `<div class="card"><a href="${p}/shop/${e(x.slug)}"><strong>${e(x.name)}</strong></a><br>
<span class="mut">$${x.price} · ${x.stock} in stock</span><br>
${x.tags.map((t) => `<a class="badge" href="${href(t, '', 1)}">${e(t)}</a> `).join('')}
<form method="post" action="/cart/add" class="row">${token(csrf)}<input type="hidden" name="product_id" value="${x.id}"><button>Add to cart</button></form></div>
`).join('')
    return `<h1>Shop ${badge}</h1>
<p class="lead">Rendered by AdonisJS. Add things to the cart, then see the same cart from the Rust and Go lanes on the <a href="/demo/session">session page</a>.</p>
${tag || q ? `<p class="mut">Showing ${q ? `“${e(q)}”` : ''} ${tag ? `tagged ${e(tag)}` : ''} · <a href="${p}/shop">clear</a></p>` : ''}
<form method="get" action="${p}/shop" class="row" role="search">${tag ? `<input type="hidden" name="tag" value="${e(tag)}">` : ''}<input name="q" value="${e(q)}" placeholder="Search products" aria-label="Search products"><button class="alt">Search</button></form>
<div class="grid">
${cards}</div>
${last > 1 ? `<nav class="pager row" aria-label="Pages">${current > 1 ? `<a class="btn alt" href="${href(tag, q, current - 1)}">‹ prev</a>` : ''}<span class="mut">page ${current} of ${last}</span>${current < last ? `<a class="btn alt" href="${href(tag, q, current + 1)}">next ›</a>` : ''}</nav>` : ''}`
  })
}

export async function shopShow(ctx) {
  const started = performance.now()
  if (await boot(ctx)) return
  const [x] = products('WHERE slug = ? LIMIT 1', ctx.params.slug)
  if (!x) return ctx.response.status(503).send({ lane: LANE, error: 'no such product' }) // PHP says 404
  const input = params(ctx.request)
  const released = new Date(`${x.released}T00:00:00Z`).toLocaleDateString('en-US', { timeZone: 'UTC', month: 'short', day: 'numeric', year: 'numeric' })
  const sw = `/shop/${x.slug}${query(input.get('tag') ?? '', input.get('q') ?? '', page(input.get('page')))}`
  return render(ctx, started, x.name, sw, ({ csrf, p }) => `<h1>${e(x.name)}</h1><p class="lead">${e(x.description)}</p>
<p>$${x.price} · released ${released}</p>
<form method="post" action="/cart/add">${token(csrf)}<input type="hidden" name="product_id" value="${x.id}"><button>Add to cart</button></form>
<p><a href="${p}/shop">‹ back to the shop</a></p>`)
}

/** The session cart priced from the database, in integer cents. */
async function lines(ctx) {
  const qty = new Map(cartOf(await sessionOf(ctx.request)))
  if (!qty.size) return { rows: [], total: 0 }
  const rows = products(`WHERE id IN (${[...qty].map(() => '?').join(',')}) ORDER BY id`, ...qty.keys())
    .map((x) => ({ ...x, qty: qty.get(x.id), cents: qty.get(x.id) * Math.round(Number(x.price) * 100) }))
  return { rows, total: rows.reduce((n, r) => n + r.cents, 0) }
}

const empty = (p) => `<p class="mut">Empty. <a href="${p}/shop">Go shopping.</a></p>`

export async function cart(ctx) {
  const started = performance.now()
  if (await boot(ctx)) return
  const { rows } = await lines(ctx)
  return render(ctx, started, 'Cart', '/cart', ({ csrf, badge, p }) => `<h1>Cart ${badge}</h1>
${rows.map((r) => `<div class="card">${r.qty} × ${e(r.name)} — $${r.price}</div>\n`).join('') || empty(p)}
${rows.length ? `<div class="row"><a class="btn" href="${p}/checkout">Check out</a>
<form method="post" action="/cart/clear">${token(csrf)}<button class="alt">Clear</button></form></div>` : ''}`)
}

export async function checkout(ctx) {
  const started = performance.now()
  if (await boot(ctx)) return
  const { rows, total } = await lines(ctx)
  return render(ctx, started, 'Checkout', '/checkout', ({ csrf, badge, p }) => `<h1>Checkout ${badge}</h1>
<p class="lead">Rendered by AdonisJS. Check the order, then place it. The next page shows what happened, step by step.</p>
${rows.length ? `<table><thead><tr><th>Item</th><th>Qty</th><th>Price</th><th>Line total</th></tr></thead><tbody>
${rows.map((r) => `<tr><td>${e(r.name)}</td><td>${r.qty}</td><td>$${r.price}</td><td>$${money(r.cents)}</td></tr>\n`).join('')}</tbody><tfoot><tr><th colspan="3">Total</th><th>$${money(total)}</th></tr></tfoot></table>
<div class="row"><form method="post" action="/checkout">${token(csrf)}<button>Place order</button></form> <a href="${p}/cart">Back to cart</a></div>` : empty(p)}`)
}

// Only the shell; /demo/checkout.js fills it from PHP, which checks the order is this session's.
export async function order(ctx) {
  const started = performance.now()
  if (!/^\d+$/.test(ctx.params.id)) return ctx.response.status(503).send({ lane: LANE, error: 'not an order id' })
  if (await boot(ctx)) return
  const id = Number(ctx.params.id)
  return render(ctx, started, 'Order', `/order/${id}`, ({ badge }) => `<h1>Order #${id} ${badge}</h1>
<p class="lead">Rendered by AdonisJS.</p>
<div id="order" data-id="${id}"><p class="mut">Loading what happened…</p></div>
<script src="/demo/checkout.js"></script>`)
}
