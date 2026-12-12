/**
 * The Laravel formats a lane writes (laravel.js reads them): Crypt, encrypted cookies, signed URLs,
 * queue payloads, cache locks and the RateLimiter. Checked against real Laravel by
 * demo/tests/Feature/NodeLaneParityTest.php.
 */
import { createCipheriv, createHmac, randomBytes, randomUUID, timingSafeEqual } from 'node:crypto'
import { decrypt, parseKey, serialize, unserialize } from './laravel.js'

const hmac = (algorithm, key, data) => createHmac(algorithm, key).update(data).digest('hex')

/** Encrypter::encryptString (AES-CBC, no serialize). `key` is raw bytes. */
export function encryptString(key, text) {
  const iv = randomBytes(16)
  const cipher = createCipheriv(`aes-${key.length * 8}-cbc`, key, iv)
  const value = Buffer.concat([cipher.update(String(text)), cipher.final()]).toString('base64')
  const iv64 = iv.toString('base64')
  const mac = hmac('sha256', key, iv64 + value)
  return Buffer.from(JSON.stringify({ iv: iv64, value, mac, tag: '' })).toString('base64')
}

export const decryptString = (key, payload) => decrypt([key], String(payload))

/** A cookie value as EncryptCookies writes it. */
export const encryptCookie = (appKey, name, value) => {
  const key = parseKey(appKey)
  return encryptString(key, `${hmac('sha1', key, `${name}v2`)}|${value}`)
}

