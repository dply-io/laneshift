import { test } from 'node:test'
import assert from 'node:assert/strict'
import { toProxyConfig } from '../proxy_config.js'

const base = { app_url: 'http://127.0.0.1:3333', lanes: { go: { url: 'http://127.0.0.1:7002' } } }

test('adonis is the origin, named node, and the fallback', () => {
  const out = toProxyConfig({ ...base, routes: [{ path: '/go/*', lane: 'go' }], shadow: { sample: 1 } })
  assert.equal(out.origin, 'node')
  assert.equal(out.lanes.php, undefined)
  assert.equal(out.lanes.node.url, base.app_url)
  assert.equal(out.fallback_lane, 'node')
  assert.deepEqual(out.shadow, { sample: 1 })
  assert.equal(out.app_url, undefined)
})

test('the origin claims every capability', () => {
  const out = toProxyConfig({ app_url: 'http://127.0.0.1:1' })
  assert.deepEqual(out.lanes.node.capabilities, ['*'])
})

test('rejects bad routes, lanes and urls', () => {
  assert.throws(() => toProxyConfig({ ...base, routes: [{ path: 'x', lane: 'go' }] }), /path/)
  assert.throws(() => toProxyConfig({ ...base, routes: [{ path: '/x', lane: 'rust' }] }), /unknown lane/)
  assert.throws(() => toProxyConfig({ ...base, routes: [{ path: '/x', lane: 'toString' }] }), /unknown lane/)
  const cached = (cache) => ({ ...base, routes: [{ path: '/x', lane: 'go', cache }] })
  assert.throws(() => toProxyConfig(cached({ ttl: 60 })), /vary/)
  assert.doesNotThrow(() => toProxyConfig(cached({ ttl: 60, vary: ['Cookie'] })))
  assert.throws(() => toProxyConfig({ app_url: '' }), /invalid url/)
  assert.throws(() => toProxyConfig({ ...base, fallback_lane: 'zz' }), /fallback_lane/)
})

test('login, logout, registration and password paths are exported as pins', () => {
  const own = { path: '/konto/anmelden', reason: 'auth' }
  const { pins } = toProxyConfig({ ...base, pins: [own] })
  for (const path of ['/login', '/logout', '/register', '/signup', '/forgot-password', '/password/*']) {
    assert.deepEqual(pins.find((pin) => pin.path === path), { path, reason: 'auth' })
  }
  assert.deepEqual(pins.at(-1), own) // the app's own pins stay
})
