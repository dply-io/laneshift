import router from '@adonisjs/core/services/router'
import * as api from '../src/api.js'
import * as shop from '../src/shop.js'
import * as data from '../src/data.js'
import * as state from '../src/state.js'
import * as crypto from '../src/crypto.js'
import * as ops from '../src/ops.js'
import * as storage from '../src/storage.js'
import * as realtime from '../src/realtime.js'
import * as inertia from '../src/inertia.js'
import { validateForm } from '../src/validate.js'
import { guarded } from '../src/http.js'
import { serve } from '../src/pages.js'
import { maintenance } from '../src/maintenance.js'
import { LANE } from '../src/env.js'
import { work } from '../src/queue.js'

/** `php artisan down` takes this lane down too. */
const up = (handler) => (ctx) => (maintenance(ctx) ? undefined : handler(ctx))
const get = (path, handler) => router.get(path, up(handler))
const post = (path, handler) => router.post(path, up(handler))
const base = `/lane/${LANE}`

const del = (path, handler) => router.delete(path, up(handler))
/** A write: the demo header or a CSRF token, as the PHP lane asks. */
const write = (path, handler) => post(`${base}${path}`, guarded(handler))
const read = (path, handler) => get(`${base}${path}`, handler)

read('/session', api.session)
post(`${base}/csrf`, api.csrf)
read('/info', api.info)
read('/ping', api.ping)
read('/products', api.productList)
read('/products/page', data.productsPage)
read('/sse', realtime.sse)
for (const p of [base, '']) {
  get(`${p}/search`, data.searchPage)
  get(`${p}/api/v2/products`, data.apiProducts)
  get(`${p}/api/products`, data.apiProducts)
  get(`${p}/export/products.csv`, data.exportCsv)
  get(`${p}/export/products.json`, data.exportJson)
}

// cache, locks, queue, rate limit, traces
read('/cache', state.cacheGet)
write('/cache', state.cachePut)
write('/cache/forget', state.cacheForget)
read('/cache/remember', state.cacheRemember)
write('/lock', state.lock)
write('/queue', state.queue)
for (const p of ['/limited', '/rate-limit']) read(p, state.limited)
del(`${base}/limited`, guarded(state.limitedReset))
write('/rate-limit/reset', state.limitedReset)
read('/trace', state.trace)
read('/logs', state.logs)

// signed URLs, Crypt, Hash, validation
read('/signed/link', crypto.signedLink)
read('/signed/download/:id', crypto.signedDownload)
write('/signed/verify', crypto.signedVerify)
write('/crypt/encrypt', crypto.cryptEncrypt)
write('/crypt/decrypt', crypto.cryptDecrypt)
write('/crypt/cookie', crypto.cookieSet)
read('/crypt/cookie', crypto.cookieGet)
write('/hash/make', crypto.hashMake)
write('/hash/check', crypto.hashCheck)
write('/validate', validateForm)

// storage
write('/upload', storage.upload)
read('/uploads', storage.uploads)
write('/uploads/delete', storage.remove)
read('/signed/*', storage.signedFile)
read('/s3/presign', storage.presign)

// flags, maintenance, canary, response cache
for (const p of ['/features', '/flags']) read(p, ops.features)
write('/features', ops.setFeature)
read('/maintenance', ops.maintenanceState)
write('/maintenance/down', ops.down)
write('/maintenance/up', ops.up)
read('/canary/state', ops.canaryState)
read('/canary/failing', ops.failingGet)
write('/canary/failing', ops.failingSet)
for (const action of ['set', 'promote', 'rollback']) {
  write(`/canary/${action}`, ops.canaryAct(action))
}
get('/demo/canary-live/hit-node', ops.canaryHit)
read('/rcache/catalog', data.catalog)
write('/rcache/product', data.updateProduct)
read('/tagged', data.tagged)
write('/tagged/forget', data.taggedForget)

// Sanctum
write('/tokens', ops.tokens)
read('/whoami', ops.whoami)
read('/protected', ops.protectedRoute)
read('/me', ops.me())
read('/me/export', ops.me('export'))

// broadcasting (the WebSockets themselves are attached in bin/server.js)
post(`${base}/broadcast`, realtime.send)
post(`${base}/broadcast/auth`, realtime.auth)
read('/broadcast/log', realtime.broadcastLog)
router.post('/apps/:app/events', realtime.receive) // lane-local: never routed through the proxy

// Inertia
read('/inertia', inertia.page)
get('/demo/inertia', inertia.page)
post(`${base}/inertia/items`, inertia.store)

for (const p of [base, '']) { // '' = this lane is the visitor's fallback lane
  get(`${p}/shop`, shop.shopIndex)
  get(`${p}/shop/:slug`, shop.shopShow)
  get(`${p}/cart`, shop.cart)
  get(`${p}/checkout`, shop.checkout)
  get(`${p}/order/:id`, shop.order)
}

// Not native yet: PHP answers, and the badge says so. A 307 keeps the method, body and token headers.
router.any(`${base}/*`, ({ request, response }) =>
  response.status(307).header('location', `/lane/php/${request.url(true).slice(base.length + 1)}`).send('')
)
router.any('*', up(serve))

work()
