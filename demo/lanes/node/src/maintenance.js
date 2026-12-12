// PreventRequestsDuringMaintenance for this lane: `php artisan down` (file driver) takes it down too.
import { createHmac, timingSafeEqual } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { DOWN_FILE } from './env.js'

export function downData() {
  try {
    return JSON.parse(readFileSync(DOWN_FILE, 'utf8'))
  } catch (error) {
    if (error.code === 'ENOENT') return null
    return {} // unreadable: fail closed
  }
}

const mac = (expires, secret) => createHmac('sha256', secret).update(String(expires)).digest('hex')
const glob = (pattern, value) =>
  new RegExp(`^${pattern.split('*').map((s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('.*')}$`).test(value)

function validBypass(header, secret) {
  const raw = /(?:^|;\s*)laravel_maintenance=([^;]*)/.exec(header ?? '')?.[1]
  if (!raw) return false
  try {
    const p = JSON.parse(Buffer.from(decodeURIComponent(raw), 'base64').toString())
    const want = Buffer.from(mac(p.expires_at, secret))
    const got = Buffer.from(String(p.mac))
    return p.expires_at >= Date.now() / 1000 && got.length === want.length && timingSafeEqual(got, want)
  } catch {
    return false
  }
}

/** Answers the request when the app is down; false = carry on. */
export function maintenance({ request, response }) {
  const down = downData()
  if (!down) return false
  const path = request.url().replace(/^\/+|\/+$/g, '') || '/'
  const except = ['lane/node/maintenance*', 'lane/node/features', 'lane/node/flags', 'lane/node/info', 'lane/node/logs', ...(down.except ?? [])]
  if (except.some((p) => glob(String(p).replace(/^\/+|\/+$/g, '') || '/', path))) return false
  if (down.secret && path === down.secret) {
    const expires = Math.floor(Date.now() / 1000) + 12 * 3600
    const value = Buffer.from(JSON.stringify({ expires_at: expires, mac: mac(expires, down.secret) })).toString('base64')
    response.header('set-cookie', `laravel_maintenance=${encodeURIComponent(value)}; Path=/; Max-Age=43200; HttpOnly; SameSite=Lax`)
    response.status(302).header('location', '/').send('')
    return true
  }
  if (down.secret && validBypass(request.header('cookie'), down.secret)) return false
  if (down.retry) response.header('retry-after', String(down.retry))
  if (down.refresh) response.header('refresh', String(down.refresh))
  const json = /[/+]json/.test((request.header('accept') ?? '').split(',')[0])
  const status = down.status || 503
  if (json) response.status(status).send({ message: 'Service Unavailable' })
  else if (down.redirect && path !== down.redirect.replace(/^\/+|\/+$/g, '')) response.status(302).header('location', `/${down.redirect.replace(/^\/+/, '')}`).send('')
  else response.status(status).header('content-type', 'text/html; charset=utf-8').send(down.template || '<!doctype html><title>Service Unavailable</title><h1>503 | Service Unavailable</h1>')
  return true
}
