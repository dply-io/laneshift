// Regenerates ../testdata/cache-fixtures.json with the real bentocache (what @adonisjs/cache is),
// for the PHP and Ruby cache readers. Needs redis: REDIS_PORT=6379 node scripts/cache-fixtures.mjs
import { writeFileSync } from 'node:fs'
import { BentoCache, bentostore } from 'bentocache'
import { redisDriver } from 'bentocache/drivers/redis'
import { Redis } from 'ioredis'

const prefix = 'ls-adonis-vectors:'
const redis = new Redis({
  port: Number(process.env.REDIS_PORT ?? 6379),
  db: 14,
  keyPrefix: prefix,
})
const cache = new BentoCache({
  default: 'shared',
  stores: { shared: bentostore().useL2Layer(redisDriver({ connection: redis })) },
})
const ttl = '3650d'
const tick = () => new Promise((resolve) => setTimeout(resolve, 5))

await cache.set({ key: 'plain', value: { name: 'Zoë </script>', list: [1, 2] }, ttl })
await cache.set({ key: 'tagged', value: 'before the tag was deleted', ttl, tags: ['demo'] })
await tick()
await cache.deleteByTag({ tags: ['demo'] })
await tick()
await cache.set({ key: 'fresh', value: 'after the tag was deleted', ttl, tags: ['demo'] })

// Read the raw entries first: reading a tag-stale entry through bentocache rewrites it.
const entries = {}
// KEYS ignores keyPrefix, so it is in the pattern and in what comes back.
for (const full of (await redis.keys(`${prefix}*`)).sort()) {
  const key = full.slice(prefix.length)
  entries[key] = await redis.get(key)
}
/** What the real library answers: the lanes must say the same */
const expected = {}
for (const key of ['plain', 'tagged', 'fresh', 'missing']) {
  expected[key] = (await cache.get({ key })) ?? null
}

await redis.del(...Object.keys(entries))
redis.disconnect()

writeFileSync(
  new URL('../../testdata/cache-fixtures.json', import.meta.url),
  JSON.stringify({ entries, expected }, null, 2) + '\n'
)
