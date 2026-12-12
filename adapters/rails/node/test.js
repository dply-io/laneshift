// node test.js        -- decodes ../test/vectors.json: bytes produced by Rails itself (../test/vectors.rb).
// node test.js emit   -- encodes ../test/writes.json as cache entries, for ../test/writes.rb.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRails, marshalDump, marshalLoad } from './index.js'

const read = (name) => readFileSync(new URL(`../test/${name}`, import.meta.url), 'utf8')
const all = JSON.parse(read('vectors.json'))
const v = all.cookie

const lane = (vec, { now, cookie = '_app_session' } = {}) =>
  createRails(
    {
      session: { store: 'cookie', cookie, key: vec.key },
      signed_cookie: { key: vec.signed_key, digest: vec.signed_digest.toLowerCase() },
      csrf: { per_form: true, origin_check: true },
    },
    { now }
  )

if (process.argv[2] === 'emit') {
  // integer literals beyond 2^53 must stay integers
  const values = JSON.parse(read('writes.json'), (_, value, { source }) =>
    typeof value === 'number' && /^-?\d+$/.test(source) && !Number.isSafeInteger(value) ? BigInt(source) : value
  )
  for (const value of values) console.log(`ENTRY ${lane(v).encodeEntry(value, 3600).toString('base64')}`)
  process.exit()
}

const rails = lane(v)
const { cookie, global, per_form: perForm, salt } = v.login
const session = await rails.session(cookie)
assert.equal(session.greeting, 'héllo/wörld')
assert.equal(await rails.deviseUserId(session, 'user', () => salt), 1)
assert.equal(await rails.deviseUserId(session, 'user', () => '$2a$12$somethingelse'), null)
assert.equal(await rails.deviseUserId(session, 'user', () => null), null)
assert.equal(rails.railsSessionId(cookie), 42)
assert.equal(await rails.railsUserId(cookie, (sid) => (sid === 42 ? 7 : null)), 7)

// tampered, wrong purpose, expired
assert.equal(await rails.session(cookie.replace('_app_session=', '_app_session=AAAA')), null)
assert.equal(await lane(v, { cookie: '_other' }).session(cookie.replace('_app_session=', '_other=')), null)
const forged = cookie.replace(/(session_id=[^;]*)[0-9a-f](;|$)/, '$1x$2')
assert.notEqual(forged, cookie)
assert.equal(rails.railsSessionId(forged), null)
assert.equal(lane(v, { now: () => Date.now() + 25 * 366 * 86400e3 }).railsSessionId(cookie), null)
assert.equal(await rails.session(undefined), null)

const csrf = (path, header, token, origin, method = 'POST', s = session) => {
  const headers = { host: 'app.test' }
  if (header) headers['x-csrf-token'] = header
  if (origin) headers.origin = origin
  return rails.verifyCsrf({ method, path, headers, token }, s)
}
for (const [name, want, ...args] of [
  ['global header', true, '/submit', global],
  ['global param', true, '/anything', null, global],
  ['per-form', true, '/submit', null, perForm, 'http://app.test'],
  ['per-form, wrong path', false, '/other', null, perForm],
  ['per-form, wrong method', false, '/submit', null, perForm, null, 'DELETE'],
  ['raw session token', true, '/x', session._csrf_token],
  ['missing', false, '/submit'],
  ['other session', false, '/submit', v.guest.global],
  ['garbage', false, '/submit', '!!!'],
  ['cross origin', false, '/submit', global, null, 'http://evil.test'],
  ['null origin', false, '/submit', global, null, 'null'],
  ['no session', false, '/submit', global, null, null, 'POST', null],
  ['GET', true, '/submit', null, null, null, 'GET', null],
]) assert.equal(csrf(...args), want, `csrf ${name}`)

const c = all.cache
const data = lane(c).decodeEntry(Buffer.from(c.login.redis_value, 'base64'))
assert.equal(data.greeting, 'héllo/wörld')
assert.equal(await lane(c).deviseUserId(data, 'user', () => c.login.salt), 1)
assert.ok(lane(c).verifyCsrf({ method: 'POST', path: '/submit', headers: {}, token: c.login.per_form }, data))

for (const [name, { raw, json }] of Object.entries(v.cache)) {
  let got = rails.decodeEntry(Buffer.from(raw, 'base64'))
  if (name === 'binary') got = got.toString('base64')
  assert.equal(JSON.stringify(got), JSON.stringify(json), `cache ${name}`)
}
assert.ok(v.expired_entry)
assert.equal(rails.decodeEntry(Buffer.from(v.expired_entry, 'base64')), null)

const input = { a: [0, 122, 123, -123, -124, 70000, 2 ** 30 - 1, 2 ** 30, -(2n ** 63n), 2n ** 63n - 1n, 2.5, true, false, null, 'é', Buffer.from([0xff])] }
assert.deepEqual(marshalLoad(marshalDump(input)), input)
for (const bad of ['', '\x04\x08', '\x04\x08[\x7f', '\x04\x08o:\x06X\x00', '\x04\x08[\x06@\x00']) {
  assert.throws(() => marshalLoad(Buffer.from(bad, 'latin1')), bad)
}
assert.throws(() => marshalDump(new Date()))
console.log('ok')
