import router from '@adonisjs/core/services/router'
import * as api from '../src/api.js'
import * as shop from '../src/shop.js'
import { serve } from '../src/pages.js'
import { maintenance } from '../src/maintenance.js'
import { LANE } from '../src/env.js'
import { work } from '../src/queue.js'

/** `php artisan down` takes this lane down too. */
const up = (handler) => (ctx) => (maintenance(ctx) ? undefined : handler(ctx))
const get = (path, handler) => router.get(path, up(handler))
const post = (path, handler) => router.post(path, up(handler))
const base = `/lane/${LANE}`

get(`${base}/session`, api.session)
post(`${base}/csrf`, api.csrf)
get(`${base}/info`, api.info)
get(`${base}/ping`, api.ping)
get(`${base}/products`, api.productList)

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
