// /lane/node/*: the lane API the demo pages call, same shapes as App\Http\Controllers\LaneController.
import { LANE } from './env.js'
import { sessionOf, csrfOk } from './laravel.js'
import { products, toApi } from './db.js'
import { downData } from './maintenance.js'

const started = Date.now()
const reply = (response, body, status = 200) => response.status(status).header('x-served-by', LANE).send({ lane: LANE, ...body })

export async function session({ request, response }) {
  const s = await sessionOf(request)
  return reply(response, {
    session_id: s?.id ?? null,
    user_id: s?.userId ? Number(s.userId) : null,
    authenticated: !!s?.userId,
    csrf_token: s?.csrfToken ?? null,
    cart: { ...(s?.data.cart ?? {}) },
  })
}

export async function csrf({ request, response }) {
  return (await csrfOk(request))
    ? reply(response, { csrf: 'valid' })
    : reply(response, { csrf: 'invalid', message: 'CSRF token mismatch.' }, 419)
}

export function info({ request, response }) {
  return reply(response, {
    runtime: `Node.js ${process.versions.node} · AdonisJS`,
    pid: process.pid,
    time: new Date().toISOString(),
    uptime_seconds: Math.floor((Date.now() - started) / 1000),
    health: 'ok',
    maintenance: { down: downData() !== null },
    request_id: request.header('x-laneshift-request-id'),
  })
}

export function ping({ request, response }) {
  return reply(response, {
    pong: true,
    request_id: request.header('x-laneshift-request-id'),
    traceparent: request.header('traceparent'),
    forwarded_for: request.header('x-forwarded-for'),
  })
}

export function productList({ request, response }) {
  const t = performance.now()
  const limit = Math.min(Math.max(Number.parseInt(request.input('limit'), 10) || 5, 1), 50)
  const rows = products('ORDER BY id LIMIT ?', limit).map(toApi)
  return reply(response, { source: 'node:sqlite, the same rows as App\\Models\\Product', ms: performance.now() - t, products: rows })
}
