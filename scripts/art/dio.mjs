// isometric dioramas: one tiny scene per feature, all built from tile()/platform() so the look stays consistent.
import { tile, platform, scene, proj } from '../../site/src/iso.js'
import { chip as flat } from './hlib.mjs'
export const S = 44, OX = 423, OY = -42
export const G = (a, b) => proj(a, b, S, OX, OY)
const f = n => +n.toFixed(1)
export const B = (label, lane, gx, gy, o = {}) => ({ s: S, ox: OX, oy: OY, label, lane, gx, gy, ...o })
const pts = (p, dz = 0) => p.map(([a, b]) => { const q = G(a, b); return [q[0], q[1] - dz] })
const d = (p, dz) => 'M' + pts(p, dz).map(q => `${f(q[0])} ${f(q[1])}`).join('L')
export const rail = (p, cls = '') => `<path class="rail ${cls}" d="${d(p)}"/>`
const mini = lane => tile({ gx: -.2, gy: -.2, w: .4, d: .4, h: 6, lane, port: false, s: S })
// small block travelling along a rail (CSS offset-path), delay in seconds
export const pkt = (p, lane = 'none', delay = 0, dur = 3.6) => `<g class="pkt" style="offset-path:path('${d(p, 5)}');animation-delay:${delay}s;animation-duration:${dur}s">${mini(lane)}</g>`
export const fl = (x, y, s, c, o) => flat(x, y, s, c, o)
export const hero = (title, n, name, body, extra = '') => `<svg class="lh iso" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 960 320" role="img" aria-label="${title}" font-family="var(--font-mono,ui-monospace,Menlo,monospace)" font-size="12">${platform({ cols: 13, rows: 7, s: S, ox: 366, oy: -50, thick: 12 })}${body}${extra}<text x="28" y="36" class="k2">${name}</text></svg>`
const R = { rust: 'var(--lane-rust)', go: 'var(--lane-go)', php: 'var(--lane-php)' }
const row = { rust: 1.4, go: 3, php: 4.6 }
const S1 = (...l) => scene(l)
const H = {}
const lanes3 = (gx, labels = ['/search', '/export', '/*'], o = {}) => ['rust', 'go', 'php'].map((l, i) => B(labels[i], l, gx, row[l], { d: 1.2, ...o }))
const fan = (gx0, gx1, gy0 = 3.4) => ['rust', 'go', 'php'].map(l => [l, [[gx0, gy0 + .6], [gx0 + 1.2, gy0 + .6], [gx0 + 1.2, row[l] + .6], [gx1, row[l] + .6]]])

H['route-map'] = ['Route map: a path is matched to a lane, first match wins', '01', 'route map', () => {
  const fans = fan(3.9, 7.3)
  return fans.map(([l, p]) => rail(p, l)).join('') + rail([[2.6, 4.0], [3.9, 4.0]]) +
    fans.map(([l, p], i) => pkt([[2.6, 4.0], [3.9, 4.0], ...p.slice(1)], l, i * 1.1, 3.6)).join('') +
    S1(B('client', 'none', .7, 3.4, { w: 1.8, d: 1.2, port: false }), B('proxy', 'none', 3.0, 3.3, { w: 1.4, d: 1.4, h: 24, cls: 'sig' }), ...lanes3(7.4, ['/search', '/export', '/*'])) +
    fl(210, 300, 'GET /search?q=lamp', 'var(--muted-foreground)', { dim: 1 })
}]

H.scaffolding = ['Lane scaffolding: one command stands up a lane, block by block', '02', 'lane scaffolding', () =>
  rail([[2.6, 4.2], [6.2, 4.2]]) + S1(B('make:lane', 'none', .6, 3.6, { w: 1.8, cls: 'sig', h: 14 }), B('src/main', 'rust', 6.2, 3.7, { w: 2.4, d: 1.2 })) +
  ['health', 'maintenance', 'flags', '/search'].map((l, i) => tile({ ...B(l, 'none', 6.4, 3.8, { w: 2, d: .9, h: 8, z: 30 + i * 9, cls: 'drop', attrs: ` style="--n:${i}"` }) })).join('') + fl(660, 40, 'lanes/search', 'var(--lane-rust)', { dim: 1 })]

