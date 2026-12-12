/**
 * AdonisJS as a lane next to a Laravel origin: read Laravel's encrypted cookie, session
 * store, `web` guard and CSRF token, and share its redis cache. The origin's formats win
 * (docs/ANY-TO-ANY.md §3); vectors from real Laravel are in ../testdata.
 */
import { createDecipheriv, createHmac, timingSafeEqual } from 'node:crypto'

/** A genuine cookie whose stored session cannot be read: a 500, never a guest. */
export class UndecodableSession extends Error {
  status = 500
}

/** sha1('Illuminate\\Auth\\SessionGuard') */
const GUARD_HASH = '59ba36addc2b2f9401580f014c7f58ea4e30989d'

const equal = (a, b) => {
  const [x, y] = [Buffer.from(a), Buffer.from(b)]
  return x.length === y.length && timingSafeEqual(x, y)
}

export function parseKey(key) {
  const bytes = key.startsWith('base64:') ? Buffer.from(key.slice(7), 'base64') : Buffer.from(key)
  if (bytes.length !== 16 && bytes.length !== 32) throw new Error('APP_KEY must be 16 or 32 bytes')
  return bytes
}

/** Illuminate\Encryption\Encrypter::decrypt without unserializing. `null` if no key opens it. */
export function decrypt(keys, payload) {
  let p
  try {
    p = JSON.parse(Buffer.from(payload, 'base64').toString())
  } catch {
    return null
  }
  if (![p?.iv, p?.value].every((v) => typeof v === 'string' && v)) return null
  const iv = Buffer.from(p.iv, 'base64')
  const value = Buffer.from(p.value, 'base64')
  for (const key of keys) {
    try {
      let decipher
      if (p.tag) {
        decipher = createDecipheriv(`aes-${key.length * 8}-gcm`, key, iv, { authTagLength: 16 })
        decipher.setAuthTag(Buffer.from(p.tag, 'base64'))
      } else {
        const mac = createHmac('sha256', key).update(p.iv + p.value).digest('hex')
        if (!equal(mac, String(p.mac))) continue
        decipher = createDecipheriv(`aes-${key.length * 8}-cbc`, key, iv)
      }
      return Buffer.concat([decipher.update(value), decipher.final()]).toString()
    } catch {
      // wrong key or tampered
    }
  }
  return null
}

/**
 * PHP's unserialize() over bytes (string lengths are byte counts). Objects become plain
 * objects of their properties. With `bytes`, a top-level string is returned as a Buffer.
 */
export function unserialize(input, { bytes = false } = {}) {
  const buf = Buffer.from(input)
  let at = 0
  const fail = () => {
    throw new UndecodableSession(`malformed PHP serialized data at byte ${at}`)
  }
  const expect = (text) => {
    if (buf.toString('latin1', at, at + text.length) !== text) fail()
    at += text.length
  }
  const until = (char) => {
    const end = buf.indexOf(char, at)
    if (end < 0) fail()
    const text = buf.toString('latin1', at, end)
    at = end + 1
    return text
  }
  const string = () => {
    const length = Number(until(':'))
    expect('"')
    if (!Number.isInteger(length) || length < 0 || at + length > buf.length) fail()
    const out = buf.subarray(at, (at += length))
    expect('"')
    return out
  }
  const array = () => {
    const count = Number(until(':'))
    expect('{')
    const entries = []
    for (let i = 0; i < count; i++) {
      const key = value()
      entries.push([typeof key === 'string' ? key.replace(/^\0[^\0]*\0/, '') : key, value()])
    }
    expect('}')
    if (entries.every(([key], i) => key === i)) return entries.map(([, v]) => v)
    const out = Object.create(null)
    for (const [key, v] of entries) out[key] = v
    return out
  }
  function value(top = false) {
    const type = String.fromCharCode(buf[at++])
    if (type === 'N') return (expect(';'), null)
    expect(':')
    if (type === 'b') return until(';') === '1'
    if (type === 'i' || type === 'd') {
      const text = until(';')
      const number = Number(text.replace('INF', 'Infinity').replace('NAN', 'NaN'))
      // ids past 2^53 stay strings rather than being rounded
      return type === 'i' && !Number.isSafeInteger(number) ? text : number
    }
    if (type === 's') {
      const out = string()
      expect(';')
      return top && bytes ? out : out.toString()
    }
    if (type === 'a') return array()
    if (type === 'O') {
      string()
      expect(':')
      return array()
    }
    return fail()
  }
  const out = value(true)
  if (at !== buf.length) fail()
  return out
}

/** serialize() for what a lane puts in the cache: scalars, arrays and plain objects. */
export function serialize(value) {
  if (value === null || value === undefined) return 'N;'
  if (typeof value === 'boolean') return `b:${value ? 1 : 0};`
  if (Number.isSafeInteger(value)) return `i:${value};`
  if (typeof value === 'number') return `d:${value};`
  if (typeof value === 'string') return `s:${Buffer.byteLength(value)}:"${value}";`
  const entries = Array.isArray(value) ? value.map((v, i) => [i, v]) : Object.entries(value)
  const body = entries.map(([k, v]) => {
    const key = typeof k === 'string' && /^(0|-?[1-9]\d*)$/.test(k) ? Number(k) : k
    return serialize(key) + serialize(v)
  })
  return `a:${entries.length}:{${body.join('')}}`
}

