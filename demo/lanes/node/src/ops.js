// Flags, maintenance, canary and Sanctum tokens, as LaneParityController does them.
import { createHash, randomInt, timingSafeEqual } from 'node:crypto'
import { execFile } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { promisify } from 'node:util'
import { crc32 } from 'node:zlib'
import { CACHE_PREFIX, CONFIG, DEMO, DOWN_FILE, LANE, REDIS_PREFIX } from './env.js'
import { db } from './db.js'
import { redis, sessionOf } from './laravel.js'
import { cache } from './state.js'
import { downData } from './maintenance.js'
import { reply, input, text, userId } from './http.js'

// ---- feature flags (Laneshift\Flags) ------------------------------------------------------------

const FLAGS = ['new-checkout', 'dark-banner', 'lane-banner']
const FLAG = 'laneshift:feature:'
const INDEX = 'laneshift:feature-index'

const list = (v) => Object.values(v ?? []).map(String)
const normalize = (f) => ({
  enabled: !!f.enabled,
  percentage: Math.max(0, Math.min(100, Math.trunc(Number(f.percentage ?? 100)))),
  users: list(f.users),
  lanes: list(f.lanes),
})
async function flag(name) {
  const v = await cache.get(FLAG + name)
  if (typeof v === 'boolean') return normalize({ enabled: v })
  return v && typeof v === 'object' ? normalize(v) : null
}
export const bucket = (name, user) => crc32(`${name}:${user}`) % 100
function on(name, f, user) {
  if (!f?.enabled) return false
  if (user && f.users.includes(user)) return true
  if (f.lanes.length && !f.lanes.includes(LANE)) return false
  if (f.percentage >= 100) return true
  return f.percentage > 0 && !!user && bucket(name, user) < f.percentage
}
const names = async () => list(await cache.get(INDEX))

export async function features({ request, response }) {
  const user = (await userId(request)) ?? ''
  const rows = []
  for (const name of new Set([...FLAGS, ...(await names())])) {
    const f = await flag(name)
    const active = on(name, f, user)
    rows.push({ name, exists: f !== null, enabled: f?.enabled ?? false, percentage: f?.percentage ?? 0, users: f?.users ?? [], lanes: f?.lanes ?? [],
      on_for_you: active, your_bucket: user ? bucket(name, user) : null, value: f, active, cache_key: CACHE_PREFIX + FLAG + name })
  }
  return reply(response, { user_id: user, banner: on('lane-banner', await flag('lane-banner'), user), redis_hash: `${CACHE_PREFIX}${FLAG}*`, flags: rows })
}

export async function setFeature(ctx) {
  const { request, response } = ctx
  const name = text(request, 'name')
  const percentage = Number(input(request, 'percentage') ?? 100)
  if (!FLAGS.includes(name) || !(percentage >= 0 && percentage <= 100)) {
    return reply(response, { error: 'unknown flag or percentage outside 0..100', flags: FLAGS }, 422)
  }
  const enabled = [true, 1, '1', 'true', 'on', 'yes'].includes(input(request, 'enabled'))
  await cache.forever(FLAG + name, normalize({ enabled, percentage, users: [input(request, 'users') ?? []].flat() }))
  await cache.forever(INDEX, [...new Set([...(await names()), name])])
  return features(ctx)
}

// ---- maintenance -------------------------------------------------------------------------------

export function maintenanceState({ request, response }) {
  const p = downData()
  const probe = text(request, 'path', 'search')
  const trim = (s) => String(s).replace(/^\/+|\/+$/g, '') || '/'
  const glob = (g) => new RegExp(`^${trim(g).split('*').map((s) => s.replace(/[.+?^${}()|[\]\\]/g, '\\$&')).join('.*')}$`)
  let decision = null
  if (p) {
    if ((p.except ?? []).some((e) => glob(e).test(trim(probe)))) decision = { decision: 'pass' }
    else if (p.redirect && trim(p.redirect) !== trim(probe)) decision = { decision: 'redirect', status: 302, headers: { Location: p.redirect } }
    else {
      const headers = {}
      if (p.retry) headers['Retry-After'] = String(p.retry)
      if (p.refresh) headers.Refresh = String(p.refresh)
      decision = { decision: 'down', status: p.status ?? 503, headers }
    }
  }
  return reply(response, {
    down: p !== null, file: DOWN_FILE, retry: p?.retry ?? null, secret: !!p?.secret, status: p?.status ?? null,
    payload: p && { status: p.status ?? 503, retry: p.retry ?? null, refresh: p.refresh ?? null, redirect: p.redirect ?? null, secret: !!p.secret, except: p.except ?? [], template: !!p.template },
    probe, for_this_request: decision,
  })
}

