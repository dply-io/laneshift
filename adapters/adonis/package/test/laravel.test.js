import assert from 'node:assert/strict'
import { createCipheriv, createHmac, randomBytes } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import {
  createLaravel,
  parseKey,
  serialize,
  unserialize,
  UndecodableSession,
} from '../laravel.js'

const f = JSON.parse(readFileSync(new URL('../../testdata/laravel-fixtures.json', import.meta.url)))
const plain = (v) => JSON.parse(JSON.stringify(v))

/** A laravel_session cookie for f.sessionId under `appKey`, as EncryptCookies writes it. */
function createCookie(appKey) {
  const key = parseKey(appKey)
  const name = createHmac('sha1', key).update('laravel_sessionv2').digest('hex')
  const iv = randomBytes(16)
  const cipher = createCipheriv('aes-256-cbc', key, iv)
  const value = Buffer.concat([cipher.update(`${name}|${f.sessionId}`), cipher.final()]).toString(
    'base64'
  )
  const mac = createHmac('sha256', key)
    .update(iv.toString('base64') + value)
    .digest('hex')
  const payload = JSON.stringify({ iv: iv.toString('base64'), value, mac, tag: '' })
  return `laravel_session=${Buffer.from(payload).toString('base64')}`
}

const redis = (entries) => ({
  store: new Map(Object.entries(entries)),
  async getBuffer(key) {
    return this.store.has(key) ? Buffer.from(this.store.get(key)) : null
  },
  async set(key, value) {
    this.store.set(key, value)
  },
  async del(key) {
    this.store.delete(key)
  },
})
const app = (options) =>
  createLaravel({
    appKey: f.keys.current,
    previousKeys: [f.keys.old],
    prefix: '',
    authenticateSession: false,
    ...options,
  })
const header = (name) => `laravel_session=${f.cookies[name]}`

test('reads real Laravel sessions from redis and database, php and json', async () => {
  for (const [serialization, stored] of Object.entries(f.stored)) {
    for (const lane of [
      app({ redis: redis({ [f.sessionId]: stored.redis }) }),
      app({ readRow: async () => ({ ...stored.row, last_activity: Date.now() / 1000 }) }),
    ]) {
      for (const cookie of ['cbc', 'gcm', 'oldKey']) {
        const session = await lane.session(header(cookie))
        assert.equal(session.userId, '42', `${serialization} ${cookie}`)
        assert.equal(session.csrfToken, f.token)
        assert.equal(session.data.name, 'Zoë 🚀')
        assert.deepEqual(plain(session.data.nested), f.data.nested)
        assert.equal(session.data.object.public, 'yes')
      }
    }
  }
})

test('guests: forged, foreign, expired or missing', async () => {
  const lane = app({ redis: redis({ [f.sessionId]: f.stored.php.redis }) })
  const tampered = f.cookies.cbc.slice(0, 40) + 'AAAA' + f.cookies.cbc.slice(44)
  for (const cookie of [
    '',
    `laravel_session=${tampered}`,
    header('unknownKey'),
    header('otherName'),
  ]) {
    assert.equal(await lane.session(cookie), null, cookie.slice(0, 40))
  }
  assert.equal(await app({ redis: redis({}) }).session(header('cbc')), null)
  const old = app({ readRow: async () => ({ ...f.stored.php.row, last_activity: 1 }) })
  assert.equal(await old.session(header('cbc')), null)
})

test('never guesses: a stored session it cannot read is an error', async () => {
  for (const value of ['garbage', 's:5:"abcde";', 'i:1;', 's:999:"x";']) {
    const lane = app({ redis: redis({ [f.sessionId]: value }) })
    await assert.rejects(lane.session(header('cbc')), UndecodableSession, value)
  }
})

test('the redis prefix is never guessed', () => {
  assert.throws(() => createLaravel({ appKey: f.keys.current, redis: redis({}) }), /cache prefix/)
})

