// The fallback lane (ARCHITECTURE §29): what `php artisan demo:export-pages` rendered, with four sentinels filled in per
// request, plus static pass-through. Same manifest and rules as lanes/go/pages.go.
import { readFileSync, statSync } from 'node:fs'
import path from 'node:path'
import { LANE, PAGES_DIR } from './env.js'
import { sessionOf, userOf } from './laravel.js'
import { escape } from './html.js'

let manifest, mtime
export function load() {
  const file = path.join(PAGES_DIR, 'manifest.json')
  try {
    const at = statSync(file).mtimeMs // re-read when `demo:export-pages` runs again
    if (at !== mtime) [manifest, mtime] = [JSON.parse(readFileSync(file, 'utf8')), at]
  } catch {
    // keep the last good one
  }
  return manifest
}

const TYPES = { css: 'text/css', js: 'text/javascript', mjs: 'text/javascript', svg: 'image/svg+xml', html: 'text/html; charset=UTF-8', json: 'application/json', woff2: 'font/woff2', png: 'image/png', ico: 'image/x-icon', txt: 'text/plain', xml: 'application/xml', jpg: 'image/jpeg', webp: 'image/webp', map: 'application/json' }

const isFile = (f) => {
  try {
    return statSync(f).isFile()
  } catch {
    return false
  }
}

/** The rest of the URL path as a file under the rule's dir, never outside it. */
function resolve(rule, rest) {
  const clean = path.posix.normalize(`/${rest}`).slice(1)
  const tries = rule.docs ? [clean, `${clean}.html`, path.join(clean, 'index.html')] : rule.index && !clean ? [rule.index] : [clean]
  return tries.map((c) => path.join(rule.dir, c)).find(isFile)
}

function sendFile(response, url, file) {
  const immutable = ['/assets/', '/docs/assets/', '/build/assets/'].some((p) => url.startsWith(p))
  response.header('cache-control', immutable ? 'public, max-age=31536000, immutable' : 'no-cache, public')
  response.header('content-type', TYPES[path.extname(file).slice(1).toLowerCase()] ?? 'application/octet-stream')
  return response.send(readFileSync(file))
}

/** A visitor with no Laravel session has no CSRF token: PHP mints one, then sends them back (?booted=1 stops loops). */
export async function boot({ request, response }) {
  if ((await sessionOf(request)) || request.input('booted') === '1') return false
  response.status(302).header('location', `/lane/boot?next=${encodeURIComponent(request.url(true))}`).send('')
  return true
}

/** An exported page with the request's CSRF token, user and lane filled in. */
export async function fill(request, set) {
  const session = await sessionOf(request)
  const user = userOf(session)
  const values = { __LS_CSRF__: escape(session?.csrfToken ?? ''), __LS_EMAIL__: escape(user?.email ?? ''), __LS_UID__: user ? String(user.id) : '', __LS_LANE__: LANE }
  const html = readFileSync(path.join(PAGES_DIR, user ? set.user : set.guest), 'utf8')
  return html.replace(/__LS_(CSRF|EMAIL|UID|LANE)__/g, (name) => values[name])
}

/** 503, never 404: the proxy retries a failed fallback GET on PHP, which has the real answer. */
const notMine = (response, why) => response.status(503).send({ lane: LANE, error: why })

export async function serve(ctx) {
  const { request, response } = ctx
  response.header('x-served-by', LANE)
  if (!['GET', 'HEAD'].includes(request.method())) return notMine(response, 'writes are PHP’s')
  const m = load()
  if (!m) return notMine(response, `no exported pages in ${PAGES_DIR}: run php artisan demo:export-pages`)
  const url = decodeURIComponent(request.url())

  if (url === '/demo/contracts/data') {
    const op = request.input('op') || 'billing.invoice.find'
    if (!['billing.invoice.find', 'billing.invoice.list', 'billing.invoice.create'].includes(op)) return notMine(response, 'unknown op')
    return sendFile(response, url, path.join(PAGES_DIR, `contracts.${op}.json`))
  }
  const set = Object.hasOwn(m.pages, url) && m.pages[url]
  if (set) {
    if (await boot(ctx)) return
    response.header('content-type', 'text/html; charset=UTF-8').header('cache-control', 'no-cache, private')
    return response.send(await fill(request, set))
  }
  for (const rule of m.static) {
    if (rule.exact && rule.exact === url && isFile(rule.file)) return sendFile(response, url, rule.file)
    const file = rule.prefix && url.startsWith(rule.prefix) && resolve(rule, url.slice(rule.prefix.length))
    if (file) return sendFile(response, url, file)
  }
  return notMine(response, 'not a page this lane has')
}
