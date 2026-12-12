// A Node (AdonisJS) lane's view of a Rails app: its cookies, sessions, CSRF tokens and Rails.cache.
// Formats and limits: ../DESIGN.md.
import { createDecipheriv, createHash, createHmac, timingSafeEqual } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { inflateSync } from 'node:zlib'

const HEADER = Buffer.from([0x00, 0x11]) // cache entry signature, format 7.1
const utf8 = new TextDecoder('utf-8', { fatal: true })

const equal = (a, b) => a.length === b.length && timingSafeEqual(a, b)
const hmac = (digest, key, data) => createHmac(digest, key).update(data).digest()
const fail = (why) => {
  throw new Error(`laneshift: ${why}`)
}

/** Reads the "rails" key of the config.json written by `rake laneshift:export`. */
export function open(path, { redis, now } = {}) {
  const rails = JSON.parse(readFileSync(path, 'utf8')).rails
  if (!rails) fail(`${path} has no "rails" key: run \`rake laneshift:export\``)
  return createRails(rails, { redis, now })
}

/** `redis` is an ioredis client (AdonisJS: `redis.connection().ioConnection`) without a keyPrefix. */
export function createRails(config, { redis, now = Date.now } = {}) {
  const key = Buffer.from(config.session?.key ?? '', 'base64')
  const signedKey = Buffer.from(config.signed_cookie?.key ?? '', 'base64')
  if (key.length !== 32 || !signedKey.length) fail('config has no cookie keys')
  if (redis?.options?.keyPrefix) fail('the Redis client must have no keyPrefix')

  const store = () => redis ?? fail('no Redis client')
  const cacheKey = (k) => (config.cache?.namespace ? `${config.cache.namespace}:${k}` : k)

  function cookie(header, name) {
    for (const pair of (header ?? '').split(';')) {
      const [k, ...rest] = pair.trim().split('=')
      if (k !== name) continue
      try {
        return decodeURIComponent(rest.join('=').replaceAll('+', ' ')) || null
      } catch {
        return null
      }
    }
    return null
  }

  // {"_rails":{"message","exp","pur"}}, enforcing purpose and expiry.
  function envelope(data, name) {
    let e
    try {
      e = JSON.parse(data)?._rails
    } catch {
      return null
    }
    if (e?.pur !== `cookie.${name}` || typeof e.message !== 'string') return null
    // written so that an unparseable exp (NaN) is refused
    if (e.exp != null && !(Date.parse(e.exp) > now())) return null
    return Buffer.from(e.message, 'base64')
  }

  function decrypt(header, name) {
    const parts = (cookie(header, name) ?? '').split('--')
    if (parts.length !== 3) return null
    const [data, iv, tag] = parts.map((p) => Buffer.from(p, 'base64'))
    if (iv.length !== 12 || tag.length !== 16) return null
    try {
      const gcm = createDecipheriv('aes-256-gcm', key, iv, { authTagLength: 16 }).setAuthTag(tag)
      return envelope(Buffer.concat([gcm.update(data), gcm.final()]), name)
    } catch {
      return null
    }
  }

  function decodeEntry(raw) {
    if (!raw.subarray(0, 2).equals(HEADER)) {
      // increment/decrement counters and raw: true writes have no header
      const text = raw.toString()
      if (/^-?\d+$/.test(text)) return integer(BigInt(text))
      if (raw[0] === 0 || raw[0] === 1) fail('cache format 7.0 entry; set cache_format_version to 7.1')
      return text
    }
    if (raw.length < 15) fail('truncated cache entry')
    const type = raw[2]
    const expires = raw.readDoubleLE(3)
    if (expires >= 0 && expires <= now() / 1000) return null
    const start = 15 + Math.max(raw.readInt32LE(11), 0)
    if (start > raw.length) fail('truncated cache entry')
    let payload = raw.subarray(start)
    if (type & 0x80) payload = inflateSync(payload)
    switch (type & 0x7f) {
      case 1:
        return marshalLoad(payload)
      case 2:
      case 4:
        return payload.toString()
      case 3:
        return Buffer.from(payload)
      default:
        return fail(`unknown cache entry type ${type}`)
    }
  }

  // ttl in seconds; 0 or omitted never expires
  function encodeEntry(value, ttl) {
    const [type, payload] =
      typeof value === 'string'
        ? [2, Buffer.from(value)]
        : Buffer.isBuffer(value)
          ? [3, value]
          : [1, marshalDump(value)]
    const head = Buffer.alloc(15)
    HEADER.copy(head)
    head[2] = type
    head.writeDoubleLE(ttl > 0 ? now() / 1000 + ttl : -1, 3)
    head.writeInt32LE(-1, 11) // version: none
    return Buffer.concat([head, payload])
  }

  /** Rails.cache.read. A miss (or expired entry) is null. */
  async function cacheRead(k) {
    const raw = await store().getBuffer(cacheKey(k))
    return raw === null ? null : decodeEntry(raw)
  }

  /** The session object from the raw Cookie header, or null for a guest. Read-only. */
  async function session(header) {
    const { store: kind, cookie: name } = config.session
    let data
    if (kind === 'cookie') {
      const raw = decrypt(header, name)
      if (!raw) return null
      if (raw[0] === 4 && raw[1] === 8) fail('Marshal cookie session; set cookies_serializer to :json')
      data = JSON.parse(raw)
    } else if (kind === 'cache') {
      const sid = cookie(header, name)
      if (!/^[0-9a-f]{32}$/.test(sid ?? '')) return null
      data = await cacheRead(`_session_id:2::${createHash('sha256').update(sid).digest('hex')}`)
    } else {
      fail(`unknown session store ${kind}`)
    }
    return data && typeof data === 'object' && !Array.isArray(data) ? data : null
  }

  function railsSessionId(header) {
    const v = cookie(header, 'session_id')
    const i = v?.lastIndexOf('--') ?? -1
    if (i < 0) return null
    const data = v.slice(0, i)
    const digest = config.signed_cookie.digest === 'sha256' ? 'sha256' : 'sha1'
    if (!equal(Buffer.from(hmac(digest, signedKey, data).toString('hex')), Buffer.from(v.slice(i + 2)))) return null
    const id = envelope(Buffer.from(data, 'base64'), 'session_id')?.toString()
    return /^\d+$/.test(id ?? '') ? Number(id) : null
  }

  /**
   * Rails 8 built-in authentication. The signed cookie is only a claim: `userOf` looks up the `sessions`
   * row and returns its user_id, or null when the row is gone (signed out).
   */
  async function railsUserId(header, userOf) {
    const id = railsSessionId(header)
    return id === null ? null : ((await userOf(id)) ?? null)
  }

  /** Devise/Warden. `salt` returns the user's current encrypted_password[0, 29], or null. */
  async function deviseUserId(sess, scope, salt) {
    const [ids, stored] = sess?.[`warden.user.${scope}.key`] ?? []
    const id = Array.isArray(ids) && ids.length === 1 ? ids[0] : null
    if (id === null || typeof stored !== 'string' || !stored) return null
    const current = await salt(id)
    return typeof current === 'string' && equal(Buffer.from(current), Buffer.from(stored)) ? id : null
  }

  // Origin is absent or equals the base_url Rails would compute behind the proxy.
  function originOk(headers) {
    const origin = headers.origin
    if (origin === undefined || origin === '') return true
    const last = (name) => String(headers[name] ?? '').split(',').at(-1).trim()
    const scheme = last('x-forwarded-proto') || 'http'
    const host = last('x-forwarded-host') || String(headers.host ?? '')
    return origin === `${scheme}://${host.replace(scheme === 'https' ? /:443$/ : /:80$/, '')}`
  }

  /**
   * ActionController's verified_request?: GET and HEAD pass; anything else needs a matching Origin and
   * authenticity token. `path` is the escaped request path, `token` the authenticity_token from the body.
   */
  function verifyCsrf({ method, path, headers, token }, sess) {
    method = method.toUpperCase()
    if (method === 'GET' || method === 'HEAD') return true
    if (!sess || (config.csrf.origin_check && !originOk(headers))) return false
    const real = decodeToken(sess._csrf_token)
    if (real?.length !== 32) return false
    return [token, headers['x-csrf-token']].some((encoded) => {
      const t = decodeToken(encoded)
      if (t?.length === 32) return equal(t, real)
      if (t?.length !== 64) return false
      const u = Buffer.from(t.subarray(0, 32).map((b, i) => b ^ t[32 + i]))
      const valid = [real, hmac('sha256', real, '!real_csrf_token')]
      if (config.csrf.per_form) {
        valid.push(hmac('sha256', real, `${path.replace(/\/$/, '')}#${method.toLowerCase()}`))
      }
      return valid.some((v) => equal(u, v))
    })
  }

  return {
    session,
    railsSessionId,
    railsUserId,
    deviseUserId,
    verifyCsrf,
    decodeEntry,
    encodeEntry,
    cacheRead,
    /** Rails.cache.write; ttl in seconds, omitted never expires. */
    async cacheWrite(k, value, ttl) {
      const entry = encodeEntry(value, ttl)
      if (ttl > 0) await store().psetex(cacheKey(k), Math.round(ttl * 1000), entry)
      else await store().set(cacheKey(k), entry)
    },
    async cacheDelete(k) {
      await store().del(cacheKey(k))
    },
    /** Rails.cache.increment; ttl applies only when the key has no expiry yet (Redis 7+). */
    async cacheIncrement(k, by = 1, ttl) {
      const n = await store().incrby(cacheKey(k), by)
      if (ttl > 0) await store().expire(cacheKey(k), ttl, 'NX')
      return n
    },
  }
}

