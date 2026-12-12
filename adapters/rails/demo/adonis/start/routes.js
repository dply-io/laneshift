// The demo's AdonisJS lane: whoami and visit, under /adonis and the movable /api.
import { fileURLToPath } from 'node:url'
import { DatabaseSync } from 'node:sqlite'
import router from '@adonisjs/core/services/router'
import redis from '@adonisjs/redis/services/main'
import { open } from 'laneshift-rails-node'

const env = (key, file) => process.env[key] || fileURLToPath(new URL(file, import.meta.url))
const rails = open(env('LANESHIFT_CONFIG', '../../storage/laneshift/config.json'), {
  redis: redis.connection().ioConnection,
})
const db = new DatabaseSync(env('DEMO_DB', '../../storage/development.sqlite3'), { readOnly: true, timeout: 5000 })
const version = (await import('@adonisjs/core/package.json', { with: { type: 'json' } })).default.version

router.use([() => import('@adonisjs/core/bodyparser_middleware')])

// Rails 8 authentication: signed cookie, then the `sessions` row. The raw Cookie header goes to the helper:
// Adonis's own cookie reader, session and Shield would not understand Rails' cookies.
async function currentUser({ request, response }) {
  const id = await rails.railsUserId(
    request.header('cookie'),
    (sid) => db.prepare('SELECT user_id FROM sessions WHERE id = ?').get(sid)?.user_id
  )
  if (id === null) return void response.status(401).send('Unauthenticated.')
  return db.prepare('SELECT id, email_address AS email FROM users WHERE id = ?').get(id)
}

async function whoami(ctx) {
  const user = await currentUser(ctx)
  if (!user) return
  const out = { lane: 'adonis', runtime: `AdonisJS ${version} on Node ${process.versions.node}`, user: { ...user }, visits: 0 }
  for (const key of ['greeting', 'visits', 'last_write']) {
    const value = await rails.cacheRead(key)
    if (value !== null) out[key] = value
  }
  return out
}

async function visit(ctx) {
  const { request, response } = ctx
  const session = await rails.session(request.header('cookie'))
  const token = request.input('authenticity_token')
  const ok = rails.verifyCsrf(
    { method: request.method(), path: request.url(), headers: request.headers(), token },
    session
  )
  if (!ok) return void response.status(422).send('Invalid authenticity token.')
  const user = await currentUser(ctx)
  if (!user) return
  await rails.cacheIncrement('visits', 1, 3600)
  await rails.cacheWrite('last_write', { lane: 'adonis', by: user.email }, 3600)
  response.redirect().status(303).toPath('/?lane=adonis&wrote=1')
}

router.get('/__laneshift/health', () => ({ ok: true, lane: 'adonis' }))
for (const prefix of ['/adonis', '/api']) {
  // /api/* is the route the proxy can move between runtimes
  router.get(`${prefix}/whoami`, whoami)
  router.post(`${prefix}/visit`, visit)
}