H.sessions = ['Sessions: the lane decrypts the Laravel cookie and reads the same store', '03', 'shared sessions, auth, CSRF', () => {
  const p = [[1.6, 3.8], [3.6, 3.8], [5.6, 3.8], [7.6, 3.8], [9.4, 3.8]]
  return rail([[1.6, 4.3], [10, 4.3]]) + pkt([[1.6, 4.3], [10, 4.3]], 'none', 0, 4) + pkt([[1.6, 4.3], [10, 4.3]], 'none', 2, 4) +
    S1(B('cookie', 'none', 1, 3.8, { w: 1.7, port: false }), B('APP_KEY', 'go', 3.2, 3.8, { w: 1.9 }), B('session', 'none', 5.4, 3.8, { w: 1.9, h: 18 }), B('redis', 'php', 7.6, 3.8, { w: 1.6 }), B('user 42', 'rust', 9.4, 3.2, { w: 2, d: 1.2 })) +
    fl(120, 214, 'encrypted', 'var(--muted-foreground)', { dim: 1 }) + fl(540, 80, 'login_web_<hash>', 'var(--muted-foreground)', { dim: 1 })
}]

H.proxy = ['Proxy: identity headers are stamped on the way to the lane', '04', 'proxy rules', () =>
  rail([[1.8, 4], [8, 4]], 'rust') + pkt([[1.8, 4], [8, 4]], 'rust', 0, 3.4) + pkt([[1.8, 4], [8, 4]], 'rust', 1.7, 3.4) +
  S1(B('client', 'none', .6, 3.4, { w: 1.6, port: false }), B('proxy', 'none', 3.6, 3.4, { w: 1.8, d: 1.2, h: 22, cls: 'sig' }), B('/search', 'rust', 7.2, 3.4, { w: 2, d: 1.2 })) +
  ['X-Lane', 'X-Req-Id', 'X-Fwd-*'].map((l, i) => tile(B(l, 'none', 3.8, 3.5, { w: 1.4, d: .9, h: 6, z: 24 + i * 7, cls: 'drop', attrs: ` style="--n:${i}"` }))).join('') +
  fl(206, 276, 'caddy · nginx · traefik', 'var(--muted-foreground)', { dim: 1, dash: 1 })]

H.health = ['Health: every lane answers GET /__laneshift/health', '05', 'health check', () =>
  ['rust', 'go', 'php'].map((l, i) => rail([[3, row[l] + .6], [7.2, row[l] + .6]], l) + pkt([[3, row[l] + .6], [7.2, row[l] + .6]], l, i * .7, 2.6)).join('') +
  S1(B('doctor', 'none', .8, 3.4, { w: 1.7, h: 14, cls: 'sig' }), ...lanes3(7.4, ['rust', 'go', 'php']))  + fl(560, 296, 'GET /__laneshift/health → 200 {"ok":true}', 'var(--signal-ink)', { dim: 1 })]

H.cache = ['Cache and locks: PHP and lanes read and write the same Redis keys', '06', 'cache and locks', () =>
  rail([[2.6, 3.4], [5.6, 3.4]], 'php') + rail([[7.6, 3.4], [9.6, 2]], 'rust') + rail([[7.6, 3.4], [9.6, 4.8]], 'go') + pkt([[2.6, 3.4], [5.6, 3.4]], 'php', 0, 3) + pkt([[7.6, 3.4], [9.6, 2]], 'rust', 1.2, 3) +
  S1(B('php', 'php', .7, 3, { w: 1.8 }), ...[0, 1, 2].map(i => B(i === 1 ? 'redis' : '', 'none', 5.2, 2.9, { w: 2.2, d: 1.2, h: 10, z: i * 11, port: i === 1 })), B('rust', 'rust', 9.2, 1.4, { w: 1.9 }), B('go', 'go', 9.2, 4.4, { w: 1.9 })) +
  fl(480, 262, 'report:42 · SET NX PX', 'var(--signal-ink)', { dim: 1, dash: 1 })]

