/** AdonisJS as a lane next to a Laravel origin (e2e-laravel.sh): the origin's formats win. */
import router from '@adonisjs/core/services/router'
import redis from '@adonisjs/redis/services/main'
// @ts-expect-error no types; the driver lucid already installs
import Database from 'better-sqlite3'
import type { HttpContext } from '@adonisjs/core/http'
import { createLaravel, type LaravelSession } from 'laneshift-adonis/laravel'
import { lane } from '#app/lane'

// The database session driver: one row from Laravel's sessions table. Opened on first use,
// because the origin creates the file.
let database: any
const readRow = async (id: string) => {
  database ??= new Database(process.env.ORIGIN_DATABASE!, { readonly: true })
  return database.prepare('select payload, last_activity from sessions where id = ?').get(id) as any
}

const laravel = createLaravel({
  appKey: process.env.LARAVEL_APP_KEY!,
  readRow: process.env.ORIGIN_DATABASE ? readRow : undefined,
  redis: redis.connection().ioConnection, // adds the same key prefix as the origin's
  prefix: 'laravel_cache:',
  authenticateSession: false, // the demo origin does not use it
})

/** The logged-in user, with CSRF checked on unsafe methods. */
const auth =
  (handler: (ctx: HttpContext, session: LaravelSession) => Promise<object>) =>
  async (ctx: HttpContext) => {
    const session = await laravel.session(ctx.request.header('cookie'))
    if (!session?.userId) return ctx.response.unauthorized({ lane, message: 'Unauthenticated.' })
    const request = { method: ctx.request.method(), headers: ctx.request.headers(), body: ctx.request.body() }
    if (!laravel.verifyCsrf(request, session)) {
      return ctx.response.status(419).send({ lane, message: 'CSRF token mismatch.' })
    }
    return handler(ctx, session)
  }

router.get('/whoami', auth(async (_, session) => ({ lane, userId: session.userId })))
router.get(
  '/cache/:key',
  auth(async ({ params }) => ({ lane, value: await laravel.cache.get(params.key) }))
)
router.post(
  '/cache/:key',
  auth(async ({ params, request }) => {
    await laravel.cache.put(params.key, request.input('value'), 300)
    return { lane, ok: true }
  })
)
