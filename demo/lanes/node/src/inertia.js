// /lane/node/inertia: InertiaDemoController's page, spoken in Inertia's protocol. Items live in the
// cache key PHP uses; errors and the toast go through the Laravel session.
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { xxhash128 } from 'hash-wasm'
import { unserialize } from '../../../../adapters/adonis/package/laravel.js'
import { editSession, splitArray, joinArray, raw } from '../../../../adapters/adonis/package/laravel_formats.js'
import { CACHE_PREFIX, DEMO, LANE } from './env.js'
import { redis, sessionOf, csrfOk, userOf } from './laravel.js'
import { cache } from './state.js'
import { load, fill } from './pages.js'
import { escape } from './html.js'
import { clean } from './http.js'

const KEY = 'demo:inertia:items'
const BASE = `/lane/${LANE}/inertia`

const manifest = () => readFileSync(path.join(DEMO, 'public/build/manifest.json'))
const version = () => xxhash128(manifest())
const items = async () => JSON.parse((await cache.get(KEY)) || '[]')

/** Lanes cannot create a session: PHP does, then sends the visitor back. */
function needSession({ request, response }, back) {
  const to = `/demo/inertia/start?to=${encodeURIComponent(back)}`
  return request.header('x-inertia') ? response.status(409).header('x-inertia-location', to).send('') : response.status(302).header('location', to).send('')
}

/** Store::ageFlashData over the raw session: forget `_flash.old`, then old = new. */
function age(map) {
  const flash = splitArray(map.get(raw('_flash')))
  const list = (k) => Object.values(unserialize(Buffer.from(flash.get(raw(k)) ?? 'a:0:{}', 'latin1')))
  const [old, fresh] = [list('old'), list('new')]
  if (!old.length && !fresh.length) return
  for (const key of old) {
    const [top, sub] = String(key).split('.')
    if (!sub) map.delete(raw(top))
    else if (map.has(raw(top))) {
      const nested = splitArray(map.get(raw(top)))
      nested.delete(raw(sub))
      map.set(raw(top), joinArray(nested))
    }
  }
  flash.set(raw('old'), raw(fresh))
  flash.set(raw('new'), raw([]))
  map.set(raw('_flash'), joinArray(flash))
}

export async function page(ctx) {
  const { request, response } = ctx
  const started = performance.now()
  response.header('x-served-by', LANE).header('cache-control', 'no-cache, private')
  const session = await sessionOf(request)
  if (!session) return needSession(ctx, request.url(true))

  const inertia = !!request.header('x-inertia')
  const current = await version()
  if (inertia && request.header('x-inertia-version') !== current) {
    return response.status(409).header('x-inertia-location', request.url(true)).send('')
  }

  const data = session.data
  const bag = data.errors?.bags?.default?.messages ?? {}
  const errors = Object.fromEntries(Object.entries(bag).map(([field, m]) => [field, Object.values(m)[0]]))
  const flash = data.inertia?.flash_data
  if (data._flash?.old?.length || data._flash?.new?.length) await editSession(redis, CACHE_PREFIX, session.id, age)

  const user = userOf(session)
  const all = await items()
  const only = request.header('x-inertia-partial-component') === 'Demo/Items' ? request.header('x-inertia-partial-data')?.split(',') : null
  const byLane = {}
  for (const i of all) byLane[i.lane] = (byLane[i.lane] ?? 0) + 1
  let props = {
    errors, auth: { user: user ? { id: user.id, name: user.name, email: user.email } : null }, lane: LANE, base: BASE, items: all, total: all.length,
    server_time: new Date().toISOString().replace(/\.\d+Z$/, '+00:00'), old: { ...(data._old_input ?? {}) },
    served_ms: Math.round((performance.now() - started) * 100) / 100,
  }
  if (only) props = { errors, ...Object.fromEntries(Object.entries({ ...props, stats: { by_lane: byLane } }).filter(([k]) => only.includes(k))) }
  const object = {
    component: 'Demo/Items', props, url: request.url(true), version: current, sharedProps: ['errors', 'auth'],
    ...(only ? {} : { deferredProps: { default: ['stats'] } }),
    ...(flash ? { flash: { ...flash } } : {}),
  }
  response.header('vary', 'X-Inertia')
  if (inertia) return response.header('x-inertia', 'true').send(object)

  const shell = load()?.pages['/demo/inertia/shell']
  if (!shell) return response.status(503).send({ lane: LANE, error: 'inertia page shell not exported: run php artisan demo:export-pages' })
  const entry = JSON.parse(manifest())['resources/js/inertia.js'] ?? {}
  const assets = (entry.css ?? []).map((f) => `<link rel="stylesheet" href="/build/${escape(f)}">`).join('') +
    (entry.file ? `<script type="module" src="/build/${escape(entry.file)}"></script>` : '')
  const json = JSON.stringify(object).replaceAll('/', '\\/') // as json_encode: no "</script>" inside
  const html = (await fill(request, shell)).replace('<!--ls-inertia-->', () => `${assets}<script data-page="app" type="application/json">${json}</script><div id="app"></div>`)
  return response.header('content-type', 'text/html; charset=UTF-8').send(html)
}