H.queue = ['Queue bridge: Laravel-format jobs, consumed by a lane', '07', 'queue bridge', () => {
  const p = [[2.4, 3.9], [8.2, 3.9]]
  return rail(p) + rail([[2.4, 5.4], [8.2, 5.4]]) + [0, 1, 2, 3].map(i => pkt(p, 'none', i * .9, 3.6)).join('') + pkt([[2.4, 5.4], [8.2, 5.4]], 'none', 1, 6) +
    S1(B('push', 'php', .6, 3.4, { w: 1.7 }), B('work', 'rust', 8.2, 3.4, { w: 1.7 }), B('failed_jobs', 'none', 8.2, 5, { w: 2.4, cls: 'bad', h: 8 })) + fl(480, 58, 'queues:default', 'var(--signal-ink)', { dim: 1 }) + fl(150, 290, 'delayed · zset', 'var(--muted-foreground)', { dim: 1 })
}]

H.models = ['Model import: an Eloquent table becomes Rust and Go structs', '08', 'model import', () =>
  rail([[2.8, 3.4], [5.4, 2.2], [7.4, 2.2]], 'rust') + rail([[2.8, 3.4], [5.4, 4.8], [7.4, 4.8]], 'go') + pkt([[2.8, 3.4], [5.4, 2.2], [7.4, 2.2]], 'rust', 0, 3) + pkt([[2.8, 3.4], [5.4, 4.8], [7.4, 4.8]], 'go', 1, 3) +
  S1(B('users', 'none', .6, 3, { w: 2.2, d: 1.4, h: 8 }), B('models.rs', 'rust', 7.2, 1.6, { w: 2.6, d: 1.2, cls: 'rise' }), B('models.go', 'go', 7.2, 4.2, { w: 2.6, d: 1.2, cls: 'rise', attrs: ' style="animation-delay:1s"' })) + fl(240, 280, 'laneshift:models', 'var(--signal-ink)', { dim: 1 })]

H.shadow = ['Shadow requests: the lane answers, a sampled copy goes to PHP and is diffed', '09', 'shadow requests', () =>
  rail([[2.4, 3.4], [4.4, 3.4]]) + rail([[5.8, 3.4], [8.2, 2]], 'rust') + rail([[5.8, 3.4], [8.2, 5]], 'php', 'dash') + pkt([[2.4, 3.4], [4.4, 3.4]], 'none', 0, 2.6) + pkt([[5.8, 3.4], [8.2, 2]], 'rust', .8, 2.6) + pkt([[5.8, 3.4], [8.2, 5]], 'php', 1.4, 3.2) +
  S1(B('client', 'none', .6, 3, { w: 1.6, port: false }), B('proxy', 'none', 4, 3, { w: 1.7, d: 1.2, h: 22, cls: 'sig' }), B('/api/v2', 'rust', 8, 1.2, { w: 2.2 }), B('php', 'php', 8, 4.6, { w: 2.2 }), B('diff', 'none', 11, 3, { w: 1.2, h: 16, cls: 'sig', label: '=' })) +
  fl(560, 262, 'GET/HEAD · sampled', 'var(--lane-php)', { dim: 1, dash: 1 })]

H.doctor = ['Doctor: a row of checks, one failing, non-zero exit', '10', 'doctor', () =>
  ['config', 'APP_KEY', 'session', 'tables', 'rust lane', 'proxy rules'].map((l, i) => tile(B(l, 'none', 1.4 + i * 1.5, 1.8 + i * .62, { w: 1.9, d: 1.1, h: 10, cls: 'drop' + (i === 5 ? ' bad' : ''), attrs: ` style="--n:${i}"`, on: i < 5 }))).join('') + fl(740, 250, 'exit 1', 'var(--destructive)', {})]

