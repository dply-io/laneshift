// Products: search, exports, paginated resources and the proxy-cached routes (LaneController, Round3Controller).
import { CACHE_PREFIX, LANE, REDIS_PREFIX } from './env.js'
import { db, products, toApi, like } from './db.js'
import { redis } from './laravel.js'
import { reply, text, int, origin, queryString } from './http.js'

const search = (q, limit) => {
  const l = like(q)
  return products(`WHERE name LIKE ? ESCAPE '\\' OR description LIKE ? ESCAPE '\\' ORDER BY name LIMIT ?`, l, l, limit).map(toApi)
}

export function searchPage({ request, response }) {
  const t = performance.now()
  const q = text(request, 'q')
  const rows = search(q, int(request, 'limit', 20, 1, 100))
  return reply(response, { q, ms: performance.now() - t, count: rows.length, results: rows })
}

/** The shadow-diffed shape: no `lane`, so it matches PHP's byte for byte. */
export function apiProducts({ request, response }) {
  const rows = search(text(request, 'q'), 10)
  return response.header('x-served-by', LANE).send({ count: rows.length, data: rows })
}

const all = () => products('ORDER BY id')

export function exportJson({ response }) {
  const rows = all()
  response.header('content-disposition', 'inline; filename="products.json"')
  return reply(response, { count: rows.length, products: rows.map((p) => ({ ...toApi(p), description: p.description })) })
}

