// Server-Sent Events, the WebSocket echo, and a Pusher-protocol sender + receiver (go/round3_media.go).
import { createHash, createHmac, randomInt, timingSafeEqual } from 'node:crypto'
import { Readable } from 'node:stream'
import { WebSocketServer } from 'ws'
import { parseKey } from '../../../../adapters/adonis/package/laravel.js'
import { APP_KEY, LANE } from './env.js'
import { sessionOf, userOf, csrfOk } from './laravel.js'
import { reply, input, int } from './http.js'

export function sse({ request, response }) {
  const count = int(request, 'count', 8, 1, 60)
  const every = int(request, 'interval', 500, 50, 5000)
  const id = request.header('x-laneshift-request-id') ?? null
  async function* events() {
    for (let n = 1; n <= count; n++) {
      await new Promise((done) => setTimeout(done, every))
      yield `id: ${n}\nevent: tick\ndata: ${JSON.stringify({ lane: LANE, n, of: count, at: Date.now(), request_id: id })}\n\n`
    }
    yield 'event: done\ndata: {}\n\n'
  }
  response.header('content-type', 'text/event-stream').header('cache-control', 'no-cache').header('x-served-by', LANE)
  return response.stream(Readable.from(events()))
}

// ---- Pusher protocol ----------------------------------------------------------------------------

const KEY = 'laneshift-key'
const APP = `laneshift-demo-${LANE}`
const SECRET = createHmac('sha256', parseKey(APP_KEY)).update('laneshift-demo-broadcast').digest('hex')
const RECEIVER = 'built-in Pusher-protocol receiver (Reverb is not configured)'
const sign = (s) => createHmac('sha256', SECRET).update(s).digest('hex')
const same = (a, b) => a.length === b.length && timingSafeEqual(Buffer.from(a), Buffer.from(b))

const subs = new Set()
const log = []
const pushLog = (entry) => (log.push(entry), log.splice(0, log.length - 20))

export function broadcastLog({ response }) {
  return reply(response, { requests: [...log], sockets: subs.size })
}

/** POST /apps/{id}/events, lane-local: verified like Reverb does, then fanned out. */
export function receive({ request, response, params }) {
  const body = request.raw() ?? ''
  const q = new URLSearchParams(request.request.url.split('?')[1] ?? '')
  const given = q.get('auth_signature') ?? ''
  q.delete('auth_signature')
  const signed = [...q.keys()].sort().map((k) => `${k}=${q.get(k)}`).join('&')
  const error = params.app !== APP || q.get('auth_key') !== KEY ? 'unknown app or key'
    : Math.abs(Date.now() / 1000 - Number(q.get('auth_timestamp'))) > 600 ? 'timestamp out of range'
      : q.get('body_md5') !== createHash('md5').update(body).digest('hex') ? 'body_md5 mismatch'
        : !same(given, sign(`POST\n${request.url()}\n${signed}`)) ? 'bad signature' : null
  const entry = { at: new Date().toISOString(), path: request.url(), signature_ok: !error, bytes: Buffer.byteLength(body) }
  if (error) {
    pushLog({ ...entry, error })
    return response.status(401).send(error)
  }
  const event = JSON.parse(body)
  const channels = event.channel ? [event.channel] : (event.channels ?? [])
  let delivered = 0
  for (const s of subs) {
    if (s.id === event.socket_id) continue
    for (const channel of channels.filter((c) => s.channels.has(c))) {
      s.socket.send(JSON.stringify({ event: event.name, channel, data: event.data }))
      delivered++
    }
  }
  pushLog({ ...entry, event: event.name, channels, delivered_to_sockets: delivered })
  return response.send({})
}

const demoChannel = (c) => c.replace(/^(private-encrypted-|private-|presence-)/, '').startsWith('demo.')
const needLogin = (response) => reply(response, { error: 'log in first (demo@example.com / password), then reload' }, 401)

export async function send({ request, response }) {
  const session = await sessionOf(request)
  if (!session?.userId) return needLogin(response)
  if (request.header('x-laneshift-demo') !== '1' && !(await csrfOk(request))) return reply(response, { error: 'CSRF token mismatch.' }, 419)
  const channel = String(input(request, 'channel') ?? '')
  const name = String(input(request, 'event') ?? '')
  if (!channel || !name) return reply(response, { error: 'send {channel, event, message, socket_id}' }, 422)
  if (!demoChannel(channel)) return reply(response, { error: 'the demo only broadcasts on demo.* channels' }, 403)
  const data = { message: String(input(request, 'message') ?? ''), from: LANE, user_id: Number(session.userId) }
  const socket = input(request, 'socket_id')
  const body = JSON.stringify({ name, data: JSON.stringify(data), channel, ...(socket ? { socket_id: String(socket) } : {}) })
  const path = `/apps/${APP}/events`
  const bodyMd5 = createHash('md5').update(body).digest('hex')
  const query = `auth_key=${KEY}&auth_timestamp=${Math.floor(Date.now() / 1000)}&auth_version=1.0&body_md5=${bodyMd5}`
  const toSign = `POST\n${path}\n${query}`
  const signature = sign(toSign)
  const url = `http://${process.env.HOST || '127.0.0.1'}:${process.env.PORT}${path}?${query}&auth_signature=${signature}`
  const sent = { method: 'POST', url, body, body_md5: bodyMd5, string_to_sign: toSign, auth_signature: signature }
  const t = performance.now()
  const res = await fetch(url, { method: 'POST', headers: { 'content-type': 'application/json' }, body, signal: AbortSignal.timeout(5000) })
  if (!res.ok) return reply(response, { error: `broadcast: ${res.status} ${await res.text()}`, request: sent, receiver: RECEIVER }, 502)
  return reply(response, { receiver: RECEIVER, request: sent, response: await res.json(), ms: performance.now() - t, delivery: log.at(-1) ?? null })
}