H.sanctum = ['Sanctum: a Bearer token is hashed and looked up the way Laravel does', '11', 'sanctum token auth', () =>
  rail([[2.6, 3.8], [4.4, 3.8]], 'go') + rail([[6.8, 3.8], [8.2, 2.4]], 'rust') + rail([[6.8, 3.8], [8.2, 5.4]]) + pkt([[2.6, 3.8], [4.4, 3.8]], 'go', 0, 2.4) + pkt([[6.8, 3.8], [8.2, 2.4]], 'rust', 1.2, 2.4) +
  S1(B('Bearer 7|a8', 'none', .6, 3.3, { w: 2, port: false }), B('sha256', 'go', 4.4, 3.3, { w: 1.9 }), B('tokens', 'none', 6.4, 3.2, { w: 1.7, d: 1.2, h: 12 }), B('200', 'rust', 8.2, 1.9, { w: 1.6 }), B('401', 'none', 8.2, 4.9, { w: 1.6, cls: 'bad', on: false })) + fl(700, 290, 'abilities: *', 'var(--muted-foreground)', { dim: 1 })]

H['rate-limit'] = ['Shared rate limiting: PHP, lanes and the proxy spend one Redis counter', '12', 'shared rate limiting', () =>
  [['php', 1.4], ['rust', 3], ['none', 4.6]].map(([l, gy]) => rail([[2.4, gy + .5], [5.2, 3.9]], l === 'none' ? '' : l) + pkt([[2.4, gy + .5], [5.2, 3.9]], l, gy * .4, 2.8)).join('') +
  rail([[7.4, 3.9], [9.4, 2.6]], 'rust') + rail([[7.4, 3.9], [9.4, 5.2]], 'bad') +
  S1(B('php', 'php', .7, 1.4, { w: 1.6, d: 1 }), B('rust', 'rust', .7, 3, { w: 1.6, d: 1 }), B('proxy', 'none', .7, 4.6, { w: 1.6, d: 1, cls: 'sig' }), ...[0, 1, 2].map(i => B(i === 2 ? 'sha1(ip)' : '', 'none', 5.2, 3.4, { w: 2, d: 1.1, h: 9, z: i * 10, cls: 'drop', attrs: ` style="--n:${i}"` })), B('200', 'rust', 9.2, 2, { w: 1.5, d: 1 }), B('429', 'none', 9.2, 4.6, { w: 1.5, d: 1, cls: 'bad', on: false }))]

H.tracing = ['Tracing: spans line up as one trace across proxy, lane and Redis', '13', 'tracing and JSON logs', () =>
  S1(...[['proxy', 'none', 6, 1.6, 'sig'], ['rust', 'rust', 4.6, 3.1, ''], ['redis', 'php', 3.8, 4.6, ''], ['go', 'go', 2.4, 6.1, '']].map(([l, lane, w, gy, c], i) => B(l, lane, 1.6 + i * 1.1, gy - .4, { w, d: 1, h: 10, cls: 'span' + (c ? ' ' + c : ''), attrs: ` style="--n:${i}"` }))) +
  fl(760, 60, 'traceparent 00-4bf9…-01', 'var(--signal-ink)', { dim: 1 })]

H.bench = ['Benchmarks: p50, p95 and p99 stacked per lane, measured not claimed', '14', 'benchmarks', () =>
  [['php', 1.6, [3, 2, 1.6]], ['rust', 4.8, [1.6, 1, .8]], ['go', 8, [2.2, 1.4, 1.1]]].map(([l, gx, hs]) => hs.map((h, i) => tile(B(i === 0 ? l : '', i === 0 ? l : 'none', gx, 3.4, { w: 2, d: 1.6, h: h * 9, z: hs.slice(0, i).reduce((a, b) => a + b * 9, 0), cls: 'drop', attrs: ` style="--n:${i}"`, port: i === 0 })).replace('l-none', 'l-' + l))).flat().join('') + fl(150, 270, 'p99', 'var(--muted-foreground)', { dim: 1 })]

H['make-lane'] = ['make:lane and suggest: rank routes, pick the top one, scaffold the lane', '15', 'make:lane and suggest', () =>
  S1(B('/checkout', 'none', 2, 5.2, { w: 2.2, h: 8 }), B('/export/csv', 'none', 2.6, 3.8, { w: 2.4, h: 10 }), B('/search', 'none', 3.2, 2.4, { w: 2.2, h: 12 }), B('/search', 'rust', 8, 3.2, { w: 2.4, d: 1.3, cls: 'rise' })) +
  rail([[5.6, 2.9], [8, 3.8]], 'rust') + pkt([[5.6, 2.9], [8, 3.8]], 'rust', 0, 2.4) + fl(560, 276, 'safe · value', 'var(--signal-ink)', { dim: 1 })]

