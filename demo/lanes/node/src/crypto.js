// Signed URLs, Crypt, cookies and Hash, as Round3aController does them with real Laravel.
import { createHmac } from 'node:crypto'
import { bcrypt, bcryptVerify } from 'hash-wasm'
import { parseKey } from '../../../../adapters/adonis/package/laravel.js'
import { signUrl, correctSignature, signatureNotExpired, encryptString, decryptString, encryptCookie } from '../../../../adapters/adonis/package/laravel_formats.js'
import { APP_KEY, PREVIOUS_KEYS, LANE } from './env.js'
import { laravel } from './laravel.js'
import { reply, input, text, int, origin, queryString } from './http.js'

const keys = [APP_KEY, ...PREVIOUS_KEYS]
const epoch = () => Math.floor(Date.now() / 1000)
const forbidden = (response) => response.status(403).header('x-served-by', LANE).send({ message: 'Invalid signature.' })

export function signedLink({ request, response }) {
  const expires = epoch() + int(request, 'ttl', 60, 1, 3600)
  const url = signUrl(APP_KEY, origin(request), `/lane/${LANE}/signed/download/42`, { name: text(request, 'name', 'report.txt') }, expires)
  return reply(response, { url, expires_at: expires, signed_by: 'laneshift-adonis signUrl: Laravel temporarySignedRoute' })
}

export function signedDownload({ request, response, params }) {
  const q = queryString(request)
  if (!correctSignature(keys, `${origin(request)}${request.url()}`, q) || !signatureNotExpired(q)) return forbidden(response)
  const id = Number(params.id)
  return reply(response, { file: String(request.input('name') ?? ''), id, content: `Report #${id}, served by ${LANE} after the signature check passed.\n` })
}

export function signedVerify({ request, response }) {
  const [base, ...q] = String(input(request, 'url') ?? '').split('?')
  const correct = correctSignature(keys, base, q.join('?'))
  const fresh = signatureNotExpired(q.join('?'))
  return reply(response, { valid: correct && fresh, reason: !correct ? 'invalid signature' : !fresh ? 'expired' : 'ok' })
}

// Never APP_KEY itself (an open decrypt endpoint on it would forge cookies): PHP's demoCrypt() derivation.
const demoKey = createHmac('sha256', parseKey(APP_KEY)).update('laneshift-demo-crypt').digest()

export const cryptEncrypt = ({ request, response }) => reply(response, { payload: encryptString(demoKey, text(request, 'text')) })

export function cryptDecrypt({ request, response }) {
  const out = decryptString(demoKey, text(request, 'payload'))
  return out === null ? reply(response, { error: 'DecryptException: The payload is invalid.' }, 422) : reply(response, { text: out })
}

export function cookieSet({ request, response }) {
  const value = text(request, 'value')
  const cookie = encryptCookie(APP_KEY, 'lane_note', value)
  response.header('set-cookie', `lane_note=${encodeURIComponent(cookie)}; Max-Age=600; Path=/; HttpOnly; SameSite=Lax`)
  return reply(response, { set: value })
}

export function cookieGet({ request, response }) {
  const raw = /(?:^|;\s*)lane_note=([^;]*)/.exec(request.header('cookie') ?? '')?.[1]
  return reply(response, { value: raw ? laravel.decryptCookie('lane_note', decodeURIComponent(raw)) : null, raw: raw !== undefined })
}

const rounds = () => Number(process.env.BCRYPT_ROUNDS || 12)

export async function hashMake({ request, response }) {
  const t = performance.now()
  const hash = await bcrypt({ password: text(request, 'plain') || '\0', salt: crypto.getRandomValues(new Uint8Array(16)), costFactor: rounds(), outputType: 'encoded' })
  return reply(response, { hash: hash.replace(/^\$2[ab]\$/, '$2y$'), ms: performance.now() - t })
}

export async function hashCheck({ request, response }) {
  const plain = String(input(request, 'plain') ?? '')
  const hashed = text(request, 'hashed')
  const cost = Number(/^\$2[aby]\$(\d\d)\$[./A-Za-z0-9]{53}$/.exec(hashed)?.[1] ?? 0)
  // the browser supplies this hash: refuse work factors a stored hash would never have
  const heavy = cost > 14 || Number(/\bm=(\d+)/.exec(hashed)?.[1] ?? 0) > 65536 || Number(/\bt=(\d+)/.exec(hashed)?.[1] ?? 0) > 6
  if (heavy) return reply(response, { error: 'hash work factor too high for the demo (bcrypt cost <= 14, argon2 m <= 64 MiB)' }, 422)
  // Laravel's bcrypt hasher accepts only $2y$
  const check = !!plain && cost >= 4 && hashed.startsWith('$2y$') && (await bcryptVerify({ password: plain, hash: hashed }).catch(() => false))
  return reply(response, { check, needs_rehash: !(hashed.startsWith('$2y$') && cost === rounds()) })
}