// Laravel's own command, so the down file is exactly what every lane already honours.
const artisan = (...args) => promisify(execFile)('php', ['artisan', ...args], { cwd: DEMO, timeout: 20000 })

export const down = async (ctx) => (await artisan('down', '--retry=30', '--secret=letmein'), maintenanceState(ctx))
export const up = async (ctx) => (await artisan('up'), maintenanceState(ctx))

// ---- canary (Laneshift\Canary) -----------------------------------------------------------------

const canaries = () => Object.values(JSON.parse(readFileSync(CONFIG, 'utf8')).routes ?? {}).filter((r) => r.canary)
const canaryKey = (r) => `${CACHE_PREFIX}laneshift:canary:${createHash('md5').update(`${(r.methods ?? []).map((m) => m.toUpperCase()).join(',')}|${r.path}`).digest('hex')}`
const canaryFor = (path) => (path ? canaries().find((r) => r.path === path) : canaries()[0])
const stamp = (v) => (!v ? null : /^\d+$/.test(v) ? Number(v) : Math.floor(Date.parse(v) / 1000) || null)

async function canaryBody(response, route) {
  const h = await redis.hgetall(canaryKey(route))
  const live = { percent: h.percent === undefined ? null : Number(h.percent), rolled_back_at: stamp(h.rolled_back_at), reason: h.reason || null, updated_at: stamp(h.updated_at) }
  return reply(response, { path: route.path, key: REDIS_PREFIX + canaryKey(route), config: route.canary, live, effective: live.percent ?? Number(route.canary.percent) })
}

export function canaryState({ request, response }) {
  const route = canaryFor(text(request, 'path'))
  return route ? canaryBody(response, route) : reply(response, { error: 'no such canary route' }, 404)
}

export const canaryAct = (action) => async ({ request, response }) => {
  const route = canaryFor(text(request, 'path'))
  if (!route) return reply(response, { error: 'no such canary route' }, 404)
  const key = canaryKey(route)
  const now = Math.floor(Date.now() / 1000)
  if (action === 'rollback') await redis.hset(key, { percent: 0, rolled_back_at: now, reason: 'manual', updated_at: now })
  else {
    const percent = action === 'promote' ? 100 : Number(input(request, 'percent') ?? NaN)
    if (!(percent >= 0 && percent <= 100)) return reply(response, { error: 'percent must be 0-100' }, 422)
    await redis.hset(key, { percent: Math.trunc(percent), updated_at: now })
    await redis.hdel(key, 'rolled_back_at', 'reason') // a manual set re-arms a rolled-back canary
  }
  return canaryBody(response, route)
}

const FAILING = 'laneshift:node-canary-failing'
export const canaryFailing = async () => !!(await cache.get(FAILING))
export const failingGet = async ({ response }) => reply(response, { failing: await canaryFailing() })
export async function failingSet(ctx) {
  await cache.forever(FAILING, ctx.request.input('on') === '1')
  return failingGet(ctx)
}
export async function canaryHit({ response }) {
  return (await canaryFailing())
    ? reply(response, { ok: false, error: 'induced failure' }, 500)
    : reply(response, { ok: true })
}

// ---- Sanctum (HasApiTokens::createToken and the guard) -----------------------------------------