/** /broadcasting/auth for the receiver on this lane. */
export async function auth({ request, response }) {
  const session = await sessionOf(request)
  if (!session?.userId) return needLogin(response)
  if (!(await csrfOk(request))) return reply(response, { error: 'CSRF token mismatch.' }, 419)
  const channel = String(input(request, 'channel_name') ?? '')
  const socket = String(input(request, 'socket_id') ?? '')
  if (!channel.startsWith('private-demo.') && !channel.startsWith('presence-demo.')) {
    return reply(response, { error: 'only private-demo.* and presence-demo.* channels are authorized here' }, 403)
  }
  if (!/^\d+\.\d+$/.test(socket)) return reply(response, { error: 'socket_id must look like 123.456' }, 422)
  if (!channel.startsWith('presence-')) return response.send({ auth: `${KEY}:${sign(`${socket}:${channel}`)}` })
  const data = JSON.stringify({ user_id: String(session.userId), user_info: { name: userOf(session)?.name ?? '' } })
  return response.send({ auth: `${KEY}:${sign(`${socket}:${channel}:${data}`)}`, channel_data: data })
}

function echo(socket, request) {
  const msg = (v) => socket.send(JSON.stringify({ ...v, lane: LANE }))
  msg({ hello: true, request_id: request.headers['x-laneshift-request-id'] ?? '', traceparent: request.headers.traceparent ?? '' })
  let n = 0
  socket.on('message', (data) => msg({ echo: data.toString(), n: ++n, at: Date.now() }))
}

function pusher(socket) {
  const sub = { id: `${randomInt(100000, 999999)}.${randomInt(100000, 999999)}`, channels: new Map(), socket }
  subs.add(sub)
  socket.on('close', () => subs.delete(sub))
  const out = (event, extra) => socket.send(JSON.stringify({ event, ...extra }))
  out('pusher:connection_established', { data: JSON.stringify({ socket_id: sub.id, activity_timeout: 30 }) })
  socket.on('message', (raw) => {
    let message
    try {
      message = JSON.parse(raw)
    } catch {
      return
    }
    const { channel, auth: token, channel_data: channelData = '' } = message.data ?? {}
    if (message.event === 'pusher:ping') return out('pusher:pong', { data: '{}' })
    if (message.event === 'pusher:unsubscribe') return sub.channels.delete(channel)
    if (message.event !== 'pusher:subscribe' || typeof channel !== 'string') return
    const presence = channel.startsWith('presence-')
    const signed = `${sub.id}:${channel}${presence ? `:${channelData}` : ''}`
    if ((presence || channel.startsWith('private-')) && !(typeof token === 'string' && (!presence || channelData) && same(token, `${KEY}:${sign(signed)}`))) {
      return out('pusher:error', { data: JSON.stringify({ code: 4009, message: `Connection is unauthorized for ${channel}` }) })
    }
    sub.channels.set(channel, channelData)
    let data = '{}'
    if (presence) {
      const hash = {}
      for (const other of subs) {
        if (!other.channels.has(channel)) continue
        const u = JSON.parse(other.channels.get(channel))
        hash[u.user_id] = u.user_info
      }
      data = JSON.stringify({ presence: { count: Object.keys(hash).length, ids: Object.keys(hash), hash } })
    }
    out('pusher_internal:subscription_succeeded', { channel, data })
  })
}

/** The two WebSocket endpoints, attached to the HTTP server (AdonisJS routes only see plain requests). */
export function upgrades(server, down) {
  const paths = { [`/lane/${LANE}/ws`]: echo, [`/lane/${LANE}/broadcast/ws`]: pusher }
  const wss = new WebSocketServer({ noServer: true, maxPayload: 1 << 20 })
  wss.on('headers', (headers) => headers.push(`X-Served-By: ${LANE}`))
  server.on('upgrade', (request, socket, head) => {
    const handler = paths[request.url.split('?')[0]]
    if (!handler || down()) return socket.destroy()
    wss.handleUpgrade(request, socket, head, (ws) => handler(ws, request))
  })
  return server
}
