// Uploads on Laravel's `public` disk and signed file URLs: App\Http\Controllers\LaneStorageController.
import { createHash, createHmac, randomBytes } from 'node:crypto'
import { copyFileSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync } from 'node:fs'
import path from 'node:path'
import { signUrl, correctSignature, signatureNotExpired } from '../../../../adapters/adonis/package/laravel_formats.js'
import { APP_KEY, PREVIOUS_KEYS, DEMO, LANE } from './env.js'
import { reply, int, userId, queryString } from './http.js'

const DISK = path.join(DEMO, 'storage/app/public')
const UPLOADS = path.join(DISK, 'uploads')
const MAX_FILES = 40
const appUrl = () => (process.env.APP_URL ?? '').replace(/\/+$/, '')
const EXT = { png: 'image/png', jpg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp' }

const sniff = (b) =>
  b.subarray(0, 8).equals(Buffer.from('89504e470d0a1a0a', 'hex')) ? 'png'
    : b.subarray(0, 3).equals(Buffer.from('ffd8ff', 'hex')) ? 'jpg'
      : /^GIF8[79]a/.test(b.toString('latin1', 0, 6)) ? 'gif'
        : b.toString('latin1', 0, 4) === 'RIFF' && b.toString('latin1', 8, 12) === 'WEBP' ? 'webp' : null

const files = () => {
  try {
    return readdirSync(UPLOADS).filter((n) => !n.startsWith('.') && statSync(path.join(UPLOADS, n)).isFile()).sort().map((n) => `uploads/${n}`)
  } catch {
    return []
  }
}

const signed = (p, seconds) =>
  appUrl() + signUrl(APP_KEY, '', `/lane/${LANE}/signed/${p}`, {}, Math.floor(Date.now() / 1000) + seconds)

const needLogin = (response) => reply(response, { error: 'log in first (demo@example.com / password), then reload' }, 401)

export async function upload({ request, response }) {
  if (!(await userId(request))) return needLogin(response)
  const file = request.file('file')
  if (!file?.tmpPath) return reply(response, { error: 'send an image in the multipart field `file`' }, 422)
  const bytes = readFileSync(file.tmpPath)
  const ext = sniff(bytes) // by content, never by name
  if (!ext) return reply(response, { error: 'the file is not a png, jpeg, gif or webp image (checked by content, not by name)' }, 422)
  if (files().length >= MAX_FILES) return reply(response, { error: `demo storage is full (${MAX_FILES} files): delete some` }, 409)
  const stored = `uploads/${randomBytes(8).toString('hex')}.${ext}`
  mkdirSync(UPLOADS, { recursive: true })
  copyFileSync(file.tmpPath, path.join(DISK, stored))
  return reply(response, {
    stored_as: stored, original_name: file.clientName, bytes: bytes.length, disk: 'public', url: `${appUrl()}/storage/${stored}`,
    signed_url_60s: signed(stored, 60), php_view: `/demo/rust-storage/file/${stored}`,
    note: "name and extension were chosen from the content; the client's file name is only echoed back",
  })
}

export function uploads({ request, response }) {
  const ttl = int(request, 'ttl', 60, 1, 3600)
  return reply(response, {
    disk: 'public', ttl,
    files: files().map((p) => ({ path: p, bytes: statSync(path.join(DISK, p)).size, image: /\.(png|jpg|gif|webp)$/.test(p),
      php_view: `/demo/rust-storage/file/${p}`, signed_url: signed(p, ttl) })),
  })
}

export async function remove({ request, response }) {
  if (!(await userId(request))) return needLogin(response)
  const parts = String(request.input('path') ?? '').split('/')
  // only direct children of uploads/, no dot segments: nothing outside the folder can be named
  if (parts.length !== 2 || parts[0] !== 'uploads' || ['', '.', '..'].includes(parts[1]) || parts[1].includes('\0')) {
    return reply(response, { error: 'only files directly in uploads/ can be deleted here' }, 422)
  }
  rmSync(path.join(DISK, parts.join('/')), { force: true })
  return reply(response, { deleted: parts.join('/') })
}

/** 403 bad signature, 410 expired, 404 no such file. */
export function signedFile({ request, response }) {
  const q = queryString(request)
  const checked = `${request.url()}?${q}`
  if (!correctSignature([APP_KEY, ...PREVIOUS_KEYS], request.url(), q)) return reply(response, { error: 'invalid signature', checked }, 403)
  if (!signatureNotExpired(q)) return reply(response, { error: 'expired signature', checked }, 410)
  const parts = decodeURIComponent(request.url()).slice(`/lane/${LANE}/signed/`.length).split('/')
  const full = path.join(DISK, ...parts)
  let ok = !parts.includes('..')
  try {
    ok &&= statSync(full).isFile()
  } catch {
    ok = false
  }
  if (!ok) return reply(response, { error: 'no such file' }, 404)
  return response.header('x-served-by', LANE).header('x-content-type-options', 'nosniff').header('content-security-policy', "default-src 'none'; sandbox")
    .header('content-type', EXT[path.extname(full).slice(1)] ?? 'application/octet-stream').send(readFileSync(full))
}

// ---- S3 SigV4 query presign, sample credentials only: nothing is contacted -----------------------

const hmac = (key, data) => createHmac('sha256', key).update(data).digest()
const enc = (v) => encodeURIComponent(v).replace(/[!'()*]/g, (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`)
const stamp = () => new Date().toISOString().replace(/[-:]|\.\d+/g, '')

function sigv4(secret, region, host, uri, params, now) {
  const day = now.slice(0, 8)
  const scope = `${day}/${region}/s3/aws4_request`
  const query = Object.keys(params).sort().map((k) => `${enc(k)}=${enc(params[k])}`).join('&')
  const canonical = `GET\n${uri}\n${query}\nhost:${host}\n\nhost\nUNSIGNED-PAYLOAD`
  const toSign = `AWS4-HMAC-SHA256\n${now}\n${scope}\n${createHash('sha256').update(canonical).digest('hex')}`
  const key = hmac(hmac(hmac(hmac(`AWS4${secret}`, day), region), 's3'), 'aws4_request')
  return { query, signature: hmac(key, toSign).toString('hex') }
}

export function presign({ request, response }) {
  const now = stamp()
  if (request.input('path') === undefined) return parityPresign(response, now)
  const p = String(request.input('path'))
  const parts = p.split('/')
  if (p === '' || parts.includes('..') || parts.includes('')) return reply(response, { error: 'send ?path=<object key>' }, 422)
  const [key, secret, bucket, region] = ['AKIAIOSFODNN7EXAMPLE', 'wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY', 'laneshift-demo', 'eu-west-1']
  const host = `${bucket}.s3.${region}.amazonaws.com`
  const uri = `/${parts.map(enc).join('/')}`
  const q = {
    'X-Amz-Content-Sha256': 'UNSIGNED-PAYLOAD', 'X-Amz-Algorithm': 'AWS4-HMAC-SHA256',
    'X-Amz-Credential': `${key}/${now.slice(0, 8)}/${region}/s3/aws4_request`, 'X-Amz-Date': now, 'X-Amz-SignedHeaders': 'host', 'X-Amz-Expires': '300',
  }
  const { signature } = sigv4(secret, region, host, uri, q, now)
  const inOrder = Object.entries(q).map(([k, v]) => `${enc(k)}=${enc(v)}`).join('&')
  return reply(response, {
    url: `https://${host}${uri}?${inOrder}&X-Amz-Signature=${signature}`, query: { ...q, 'X-Amz-Signature': signature },
    public_url: `https://${host}${uri}`, note: 'throwaway example credentials; the signature is valid SigV4 for them, no request is made to AWS',
  })
}

/** LaneParityController::s3(): a fixed object, so no caller can sign an arbitrary key. */
function parityPresign(response, now) {
  const host = 'demo-bucket.s3.us-east-1.amazonaws.com'
  const object = '/laneshift-demo/sample.txt'
  const q = { 'X-Amz-Algorithm': 'AWS4-HMAC-SHA256', 'X-Amz-Credential': `AKIDEXAMPLE/${now.slice(0, 8)}/us-east-1/s3/aws4_request`, 'X-Amz-Date': now, 'X-Amz-Expires': '900', 'X-Amz-SignedHeaders': 'host' }
  const { query, signature } = sigv4('sample-secret-not-real', 'us-east-1', host, object, q, now)
  const url = `https://${host}${object}?${query}&X-Amz-Signature=${signature}`
  const shown = { ...q, 'X-Amz-Signature': `${signature.slice(0, 12)}…` }
  return reply(response, { disk: 'sample-s3', url, temporary_url: url, host, path: object, params: shown, query: shown, public_url: null,
    note: 'SAMPLE credentials (AKIDEXAMPLE): no s3 disk is configured, so this shows the shape only; the URL will not work against a real bucket' })
}