export function exportCsv({ response }) {
  // Quotes only , " and newlines, so the export is byte-identical across lanes.
  const line = (f) => f.map((v) => (/[,"\r\n]/.test(String(v ?? '')) ? `"${String(v).replaceAll('"', '""')}"` : String(v ?? ''))).join(',') + '\n'
  const csv = line(['id', 'name', 'slug', 'price', 'stock', 'featured', 'tags', 'released']) +
    all().map((p) => line([p.id, p.name, p.slug, p.price, p.stock, p.featured ? 'true' : 'false', p.tags.join('|'), p.released])).join('')
  return response.header('x-served-by', LANE).header('content-type', 'text/csv; charset=utf-8')
    .header('content-disposition', 'attachment; filename=products.csv').send(csv)
}

// ---- Resource::collection(paginate | simplePaginate | cursorPaginate) -------------------------------

/** Laravel's UrlWindow with onEachSide = 3; null is the "..." gap. */
function pageWindow(page, last) {
  const range = (a, b) => Array.from({ length: Math.max(0, b - a + 1) }, (_, i) => a + i)
  if (last < 14) return range(1, last)
  if (page <= 7) return [...range(1, 10), null, last - 1, last]
  if (page > last - 7) return [1, 2, null, ...range(last - 9, last)]
  return [1, 2, null, ...range(page - 3, page + 3), null, last - 1, last]
}

const encodeCursor = (id, next) => Buffer.from(JSON.stringify({ id, _pointsToNextItems: next })).toString('base64url')
const decodeCursor = (raw) => {
  try {
    const c = JSON.parse(Buffer.from(String(raw ?? ''), 'base64url').toString())
    return Number.isInteger(c?.id) ? c : null
  } catch {
    return null
  }
}

export function productsPage({ request, response }) {
  const per = int(request, 'per_page', 5, 1, 50)
  const kind = request.input('kind', 'length')
  const path = `${origin(request)}${request.url()}`
  const name = kind === 'cursor' ? 'cursor' : 'page'
  const kept = new URLSearchParams(queryString(request))
  kept.delete(name)
  const url = (value) => {
    const q = new URLSearchParams(kept)
    q.set(name, value)
    return `${path}?${q.toString().replaceAll('+', '%20')}`
  }

  if (kind === 'cursor') {
    const cursor = decodeCursor(request.input('cursor'))
    const back = cursor && !cursor._pointsToNextItems
    let rows = back
      ? products('WHERE id < ? ORDER BY id DESC LIMIT ?', cursor.id, per + 1)
      : products('WHERE id > ? ORDER BY id LIMIT ?', cursor?.id ?? 0, per + 1)
    const more = rows.length > per
    rows = rows.slice(0, per)
    if (back) rows.reverse()
    const next = rows.length && (back || more) ? encodeCursor(rows.at(-1).id, true) : null
    const prev = rows.length && cursor && (!back || more) ? encodeCursor(rows[0].id, false) : null
    return response.header('x-served-by', LANE).send({
      data: rows.map(toApi),
      links: { first: null, last: null, prev: prev && url(prev), next: next && url(next) },
      meta: { path, per_page: per, next_cursor: next, prev_cursor: prev },
      lane: LANE,
    })
  }

  const page = Math.max(1, Number.parseInt(request.input('page'), 10) || 1)
  const rows = products('ORDER BY id LIMIT ? OFFSET ?', per + 1, (page - 1) * per)
  const data = rows.slice(0, per).map(toApi)
  const from = data.length ? (page - 1) * per + 1 : null
  const to = data.length ? from + data.length - 1 : null
  const prev = page > 1 ? url(page - 1) : null
  let links, meta
  if (kind === 'simple') {
    links = { first: url(1), last: null, prev, next: rows.length > per ? url(page + 1) : null }
    meta = { current_page: page, current_page_url: url(page), from, path, per_page: per, to }
  } else {
    const total = db.prepare('SELECT count(*) AS n FROM products').get().n
    const last = Math.max(1, Math.ceil(total / per))
    const next = page < last ? url(page + 1) : null
    links = { first: url(1), last: url(last), prev, next }
    meta = {
      current_page: page, from, last_page: last,
      links: [
        { url: prev, label: '&laquo; Previous', page: page > 1 ? page - 1 : null, active: false },
        ...pageWindow(page, last).map((n) => (n === null ? { url: null, label: '...', active: false } : { url: url(n), label: String(n), page: n, active: n === page })),
        { url: next, label: 'Next &raquo;', page: page < last ? page + 1 : null, active: false },
      ],
      path, per_page: per, to, total,
    }
  }
  return response.header('x-served-by', LANE).send({ data, links, meta, lane: LANE })
}

// ---- proxy response cache ----------------------------------------------------------------------

const tagKey = (tag) => `${CACHE_PREFIX}laneshift:rctag:${tag}` // Laneshift\Cache::tagKey; ioredis adds the connection prefix
export const forgetTag = (tag) =>
  redis.eval(`local m = redis.call('SMEMBERS', KEYS[1]); for _, k in ipairs(m) do redis.call('DEL', k) end; redis.call('DEL', KEYS[1]); return #m`, 1, tagKey(tag))

const clock = () => new Date().toTimeString().slice(0, 8) + '.' + String(Date.now() % 1000).padStart(3, '0')
const cacheable = (response, tag) => response.header('x-laneshift-cache-tags', tag).header('cache-control', 'public, max-age=60')

export function catalog({ response }) {
  cacheable(response, 'products')
  return reply(response, { generated_at: clock(), products: products('ORDER BY id LIMIT 4').map(({ id, name, price }) => ({ id, name, price })) })
}

export async function updateProduct({ request, response }) {
  const id = Number(request.input('id')) || db.prepare('SELECT min(id) AS id FROM products').get().id
  if (!db.prepare('UPDATE products SET price = round(price + 1, 2), updated_at = datetime(\'now\') WHERE id = ?').run(id).changes) {
    return reply(response, { message: 'Not Found' }, 404)
  }
  const [p] = products('WHERE id = ?', id)
  return reply(response, { product: p.name, price: p.price, cached_responses_removed: await forgetTag('products') })
}

export function tagged({ response }) {
  cacheable(response, 'demo-tagged')
  return reply(response, { generated_at: clock(), tags: ['demo-tagged'] })
}

export async function taggedForget({ response }) {
  return reply(response, { tag: 'demo-tagged', forgot_entries: await forgetTag('demo-tagged'), tag_key: REDIS_PREFIX + tagKey('demo-tagged') })
}