/**
 * @param redis   an ioredis-like client (getBuffer/set/del): redis sessions. Its keyPrefix must
 *                equal Laravel's database.redis.options.prefix
 * @param cacheRedis the client for the cache, on Laravel's cache database (same keyPrefix); Laravel
 *                keeps sessions and the cache in different databases by default. Default `redis`
 * @param prefix  Laravel's cache prefix, config('cache.prefix'); required with redis
 * @param readRow `(id) => ({ payload, last_activity })` from the sessions table, for the
 *                database driver
 * @param authenticateSession `session.authenticate_session` of export-config: whether the app uses
 *                AuthenticateSession. On unless false: a logged-in session then counts only while its
 *                password_hash_<guard> matches the user's password ("log out other devices")
 * @param readPassword `(userId) => ({ password }) | undefined` from the users table; required for
 *                that check
 */
export function createLaravel({
  appKey,
  previousKeys = [],
  cookie = 'laravel_session',
  guard = 'web',
  redis,
  cacheRedis = redis,
  readRow,
  readPassword,
  authenticateSession = true,
  prefix,
  lifetime = 120,
}) {
  // A wrong prefix reads nothing, so every user would look like a guest: never default it.
  if ((redis || cacheRedis) && typeof prefix !== 'string') {
    throw new Error("createLaravel: pass Laravel's cache prefix (config('cache.prefix')) as prefix")
  }
  // Fail closed: a check nobody can make must not turn into "everyone passes".
  if (authenticateSession !== false && !readPassword) {
    throw new Error(
      'createLaravel: pass readPassword, or authenticateSession: false if the app does not use AuthenticateSession (config.json: session.authenticate_session)'
    )
  }
  const keys = [appKey, ...previousKeys].map(parseKey)

  /** AuthenticateSession::validatePasswordHash against the stored password, read-only. */
  async function passwordCurrent(userId, hash) {
    const row = await readPassword(userId)
    if (!row) return false
    const password = row.password ?? ''
    // no password: Laravel skips the check, and login() stored no hash
    if (password === '') return hash === undefined
    if (typeof hash !== 'string') return false
    // the HMAC keyed with app.key as written, or, from older Laravel, the hash itself
    return (
      equal(hash, createHmac('sha256', appKey).update(password).digest('hex')) ||
      equal(hash, password)
    )
  }

  /** EncryptCookies: the value is prefixed with an HMAC of the cookie name. */
  function decryptCookie(name, raw) {
    const plain = decrypt(keys, raw)
    const valid =
      plain &&
      keys.some((key) =>
        plain.startsWith(createHmac('sha1', key).update(`${name}v2`).digest('hex') + '|')
      )
    return valid ? plain.slice(41) : null
  }

  function cookieValue(header, name) {
    for (const pair of (header ?? '').split(';')) {
      const eq = pair.indexOf('=')
      if (pair.slice(0, eq).trim() !== name) continue
      try {
        return decodeURIComponent(pair.slice(eq + 1).trim())
      } catch {
        return ''
      }
    }
    return ''
  }

  async function stored(id) {
    if (readRow) {
      const row = await readRow(id)
      if (!row || row.last_activity <= Date.now() / 1000 - lifetime * 60) return null
      return Buffer.from(row.payload, 'base64')
    }
    const value = await redis.getBuffer(prefix + id)
    if (value === null) return null
    // The cache store serializes the already serialized session string again.
    const inner = unserialize(value, { bytes: true })
    if (!Buffer.isBuffer(inner)) throw new UndecodableSession('redis session is not a string')
    return inner
  }

  /** The request's session, or `null` for a guest. */
  async function session(cookieHeader) {
    const id = decryptCookie(cookie, cookieValue(cookieHeader, cookie))
    if (!id || !/^[A-Za-z0-9]{40}$/.test(id)) return null
    const raw = await stored(id)
    if (raw === null) return null
    let data
    try {
      data = raw[0] === 0x7b /* { */ ? JSON.parse(raw.toString()) : unserialize(raw)
    } catch (error) {
      throw new UndecodableSession(`session payload: ${error.message}`)
    }
    if (data === null || typeof data !== 'object') {
      throw new UndecodableSession('session payload is not an array')
    }
    const user = data[`login_${guard}_${GUARD_HASH}`]
    let userId = user === undefined || user === null ? null : String(user)
    if (userId !== null && authenticateSession !== false) {
      // a guest here; the session itself is the origin's to end
      if (!(await passwordCurrent(userId, data[`password_hash_${guard}`]))) userId = null
    }
    return {
      id,
      data,
      userId,
      csrfToken: typeof data._token === 'string' ? data._token : '',
    }
  }

  /** VerifyCsrfToken: `_token`, X-CSRF-TOKEN or the encrypted X-XSRF-TOKEN. */
  function verifyCsrf({ method, headers, body }, current) {
    if (['GET', 'HEAD', 'OPTIONS'].includes(method)) return true
    if (!current?.csrfToken) return false
    let xsrf = headers['x-xsrf-token']
    try {
      xsrf = xsrf && decryptCookie('XSRF-TOKEN', decodeURIComponent(xsrf))
    } catch {
      xsrf = null
    }
    return [body?._token, headers['x-csrf-token'], xsrf].some(
      (token) => typeof token === 'string' && equal(token, current.csrfToken)
    )
  }

  /** Laravel's redis cache store (numbers are stored raw, everything else serialized). */
  const cache = {
    async get(key) {
      const value = await cacheRedis.getBuffer(prefix + key)
      if (value === null) return null
      const text = value.toString()
      return text.trim() !== '' && Number.isFinite(Number(text)) ? Number(text) : unserialize(value)
    },
    async put(key, value, seconds) {
      const raw = Number.isFinite(value) ? String(value) : serialize(value)
      await cacheRedis.set(prefix + key, raw, 'EX', Math.max(1, Math.ceil(seconds)))
    },
    async forget(key) {
      await cacheRedis.del(prefix + key)
    },
  }

  return { session, verifyCsrf, decryptCookie, cache }
}
