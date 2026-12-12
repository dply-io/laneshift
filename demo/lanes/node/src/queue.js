// The node lane's queue worker: Laravel's redis queue format, jobs addressed to this lane only (go/queue.go).
import { unserialize } from '../../../../adapters/adonis/package/laravel.js'
import { LANE } from './env.js'
import { redis } from './laravel.js'
import { db } from './db.js'

const RETRY_AFTER = 90

const POP = `local job = redis.call('lpop', KEYS[1])
local reserved = false
if(job ~= false) then
    reserved = cjson.decode(job)
    reserved['attempts'] = reserved['attempts'] + 1
    reserved = cjson.encode(reserved)
    redis.call('zadd', KEYS[2], ARGV[1], reserved)
    redis.call('lpop', KEYS[3])
end
return {job, reserved}`
const MIGRATE = `local val = redis.call('zrangebyscore', KEYS[1], '-inf', ARGV[1], 'limit', 0, 100)
if(next(val) ~= nil) then
    redis.call('zremrangebyrank', KEYS[1], 0, #val - 1)
    for i = 1, #val do
        redis.call('rpush', KEYS[2], val[i])
        redis.call('rpush', KEYS[3], 1)
    end
end
return #val`
const BOUNCE = `redis.call('zrem', KEYS[2], ARGV[2])
redis.call('rpush', KEYS[1], ARGV[1])
redis.call('rpush', KEYS[3], 1)`

const now = () => Date.now() / 1000
const stamp = () => new Date().toISOString().slice(0, 19).replace('T', ' ')

/** Lane, handler and arguments: from `data` (lane-pushed) or from PHP's serialized RunLaneJob. */
function read(payload) {
  if (payload.data.lane) return payload.data
  const command = unserialize(payload.data.command)
  return { lane: command.lane, handler: command.handler, args: command.payload }
}

const record = (kind, args) =>
  db.prepare('INSERT INTO lane_events (origin, ran_in, kind, payload, created_at) VALUES (?,?,?,?,?)')
    .run(args.origin || 'unknown', LANE, args.kind || kind, JSON.stringify(args), stamp())

export const handlers = {
  record_event: (args) => record('record_event', args),
  // Same work as the PHP, Rust and Go handlers: add the order's lines up again and mark it fulfilled.
  fulfil_order(args) {
    const id = Number(args.order_id)
    db.prepare('UPDATE orders SET picked_at_ms = ?, worker = ? WHERE id = ?').run(Date.now(), `${LANE} pid ${process.pid}`, id)
    const order = db.prepare('SELECT items, total_cents FROM orders WHERE id = ?').get(id)
    const rows = JSON.parse(order.items)
    const sum = rows.reduce((n, r) => n + r.qty * r.cents, 0)
    db.prepare('UPDATE orders SET finished_at_ms = ?, result = ? WHERE id = ?')
      .run(Date.now(), JSON.stringify({ order_id: id, lines_added_up: rows.length, total_matches: sum === Number(order.total_cents), status: 'fulfilled' }), id)
    record('fulfil_order', args)
  },
}

/** Reserves and runs at most one job; true when it ran one of ours. */
export async function workOnce(queue = LANE) {
  const key = `queues:${queue}` // ioredis adds the connection prefix to KEYS
  for (const from of ['delayed', 'reserved']) await redis.eval(MIGRATE, 3, `${key}:${from}`, key, `${key}:notify`, now())
  const [job, reserved] = await redis.eval(POP, 3, key, `${key}:reserved`, `${key}:notify`, now() + RETRY_AFTER)
  if (!job) return false
  const payload = JSON.parse(reserved)
  const { lane, handler, args } = read(payload)
  if (lane !== LANE) {
    await redis.eval(BOUNCE, 3, key, `${key}:reserved`, `${key}:notify`, job, reserved) // another lane's: hand it back
    return false
  }
  try {
    if (!Object.hasOwn(handlers, handler)) throw new Error(`no handler ${handler}`)
    await handlers[handler](args ?? {})
  } catch (error) {
    console.error(`queue job ${payload.uuid} failed`, error)
    db.prepare('INSERT INTO failed_jobs (uuid, connection, queue, payload, exception, failed_at) VALUES (?,?,?,?,?,?)')
      .run(payload.uuid, 'redis', queue, reserved, String(error.stack ?? error), stamp())
  }
  await redis.zrem(`${key}:reserved`, reserved)
  return true
}

export async function work() {
  for (;;) {
    const ran = await workOnce().catch((error) => (console.error('queue worker', error.message), false))
    if (!ran) await new Promise((done) => setTimeout(done, 500))
  }
}