H.streaming = ['Streaming: events are flushed per write; one WebSocket is tunnelled both ways', '16', 'SSE and WebSocket', () => {
  const a = [[1.8, 2], [9.4, 2]], b = [[1.8, 4.4], [9.4, 4.4]]
  return rail(a, 'go') + rail(b, 'php') + [0, 1, 2, 3, 4].map(i => pkt(a, 'go', i * .75, 3.8)).join('') + pkt(b, 'php', 0, 3) + pkt([...b].reverse(), 'rust', 1.5, 3) +
    S1(B('lane', 'go', .4, 1.5, { w: 1.4 }), B('flush', 'none', 4.8, 1.5, { w: 1.7, h: 20, cls: 'sig' }), B('browser', 'none', 9.4, 1.5, { w: 1.7, port: false }), B('Upgrade', 'php', .4, 3.9, { w: 1.5 }), B('101', 'none', 9.4, 3.9, { w: 1.5, port: false }))
}]

H['flags-maintenance'] = ['Flags and maintenance: a percentage rollout and a down switch', '18', 'flags and maintenance', () =>
  S1(...Array.from({ length: 8 }, (_, i) => B(i === 0 ? 'on' : '', i < 2 ? 'rust' : 'none', 1.2 + (i % 4) * 1.5, 1.8 + Math.floor(i / 4) * 1.6, { w: 1.3, d: 1, cls: i < 2 ? 'rise' : '', attrs: ` style="animation-delay:${i * .25}s"` })), B('503', 'none', 7.6, 3.8, { w: 3, d: 1.2, h: 16, cls: 'bad', on: false })) +
  fl(250, 264, '25% · crc32(name:user)', 'var(--muted-foreground)', { dim: 1 })]

H.compose = ['Docker compose: four services on one generated network', '19', 'docker compose', () =>
  S1(B('', 'none', 1.2, 3.6, { w: 9, d: 1.1, h: 5, port: false }), ...[['proxy', 'none', 2, 'sig'], ['php', 'php', 4.5, ''], ['rust', 'rust', 7, ''], ['go', 'go', 9.5, '']].map(([l, lane, gx, c], i) => B(l, lane, gx - .6, 1.4, { w: 1.7, d: 1.4, cls: 'drop ' + c, attrs: ` style="--n:${i}"`, h: lane === 'none' ? 20 : undefined }))) + fl(480, 288, 'laneshift network', 'var(--muted-foreground)', { dim: 1 })]

H.canary = ['Canary: 70% of traffic stays stable, 30% takes the new lane, bad errors roll it back', '21', 'canary rollout', () => {
  const st = [[2.4, 3.4], [5, 3.4], [6, 2], [9, 2]], ca = [[2.4, 3.4], [5, 3.4], [6, 4.6], [9, 4.6]]
  return rail(st, 'php') + rail(ca, 'rust') + [0, 1, 2, 3, 4, 5, 6].map(i => pkt(st, 'php', i * .6, 4.2)).join('') + [0, 1, 2].map(i => pkt(ca, 'rust', 1.1 + i * 1.4, 4.2)).join('') +
    S1(B('traffic', 'none', .4, 2.9, { w: 2, port: false }), B('stable 70%', 'php', 9, 1.5, { w: 2.4 }), B('canary 30%', 'rust', 9, 4.1, { w: 2.4, cls: 'mv rollback', attrs: ' style="--dx:-96px;--dy:-24px"' })) + fl(500, 292, 'errors > max → percent 0', 'var(--destructive)', { dim: 1 })
}]

