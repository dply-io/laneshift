// The shared Laravel state, read with the adapter library (adapters/adonis/package/laravel.js).
import Redis from 'ioredis'
import { createLaravel } from '../../../../adapters/adonis/package/laravel.js'
import { APP_KEY, CACHE_PREFIX, COOKIE, PREVIOUS_KEYS, REDIS_PREFIX, REDIS_URL } from './env.js'
import { db } from './db.js'

export const redis = new Redis(REDIS_URL, { keyPrefix: REDIS_PREFIX })
export const laravel = createLaravel({ appKey: APP_KEY, previousKeys: PREVIOUS_KEYS, cookie: COOKIE, redis, prefix: CACHE_PREFIX })

const sessions = new WeakMap()
/** The request's Laravel session or null, read once per request. */
export function sessionOf(request) {
  if (!sessions.has(request)) sessions.set(request, laravel.session(request.header('cookie')))
  return sessions.get(request)
}

export const csrfOk = async (request) =>
  laravel.verifyCsrf({ method: request.method(), headers: request.headers(), body: request.body() }, await sessionOf(request))

export const userOf = (session) =>
  session?.userId ? db.prepare('SELECT id, name, email FROM users WHERE id = ?').get(session.userId) : undefined

/** The session cart as [productId, qty] pairs (PHP may hand it over as a list or a map). */
export const cartOf = (session) => Object.entries(session?.data.cart ?? {}).map(([id, qty]) => [Number(id), Number(qty)])