test('CSRF like VerifyCsrfToken', async () => {
  const lane = app({ redis: redis({ [f.sessionId]: f.stored.php.redis }) })
  const session = await lane.session(header('cbc'))
  const check = (headers, body, current = session) =>
    lane.verifyCsrf({ method: 'POST', headers, body }, current)
  assert.ok(check({ 'x-csrf-token': f.token }))
  assert.ok(check({}, { _token: f.token }))
  assert.ok(check({ 'x-xsrf-token': f.cookies.xsrf }))
  assert.ok(!check({}))
  assert.ok(!check({ 'x-csrf-token': f.token.replace('t', 'u') }))
  assert.ok(!check({ 'x-xsrf-token': f.cookies.cbc }))
  assert.ok(!check({ 'x-csrf-token': f.token }, {}, null))
  assert.ok(lane.verifyCsrf({ method: 'GET', headers: {} }, null))
})

test('cache values round-trip like Laravel’s redis store', async () => {
  const client = redis({})
  const { cache } = app({ redis: client, prefix: 'p:' })
  for (const [name, { value, raw }] of Object.entries(f.cache)) {
    client.store.set(`p:${name}`, raw)
    assert.deepEqual(plain(await cache.get(name)), value, name)
    await cache.put(name, value, 60)
    assert.deepEqual(plain(unserialize(serialize(value))), value, name)
    if (name !== 'map') assert.equal(client.store.get(`p:${name}`), raw, name)
  }
  await cache.forget('int')
  assert.equal(await cache.get('int'), null)
})

test('sessions and the cache may be different Redis databases', async () => {
  const sessions = redis({ [f.sessionId]: f.stored.php.redis })
  const cacheRedis = redis({ flag: 'i:1;' })
  const lane = app({ redis: sessions, cacheRedis })
  assert.equal((await lane.session(header('cbc'))).userId, '42')
  assert.equal(await lane.cache.get('flag'), 1)
  await lane.cache.put('put', 'x', 60)
  assert.ok(cacheRedis.store.has('put') && !sessions.store.has('put'))
  await lane.cache.forget('flag')
  assert.ok(!cacheRedis.store.has('flag'))
})

const v = JSON.parse(
  readFileSync(new URL('../../../../tests/Fixtures/password_hash.json', import.meta.url))
)
const stored = (hash) => ({
  [f.sessionId]: serialize(
    JSON.stringify({
      login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d: 42,
      ...(hash === undefined ? {} : { password_hash_web: hash }),
    })
  ),
})
const key32 = `base64:${Buffer.alloc(32, 'k').toString('base64')}` // the vector's app key

test('a changed password ends the login, as AuthenticateSession does', async () => {
  assert.equal(v.app_key, key32)
  const cookie = createCookie(v.app_key)
  const user = async (hash, row) => {
    const lane = createLaravel({
      appKey: v.app_key,
      prefix: '',
      redis: redis(stored(hash)),
      readPassword: async (id) => (assert.equal(id, '42'), row),
    })
    const session = await lane.session(cookie)
    assert.equal(session.id, f.sessionId, 'the session itself is left alone')
    return session.userId
  }
  const row = { password: v.password }
  assert.equal(await user(v.password_hash_web, row), '42') // real Laravel's HMAC
  assert.equal(await user(v.password, row), '42') // older Laravel stored the hash itself
  assert.equal(await user(v.password_hash_web, { password: '$2y$changed' }), null)
  assert.equal(await user(v.password_hash_web, undefined), null) // no such user
  assert.equal(await user(undefined, row), null) // no hash to compare
  assert.equal(await user(v.password_hash_web, { password: null }), null)
  assert.equal(await user(undefined, { password: null }), '42') // no password: Laravel skips the check
})

test('the password check is on unless switched off, and needs a way to read it', () => {
  assert.throws(
    () => createLaravel({ appKey: f.keys.current, redis: redis({}), prefix: '' }),
    /readPassword/
  )
})