/** required|string|min:3|max:40 and required|integer|between:1,99. */
function check({ name, qty }) {
  const errors = {}
  const n = typeof name === 'string' ? [...name].length : 0
  if (name === null || name === undefined) errors.name = 'The name field is required.'
  else if (typeof name !== 'string') errors.name = 'The name field must be a string.'
  else if (n < 3) errors.name = 'The name field must be at least 3 characters.'
  else if (n > 40) errors.name = 'The name field must not be greater than 40 characters.'
  if (qty === null || qty === undefined) errors.qty = 'The qty field is required.'
  else if (!/^[+-]?(0|[1-9]\d*)$/.test(String(qty))) errors.qty = 'The qty field must be an integer.'
  else if (Number(qty) < 1 || Number(qty) > 99) errors.qty = 'The qty field must be between 1 and 99.'
  return errors
}

/** ViewErrorBag as PHP serializes it (protected properties keep their \0*\0 prefix). */
function errorBag(errors) {
  const object = (name, props) => `O:${name.length}:"${name}"${joinArray(new Map(props)).slice(1)}`
  const hidden = (k) => raw(`\0*\0${k}`)
  const messages = object('Illuminate\\Support\\MessageBag', [
    [hidden('messages'), raw(Object.fromEntries(Object.entries(errors).map(([k, v]) => [k, [v]])))],
    [hidden('format'), raw(':message')],
  ])
  return object('Illuminate\\Support\\ViewErrorBag', [[hidden('bags'), joinArray(new Map([[raw('default'), messages]]))]])
}

export async function store(ctx) {
  const { request, response } = ctx
  response.header('x-served-by', LANE)
  const session = await sessionOf(request)
  if (!session) return needSession(ctx, BASE) // a POST URL cannot be revisited
  if (!(await csrfOk(request))) return response.status(419).send({ lane: LANE, message: 'CSRF token mismatch.' })

  const given = clean(request.body())
  const errors = check(given)
  const valid = !Object.keys(errors).length
  if (valid) {
    const all = await items()
    all.push({ id: all.length + 1, name: given.name, qty: Number(given.qty), lane: LANE })
    await cache.put(KEY, JSON.stringify(all.slice(-20)), 300)
  }
  await editSession(redis, CACHE_PREFIX, session.id, (map) => {
    const keys = []
    if (valid) {
      const bucket = splitArray(map.get(raw('inertia')))
      bucket.set(raw('flash_data'), raw({ toast: `Added ${given.name} (${LANE} lane)` }))
      map.set(raw('inertia'), joinArray(bucket))
      keys.push('inertia.flash_data')
    } else {
      map.set(raw('errors'), errorBag(errors))
      map.set(raw('_old_input'), raw({ name: given.name ?? null, qty: given.qty ?? null }))
      keys.push('errors', '_old_input')
    }
    // flashed by the previous request, from the next one's point of view
    const flash = splitArray(map.get(raw('_flash')))
    const old = Object.values(unserialize(Buffer.from(flash.get(raw('old')) ?? 'a:0:{}', 'latin1')))
    flash.set(raw('old'), raw([...new Set([...old, ...keys])]))
    if (!flash.has(raw('new'))) flash.set(raw('new'), raw([]))
    map.set(raw('_flash'), joinArray(flash))
  })
  return response.status(302).header('location', BASE).send('')
}