function decodeToken(s) {
  if (typeof s !== 'string' || !/^[A-Za-z0-9+/_-]+={0,2}$/.test(s)) return null
  return Buffer.from(s, 'base64') // accepts both alphabets
}

// --- Marshal -----------------------------------------------------------------
// The subset of Ruby's Marshal 4.8 that plain session and cache data uses; anything carrying a Ruby class
// is rejected. Strings without an encoding come back as Buffers.

const INT64 = 1n << 63n

function integer(big) {
  if (big < -INT64 || big >= INT64) fail('integer beyond 64 bits')
  return Number.isSafeInteger(Number(big)) ? Number(big) : big
}

export function marshalLoad(b) {
  if (b[0] !== 4 || b[1] !== 8) fail('bad Marshal data')
  let pos = 2
  let depth = 0
  const symbols = []
  const objects = []
  const pending = Symbol('cycle')

  const take = (n) => {
    if (n < 0 || n > b.length - pos) fail('bad Marshal data')
    return b.subarray(pos, (pos += n))
  }
  const byte = () => take(1)[0]
  const long = () => {
    const c = (byte() << 24) >> 24
    if (c === 0) return 0
    if (c > 4) return c - 5
    if (c < -4) return c + 5
    let x = 0
    for (let i = 0; i < Math.abs(c); i++) x += byte() * 256 ** i
    return c > 0 ? x : x - 256 ** -c
  }
  const count = () => {
    const n = long()
    if (n < 0 || n > b.length - pos) fail('bad Marshal data')
    return n
  }
  // reserve this object's back-reference index before its children take theirs
  const keep = (build) => {
    const slot = objects.push(pending) - 1
    return (objects[slot] = build())
  }

  function value() {
    if (++depth > 64) fail('bad Marshal data')
    const v = read()
    depth--
    return v
  }

  function read() {
    const t = String.fromCharCode(byte())
    switch (t) {
      case '0':
        return null
      case 'T':
        return true
      case 'F':
        return false
      case 'i':
        return long()
      case ':': {
        const s = take(long()).toString()
        symbols.push(s)
        return s
      }
      case ';':
        return symbols[long()] ?? fail('bad Marshal data')
      case '@': {
        const i = long()
        if (!(i >= 0 && i < objects.length) || objects[i] === pending) fail('bad Marshal data')
        return objects[i]
      }
      case 'I': {
        // value with instance variables: only string/symbol encodings
        const slot = objects.length
        let v = value()
        for (let n = count(); n > 0; n--) {
          const name = value()
          value()
          if (name !== 'E' && name !== 'encoding') fail('unsupported Marshal instance variable')
        }
        if (Buffer.isBuffer(v)) {
          try {
            v = objects[slot] = utf8.decode(v)
          } catch {} // not UTF-8: stays bytes
        }
        return v
      }
      case '"':
        return keep(() => Buffer.from(take(long())))
      case 'f':
        return keep(() => {
          const s = take(long()).toString()
          const f = { inf: Infinity, '-inf': -Infinity, nan: NaN }[s] ?? Number(s)
          if (Number.isNaN(f) && s !== 'nan') fail('bad Marshal data')
          return f
        })
      case 'l':
        return keep(() => {
          const sign = String.fromCharCode(byte())
          const le = take(long() * 2)
          let x = 0n
          for (let i = le.length - 1; i >= 0; i--) x = (x << 8n) | BigInt(le[i])
          return integer(sign === '-' ? -x : x)
        })
      case '[':
        return keep(() => Array.from({ length: count() }, value))
      case '{':
        return keep(() =>
          Object.fromEntries(
            Array.from({ length: count() }, () => {
              const k = value()
              if (!['string', 'number', 'bigint'].includes(typeof k)) fail('unsupported hash key')
              return [String(k), value()]
            })
          )
        )
      default:
        return fail(`unsupported Marshal type '${t}' (a custom Ruby class?)`)
    }
  }
  return value()
}