H['response-cache'] = ['Response cache: HIT or MISS at the edge, layers swept by tag', '22', 'response cache', () =>
  S1(...[0, 1, 2].map(i => B(i === 2 ? 'products' : '', 'none', 4.6, 3.2, { w: 2.4, d: 1.4, h: 10, z: i * 11, cls: 'drop', attrs: ` style="--n:${i}"`, port: i === 2 })), B('client', 'none', .6, 3.4, { w: 1.6, port: false }), B('lane', 'rust', 8.6, 3.4, { w: 1.7 })) +
  `<g class="flipg">${fl(480, 70, 'HIT', 'var(--signal-ink)', {})}</g><g class="flipg f2">${fl(480, 70, 'MISS', 'var(--warn)', {})}</g>` + rail([[2.4, 3.9], [4.4, 3.9]]) + rail([[7.2, 3.9], [8.6, 3.9]], 'rust') + pkt([[2.4, 3.9], [4.4, 3.9]], 'none', 0, 2.4)]

H.console = ['Live console: per-lane bars update every second over SSE', '23', 'live console', () =>
  S1(...[['rust', 6], ['go', 4], ['php', 2]].flatMap(([l, n], r) => [B(l, l, .8, 1.5 + r * 1.7, { w: 1.5, d: 1.1 }), ...Array.from({ length: n }, (_, i) => B('', l, 2.8 + i * 1.2, 1.5 + r * 1.7, { w: 1.1, d: 1.1, h: 8 + i * 3, port: false, cls: 'drop', attrs: ` style="--n:${i + r}"` }))])) +
  fl(700, 70, 'SSE · 1 s', 'var(--signal-ink)', { dim: 1 }) + fl(700, 100, 'p50 p95 p99', 'var(--muted-foreground)', { dim: 1 })]

H['signed-urls'] = ['Signed URLs: an HMAC over the URL, sealed with APP_KEY', '24', 'signed urls', () =>
  rail([[2.4, 3.8], [6.8, 3.8]]) + pkt([[2.4, 3.8], [6.8, 3.8]], 'none', 0, 3) +
  S1(B('/invoices/42', 'none', .4, 3.3, { w: 3, port: false }), B('seal', 'rust', 4.4, 3.1, { w: 1.6, d: 1.6, h: 22, cls: 'seal' }), B('valid', 'none', 7.2, 2.2, { w: 1.6 }), B('expired', 'none', 7.2, 3.6, { w: 1.6, on: false }), B('invalid', 'none', 7.2, 5, { w: 1.6, on: false, cls: 'bad' })) + fl(180, 280, '?expires=…&signature=9f2a…', 'var(--signal-ink)', { dim: 1 })]

H['crypt-hash'] = ['Crypt and Hash: AES payloads and bcrypt/argon2 checks, Laravel-compatible', '25', 'crypt and hash', () =>
  rail([[2.2, 2], [7.6, 2]], 'go') + rail([[2.2, 4.4], [7.6, 4.4]]) + pkt([[2.2, 2], [7.6, 2]], 'go', 0, 3.2) + pkt([[2.2, 4.4], [7.6, 4.4]], 'none', 1, 3.2) +
  S1(B('secret', 'none', .4, 1.5, { w: 1.7, port: false }), B('AES-256', 'go', 4, 1.5, { w: 2, h: 28 }), B('{iv,mac}', 'none', 7.8, 1.5, { w: 2.2 }), B('password', 'none', .4, 3.9, { w: 1.7, port: false }), B('bcrypt', 'rust', 4, 3.9, { w: 2 }), B('$2y$12$', 'none', 7.8, 3.9, { w: 2.2 }))]

H.validation = ['Validation: rules are gates, failures come back as a Laravel 422', '26', 'validation', () =>
  rail([[2, 3.8], [10, 3.8]]) + pkt([[2, 3.8], [10, 3.8]], 'none', 0, 3.4) + pkt([[2, 3.8], [10, 3.8]], 'rust', 1.7, 3.4) +
  S1(B('input', 'none', .4, 3.3, { w: 1.6, port: false }), ...['required', 'email', 'min:8'].map((l, i) => B(i ? '' : '', 'go', 3 + i * 1.9, 3.3, { w: .5, d: 1.1, h: 26 })), B('422', 'none', 9.2, 3.3, { w: 1.6, cls: 'bad', on: false })) + ['required', 'email', 'min:8'].map((l, i) => { const q = G(3.2 + i * 1.9, 3.1); return fl(q[0], q[1] - 56, l, 'var(--lane-go)', { dim: 1 }) }).join('')]

