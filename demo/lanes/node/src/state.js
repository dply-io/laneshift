// Cache, locks, queue, rate limit and the request log: Laravel's redis formats, shared with PHP.
import { createHash, randomBytes, randomUUID } from 'node:crypto'
import { pushJob, cacheLock, rateLimiter } from '../../../../adapters/adonis/package/laravel_formats.js'
import { serialize } from '../../../../adapters/adonis/package/laravel.js'
import { CACHE_PREFIX, LANE, CONFIG } from './env.js'
import { laravel, redis } from './laravel.js'
import { reply, text, int } from './http.js'
import { readFileSync } from 'node:fs'

export const cache = {
  ...laravel.cache,
  forever: (key, value) => redis.set(CACHE_PREFIX + key, serialize(value)),
}
const sleep = (ms) => new Promise((done) => setTimeout(done, ms))

export async function cacheGet({ request, response }) {
  const key = `demo:${text(request, 'key', 'greeting')}`
  const value = await cache.get(key)
  return reply(response, { key, found: value !== null, value })
}

export async function cachePut({ request, response }) {
  const key = `demo:${text(request, 'key', 'greeting')}`
  await cache.put(key, text(request, 'value'), 300)
  return reply(response, { key, stored: true })
}

export async function cacheForget({ request, response }) {
  await cache.forget(`demo:${text(request, 'key', 'remember')}`)
  return reply(response, { forgotten: true })
}

export async function cacheRemember({ response }) {
  let value = await cache.get('demo:remember')
  const hit = value !== null
  if (!hit) {
    await sleep(400) // slow on purpose: whoever misses first computes, the other lanes then hit
    value = JSON.stringify({ computed_by: LANE, at: new Date().toISOString().replace(/\.\d+Z$/, '+00:00') })
    await cache.put('demo:remember', value, 20)
  }
  return reply(response, { hit, value: JSON.parse(value), ttl_s: 20 })
}

export async function lock({ request, response }) {
  const hold = int(request, 'hold_ms', 0, 0, 8000)
  const release = await cacheLock(redis, `${CACHE_PREFIX}demo-lock`, 10)
  if (!release) return reply(response, { acquired: false })
  await sleep(hold)
  await release()
  return reply(response, { acquired: true, held_ms: hold })
}

/** The lanes PHP knows about, from the exported config. */
const lanes = () => ['php', ...Object.keys(JSON.parse(readFileSync(CONFIG, 'utf8')).lanes ?? {})]

export async function queue({ request, response }) {
  const target = text(request, 'target', 'php')
  if (!lanes().includes(target)) return reply(response, { error: 'unknown lane', message: 'unknown lane' }, 422)
  const name = target === 'php' ? 'default' : target // Laravel's own worker reads `default`
  const job = await pushJob(redis, name, target, 'record_event', { origin: LANE, kind: 'ping', note: text(request, 'note', 'hello from the demo page') })
  return reply(response, { pushed: true, target, queue: name, job })
}

// ---- rate limit: 5 per 30 s per client ----------------------------------------------------------

const limiter = rateLimiter(redis, CACHE_PREFIX)
const client = (request) => {
  const ip = (request.header('x-forwarded-for') ?? '').split(',')[0].trim() || request.request.socket.remoteAddress
  return [createHash('md5').update(`${LANE}-demo${ip}`).digest('hex'), ip]
}

export async function limited({ request, response }) {
  const [key, ip] = client(request)
  const max = 5
  const ok = !(await limiter.tooManyAttempts(key, max))
  if (ok) await limiter.hit(key, 30)
  const retry = ok ? null : await limiter.availableIn(key)
  const attempts = await limiter.attempts(key)
  const remaining = max - attempts
  response.header('x-ratelimit-limit', String(max)).header('x-ratelimit-remaining', String(remaining))
  if (!ok) response.header('retry-after', String(retry))
  return reply(response, { ok, allowed: ok, limit: max, remaining, retry_after: retry, attempts, redis_key: CACHE_PREFIX + key, client_ip: ip }, ok ? 200 : 429)
}

export async function limitedReset({ request, response }) {
  await limiter.clear(client(request)[0])
  return reply(response, { cleared: true })
}

// ---- tracing and logs ---------------------------------------------------------------------------

const LOGS = `laneshift:${LANE}-logs`
const logLines = async () => Object.values((await cache.get(LOGS)) ?? [])

export async function trace({ request, response }) {
  const header = request.header('traceparent') ?? ''
  let parent = /^00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$/.exec(header)
  if (parent?.[1] === '0'.repeat(32)) parent = null
  const given = request.header('x-laneshift-request-id') ?? ''
  const id = /^[A-Za-z0-9._-]{8,64}$/.test(given) ? given : randomUUID()
  const traceId = parent?.[1] ?? randomBytes(16).toString('hex')
  const span = randomBytes(8).toString('hex')
  const flags = parent?.[3] ?? '01'
  const out = `00-${traceId}-${span}-${flags}`
  const line = { time: new Date().toISOString(), level: 'info', msg: 'trace probe', lane: LANE, request_id: id, trace_id: traceId, span_id: span, note: 'handler log line' }
  await cache.put(LOGS, [...(await logLines()), line].slice(-30), 3600)
  response.header('x-laneshift-request-id', id).header('traceparent', out)
  return reply(response, {
    request_id: id, trace_id: traceId, span_id: span, parent_span_id: parent?.[2] ?? null, traceparent_out: out,
    sampled: (parseInt(flags, 16) & 1) === 1, traceparent: out, incoming_traceparent: header || null,
    received: { 'x-laneshift-request-id': given || null, traceparent: header || null, 'x-laneshift-lane': request.header('x-laneshift-lane') ?? null },
    otlp_export: false,
  })
}

export async function logs({ request, response }) {
  const id = request.input('request_id')
  const lines = (await logLines()).filter((l) => !id || l.request_id === id)
  return reply(response, { logs: lines, lines: [...lines].reverse() })
}