db.exec('CREATE TABLE IF NOT EXISTS personal_access_tokens (id INTEGER PRIMARY KEY AUTOINCREMENT, tokenable_type VARCHAR NOT NULL, tokenable_id INTEGER NOT NULL, name TEXT NOT NULL, token VARCHAR(64) NOT NULL UNIQUE, abilities TEXT, last_used_at DATETIME, expires_at DATETIME, created_at DATETIME, updated_at DATETIME)')

const sha256 = (s) => createHash('sha256').update(s).digest('hex')
const sqlTime = (ms = Date.now()) => new Date(ms).toISOString().slice(0, 19).replace('T', ' ')
const ALNUM = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789'

export async function tokens({ request, response }) {
  const uid = (await sessionOf(request))?.userId
  if (!uid) return reply(response, { error: 'log in to the shop first (demo@example.com / password): tokens belong to the logged-in user' }, 401)
  const given = [input(request, 'abilities') ?? ['read']].flat().filter((a) => typeof a === 'string')
  const abilities = given.length ? given : ['read']
  const name = text(request, 'name') || `${LANE}-lane-demo`
  const minutes = Math.trunc(Number(input(request, 'minutes') || input(request, 'expires_minutes') || 0))
  const entropy = Array.from({ length: 40 }, () => ALNUM[randomInt(ALNUM.length)]).join('')
  const plain = entropy + crc32(entropy).toString(16).padStart(8, '0')
  const now = sqlTime()
  const id = Number(db.prepare('INSERT INTO personal_access_tokens (tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?)')
    .run('App\\Models\\User', Number(uid), name, sha256(plain), JSON.stringify(abilities), minutes > 0 ? sqlTime(Date.now() + minutes * 60000) : null, now, now).lastInsertRowid)
  return reply(response, { token: `${id}|${plain}`, id, name, abilities, note: 'shown once; stored as sha256 in personal_access_tokens, same as Sanctum' })
}

const sameHash = (a, b) => a.length === b.length && timingSafeEqual(Buffer.from(a), Buffer.from(b))

/** A Bearer token, else the session user; null is a guest. */
async function who(request) {
  const bearer = /^Bearer\s+(.+)$/i.exec(request.header('authorization') ?? '')?.[1]
  if (bearer) {
    const [id, ...rest] = bearer.split('|')
    const t = /^\d+$/.test(id) && db.prepare('SELECT * FROM personal_access_tokens WHERE id = ?').get(Number(id))
    const now = sqlTime()
    if (!t || !sameHash(t.token, sha256(rest.join('|'))) || (t.expires_at && t.expires_at < now)) return null
    db.prepare('UPDATE personal_access_tokens SET last_used_at = ? WHERE id = ?').run(now, t.id)
    return { auth: 'token', user_id: Number(t.tokenable_id), token: t.name, token_id: Number(t.id), abilities: JSON.parse(t.abilities || '[]'), last_used_at: now, via_session: false }
  }
  const uid = await userId(request)
  return uid ? { auth: 'session', user_id: Number(uid), abilities: ['*'], via_session: true } : null
}
const can = (w, ability) => w.abilities.includes('*') || w.abilities.includes(ability)

export async function whoami({ request, response }) {
  return reply(response, { who: (await who(request)) ?? { auth: 'guest', user_id: null } })
}

export async function protectedRoute({ request, response }) {
  const need = text(request, 'ability', 'read')
  const w = await who(request)
  if (!w) return reply(response, { error: 'Unauthenticated.', need }, 401)
  if (!can(w, need)) return reply(response, { error: 'token lacks ability', need, who: w }, 403)
  return reply(response, { ok: true, need, who: w })
}

/** /me and /me/export answer with Sanctum's own 401/403 messages. */
export const me = (ability) => async ({ request, response }) => {
  const w = await who(request)
  if (!w) return response.status(401).header('x-served-by', LANE).send({ message: 'Unauthenticated.' })
  if (ability && !can(w, ability)) return response.status(403).header('x-served-by', LANE).send({ message: 'Invalid ability provided.' })
  return reply(response, { user_id: w.user_id, token_id: w.token_id ?? null, name: w.token ?? null, abilities: w.abilities, last_used_at: w.last_used_at ?? null, via_session: w.via_session })
}