H.resources = ['API resources: items wrapped in a data envelope with paginator links and meta', '27', 'resources and pagination', () =>
  S1(...[0, 1, 2].map(i => B('item ' + (i + 1), 'none', 1.2, 1.6 + i * 1.5, { w: 1.7, d: 1.1, h: 8, port: false })), B('{ data }', 'go', 5.2, 2.2, { w: 3, d: 3, h: 30, cls: 'wrap' }), ...[1, 2, 3].map(i => B(String(i), i === 2 ? 'rust' : 'none', 9.6, 1.4 + i * 1.4, { w: 1, d: 1, port: false }))) + rail([[3, 3.1], [5.2, 3.7]], 'go') + pkt([[3, 3.1], [5.2, 3.7]], 'none', 0, 2.4)]

H.storage = ['Storage: one disk API over local folders and S3, with signed temporary URLs', '28', 'storage', () =>
  rail([[2.4, 3.8], [5.2, 3.8], [6.4, 2.4], [8.6, 2.4]]) + rail([[5.2, 3.8], [6.4, 4.6], [8.6, 4.6]], 'php') + pkt([[2.4, 3.8], [5.2, 3.8], [6.4, 2.4], [8.6, 2.4]], 'none', 0, 3) + pkt([[5.2, 3.8], [6.4, 4.6], [8.6, 4.6]], 'php', 1.2, 3) +
  S1(B('upload', 'none', .4, 3.3, { w: 1.8, port: false }), B('disk()', 'none', 3.8, 3.3, { w: 1.6, h: 16, cls: 'sig' }), B('local', 'none', 8.6, 1.9, { w: 1.9 }), ...[0, 1, 2].map(i => B(i === 2 ? 's3' : '', 'php', 8.6, 4.1, { w: 1.9, h: 9, z: i * 10, port: i === 2, cls: 'drop', attrs: ` style="--n:${i}"` })))]

H.broadcasting = ['Broadcasting: a signed event fans out from the hub to every subscribed socket', '28', 'broadcasting', () => {
  const hub = [4.8, 3.2], t = [[8.6, 1.2], [9.2, 2.4], [9.4, 3.6], [8.8, 4.8], [7.4, 5.4]]
  return t.map(([a, b], i) => rail([hub, [a, b]], 'go') + pkt([hub, [a, b]], 'go', i * .5, 2.6)).join('') +
    S1(B('lane', 'rust', .8, 3, { w: 1.8 }), B('reverb', 'none', 3.8, 3.1, { w: 1.9, d: 1.5, h: 24, cls: 'sig' }), ...t.map(([a, b], i) => B('ws', 'none', a, b - .5, { w: 1.2, d: 1, h: 8 }))) + rail([[2.6, 3.7], [3.8, 3.7]], 'rust')
}]

H.dev = ['laneshift:dev: PHP, Rust, Go and the proxy start together and restart on change', '20', 'laneshift:dev', () =>
  S1(B('dev', 'none', .6, 3.4, { w: 1.5, cls: 'sig', h: 14 }), ...['php', 'rust', 'go'].map((l, i) => B(l, l, 4 + i * 2.2, 1.6 + i * 1.6, { w: 1.9, d: 1.3, cls: 'rise', attrs: ` style="animation-delay:${i * .6}s"` })), B('proxy', 'none', 9.2, 3.2, { w: 1.5, h: 20, cls: 'sig' })) + rail([[2.2, 3.9], [4, 2.2]], 'php') + rail([[2.2, 3.9], [6.2, 3.7]], 'rust') + rail([[2.2, 3.9], [8.4, 5.4]], 'go')]

export const dioBody = k => { const [, , , fn] = H[k]; return platform({ cols: 13, rows: 7, s: S, ox: 366, oy: -50, thick: 12 }) + fn() }
export const DIORAMAS = Object.fromEntries(Object.entries(H).map(([k, [title, n, name, fn]]) => [k, hero(title, n, name, fn())]))