export function marshalDump(value) {
  const out = [Buffer.from([4, 8])]
  let wroteE = false
  let depth = 0
  const push = (...bytes) => out.push(Buffer.from(bytes))
  const long = (x) => {
    if (x === 0) return push(0)
    if (x > 0 && x < 123) return push(x + 5)
    if (x < 0 && x > -124) return push((x - 5) & 0xff)
    const buf = []
    for (let i = 1; i <= 4; i++) {
      buf.push(x & 0xff)
      x >>= 8
      if (x === 0) return push(i, ...buf)
      if (x === -1) return push(256 - i, ...buf)
    }
    fail('length out of range')
  }
  const raw = (s) => {
    const bytes = Buffer.from(s)
    long(bytes.length)
    out.push(bytes)
  }
  const int = (x) => {
    if (x >= -(2n ** 30n) && x < 2n ** 30n) {
      // Ruby's Marshal fixnum range
      push(0x69)
      return long(Number(x))
    }
    if (x < -INT64 || x >= INT64) fail('integer beyond 64 bits')
    const le = []
    for (let mag = x < 0n ? -x : x; mag > 0n; mag >>= 8n) le.push(Number(mag & 0xffn))
    if (le.length % 2) le.push(0)
    out.push(Buffer.from(`l${x < 0n ? '-' : '+'}`))
    long(le.length / 2)
    push(...le)
  }

  function write(v) {
    if (++depth > 64) fail('value nested too deeply')
    if (v === null) push(0x30)
    else if (typeof v === 'boolean') out.push(Buffer.from(v ? 'T' : 'F'))
    else if (typeof v === 'bigint') int(v)
    else if (Number.isSafeInteger(v)) int(BigInt(v))
    else if (typeof v === 'number') {
      out.push(Buffer.from('f'))
      raw(v === Infinity ? 'inf' : v === -Infinity ? '-inf' : Number.isNaN(v) ? 'nan' : String(v))
    } else if (typeof v === 'string') {
      out.push(Buffer.from('I"'))
      raw(v)
      long(1)
      if (wroteE) push(0x3b, 0)
      else {
        out.push(Buffer.from(':'))
        raw('E')
        wroteE = true
      }
      out.push(Buffer.from('T'))
    } else if (Buffer.isBuffer(v)) {
      out.push(Buffer.from('"'))
      raw(v)
    } else if (Array.isArray(v)) {
      out.push(Buffer.from('['))
      long(v.length)
      v.forEach(write)
    } else if (typeof v === 'object' && [Object.prototype, null].includes(Object.getPrototypeOf(v))) {
      const entries = Object.entries(v)
      out.push(Buffer.from('{'))
      long(entries.length)
      for (const [k, item] of entries) {
        write(k)
        write(item)
      }
    } else fail(`cannot Marshal ${v?.constructor?.name ?? typeof v}`)
    depth--
  }
  write(value)
  return Buffer.concat(out)
}