/** RFC 3986, as http_build_query(PHP_QUERY_RFC3986) writes a query value. */
const enc = (v) => encodeURIComponent(v).replace(/[!'()*]/g, (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`)

/**
 * URL::temporarySignedRoute: query sorted by key, then `signature`. Laravel signs with the
 * APP_KEY string as configured (`base64:...`), not its decoded bytes. `origin` is '' for a
 * relative signature (`signed:relative`), which is then computed over the path alone.
 */
export function signUrl(appKey, origin, path, params, expires) {
  const query = Object.entries({ ...params, expires })
    .sort(([a], [b]) => (a < b ? -1 : 1))
    .map(([k, v]) => `${enc(k)}=${enc(v)}`)
    .join('&')
  const url = `${origin}${path}?${query}`
  return `${url}&signature=${hmac('sha256', appKey, url)}`
}

/** hasCorrectSignature over the raw query string. `base` is the URL (or path) without the query. */
export function correctSignature(appKeys, base, queryString) {
  const given = new URLSearchParams(queryString).get('signature') ?? ''
  const rest = queryString.split('&').filter((p) => p !== 'signature' && !p.startsWith('signature=')).join('&')
  const original = rest ? `${base}?${rest}` : base
  return appKeys.some((k) => {
    const want = Buffer.from(hmac('sha256', k, original))
    return given.length === want.length && timingSafeEqual(Buffer.from(given), want)
  })
}

export function signatureNotExpired(queryString) {
  const expires = Number(new URLSearchParams(queryString).get('expires') ?? 0)
  return !expires || Date.now() / 1000 <= expires
}

const BRIDGE = 'Laneshift\\Bridge\\RunLaneJob'

/** A redis queue payload addressed to `lane`, runnable by Laravel's worker or by a lane. */
export function queuePayload(lane, handler, args) {
  const body = serialize({ lane, handler, payload: args })
  return {
    uuid: randomUUID(),
    displayName: handler,
    job: 'Illuminate\\Queue\\CallQueuedHandler@call',
    maxTries: null,
    maxExceptions: null,
    failOnTimeout: false,
    backoff: null,
    timeout: null,
    retryUntil: null,
    data: { commandName: BRIDGE, command: `O:${BRIDGE.length}:"${BRIDGE}"${body.slice(1)}`, lane, handler, args },
    createdAt: Math.floor(Date.now() / 1000),
    id: randomBytes(16).toString('hex'),
    attempts: 0,
  }
}

export async function pushJob(redis, queue, lane, handler, args) {
  const payload = queuePayload(lane, handler, args)
  await redis.eval(
    `redis.call('rpush', KEYS[1], ARGV[1]) redis.call('rpush', KEYS[2], 1)`,
    2, `queues:${queue}`, `queues:${queue}:notify`, JSON.stringify(payload)
  )
  return payload.uuid
}

/** Cache::lock($name, $seconds)->get(): a release function, or null when someone else holds it. */
export async function cacheLock(redis, key, seconds) {
  const owner = randomBytes(12).toString('base64url')
  if ((await redis.set(key, owner, 'EX', seconds, 'NX')) !== 'OK') return null
  return () =>
    redis.eval(`if redis.call('get', KEYS[1]) == ARGV[1] then return redis.call('del', KEYS[1]) end return 0`, 1, key, owner)
}

/** Illuminate\Cache\RateLimiter on the redis cache store (counters are raw integers). */
export function rateLimiter(redis, prefix) {
  const get = async (k) => Number((await redis.get(prefix + k)) ?? 0)
  const attempts = (key) => get(key)
  const clear = (key) => redis.del(prefix + key, `${prefix}${key}:timer`)
  return {
    attempts,
    clear,
    async tooManyAttempts(key, max) {
      if ((await attempts(key)) < max) return false
      if (await redis.exists(`${prefix}${key}:timer`)) return true
      await redis.del(prefix + key)
      return false
    },
    async hit(key, decay) {
      await redis.set(`${prefix}${key}:timer`, Math.floor(Date.now() / 1000) + decay, 'EX', decay, 'NX')
      const added = await redis.set(prefix + key, 0, 'EX', decay, 'NX')
      const hits = await redis.incr(prefix + key)
      if (added !== 'OK' && hits === 1) await redis.set(prefix + key, 1, 'EX', decay)
      return hits
    },
    availableIn: async (key) => Math.max(0, (await get(`${key}:timer`)) - Math.floor(Date.now() / 1000)),
  }
}

// ---- writing into a PHP-serialized session ------------------------------------------------------
// Entries are moved as raw bytes, so values this code does not understand (objects, the error
// bag) survive a write byte for byte.

function valueEnd(buf, at) {
  const type = String.fromCharCode(buf[at])
  if (type === 'N') return at + 2
  if ('bidrR'.includes(type)) return buf.indexOf(';', at) + 1
  if (!'saO'.includes(type)) throw new Error(`cannot read PHP value '${type}' at byte ${at}`)
  let colon = buf.indexOf(':', at + 2)
  let n = Number(buf.toString('latin1', at + 2, colon))
  if (type === 's') return colon + 2 + n + 2
  if (type === 'O') {
    const start = colon + 2 + n + 2 // past "Class":
    colon = buf.indexOf(':', start)
    n = Number(buf.toString('latin1', start, colon))
  }
  let pos = colon + 2 // past {
  for (let i = 0; i < n * 2; i++) pos = valueEnd(buf, pos)
  return pos + 1
}

/** A serialized PHP array as a Map of serialized key => serialized value (both latin1 strings). */
export function splitArray(serialized) {
  const buf = Buffer.from(serialized ?? 'a:0:{}', 'latin1')
  const out = new Map()
  let at = buf.indexOf('{') + 1
  while (at < buf.length - 1) {
    const value = valueEnd(buf, at)
    const end = valueEnd(buf, value)
    out.set(buf.toString('latin1', at, value), buf.toString('latin1', value, end))
    at = end
  }
  return out
}

export const joinArray = (map) => `a:${map.size}:{${[...map].map(([k, v]) => k + v).join('')}}`

/** A serialized value (UTF-8) in the latin1 form splitArray and joinArray work in. */
export const raw = (value) => Buffer.from(serialize(value)).toString('latin1')

/**
 * Read-modify-write of a redis session, like the database-free half of Store::save():
 * `edit(map)` changes the top-level entries. XX + KEEPTTL never revives a logged-out session.
 */
export async function editSession(redis, prefix, id, edit) {
  const stored = await redis.getBuffer(prefix + id)
  if (stored === null) return false
  const inner = unserialize(stored, { bytes: true })
  if (inner[0] !== 0x61 /* a */) throw new Error('only PHP-serialized sessions can be written')
  const map = splitArray(inner.toString('latin1'))
  edit(map)
  const out = Buffer.from(joinArray(map), 'latin1')
  const wrapped = Buffer.concat([Buffer.from(`s:${out.length}:"`), out, Buffer.from('";')])
  return (await redis.set(prefix + id, wrapped, 'KEEPTTL', 'XX')) === 'OK'
}
