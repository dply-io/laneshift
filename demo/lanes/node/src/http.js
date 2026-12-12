// What every /lane/node/* handler shares: the reply shape, input as Laravel sees it, and the write guard.
import { LANE } from './env.js'
import { sessionOf, csrfOk } from './laravel.js'

export const reply = (response, body, status = 200) =>
  response.status(status).header('x-served-by', LANE).send({ lane: LANE, ...body })

/** TrimStrings + ConvertEmptyStringsToNull, which Laravel applies to every input but passwords. */
export function clean(value, key = '') {
  if (typeof value === 'string') {
    if (/password/.test(key)) return value
    const s = value.trim()
    return s === '' ? null : s
  }
  if (Array.isArray(value)) return value.map((v) => clean(v))
  if (value && typeof value === 'object') return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, clean(v, k)]))
  return value
}

export const input = (request, key) => clean(request.input(key), key)
export const text = (request, key, fallback = '') => String(input(request, key) ?? fallback)
export const int = (request, key, fallback, min, max) => {
  const n = Number.parseInt(request.input(key), 10)
  return Math.max(min, Math.min(Number.isNaN(n) ? fallback : n, max))
}

/** POSTs need the demo pages' header (which forces a CORS preflight) or a valid CSRF token, like the PHP lane. */
export const guarded = (handler) => async (ctx) => {
  if (ctx.request.header('x-laneshift-demo') === '1' || (await csrfOk(ctx.request))) return handler(ctx)
  return reply(ctx.response, { error: 'missing X-Laneshift-Demo header (or X-CSRF-TOKEN)' }, 400)
}

export const userId = async (request) => (await sessionOf(request))?.userId ?? null

/** The URL the visitor used, behind the proxy. */
export const origin = (request) =>
  `${request.header('x-forwarded-proto') || 'http'}://${request.header('x-forwarded-host') || request.header('host')}`

export const queryString = (request) => request.request.url.split('?').slice(1).join('?')
