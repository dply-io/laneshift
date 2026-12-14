// node scripts/art/readme.mjs : regenerates the README graphics in art/readme/ (screenshots are captured separately).
// Standalone SVGs for GitHub <img>: literal colours, system mono font, no foreignObject, no external CSS.
import fs from 'fs'; import path from 'path'
import { platform, scene, tile, proj } from '../../site/src/iso.js'
import { isoCss } from './isotheme.mjs'
import { wordmark, PAL } from './logo.mjs'
import { ICONS, iconSvg } from './icons.mjs'

const out = path.resolve(import.meta.dirname, '../../art/readme')
const w = (f, s) => { fs.mkdirSync(path.dirname(f), { recursive: true }); fs.writeFileSync(f, s + '\n') }
const FONT = "ui-monospace,SFMono-Regular,Menlo,Consolas,monospace"
const T = {
  dark: { bg: '#08090a', card: '#0f1114', line: '#2a2f36', fg: '#ececef', mute: '#8a8f99', sig: '#c6ff3d', rust: '#ff7a3d', go: '#2fd0e8', php: '#a78bfa' },
  light: { bg: '#f3f3f0', card: '#ffffff', line: '#cfcbbe', fg: '#0b0c0e', mute: '#565a63', sig: '#3f6b00', rust: '#c2410c', go: '#0e7490', php: '#6d4fd6' },
}
const esc = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;')
const svg = (theme, W, H, label, body) => `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}" role="img" aria-label="${esc(label)}" class="iso" font-family="${FONT}"><style>${isoCss(theme).replace(/var\(--font-mono,ui-monospace,Menlo,monospace\)/g, FONT)}</style><rect x="1" y="1" width="${W - 2}" height="${H - 2}" rx="14" fill="${T[theme].bg}" stroke="${T[theme].line}" stroke-width="2"/>${body}</svg>`
const text = (x, y, s, size, fill, extra = '') => `<text x="${x}" y="${y}" font-size="${size}" fill="${fill}" ${extra}>${esc(s)}</text>`
const box = (x, y, W, H, stroke, fill, extra = '') => `<rect x="${x}" y="${y}" width="${W}" height="${H}" rx="8" fill="${fill}" stroke="${stroke}" stroke-width="1.5" ${extra}/>`
const arrow = (d, c, dash = '') => `<path d="${d}" fill="none" stroke="${c}" stroke-width="2.5" ${dash ? `stroke-dasharray="${dash}"` : ''} marker-end="url(#a${c.slice(1)})"/>`
const markers = cs => '<defs>' + cs.map(c => `<marker id="a${c.slice(1)}" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="5" markerHeight="5" orient="auto"><path d="M0 0L10 5L0 10z" fill="${c}"/></marker>`).join('') + '</defs>'
// the isometric stage; iso.js works in grid units, so centre it with a translate
const logo = (theme, x, y, W) => { const m = wordmark(PAL[theme]), H = Math.round(W * 32 / m.match(/viewBox="0 -6 (\d+)/)[1]); return m.replace('<svg ', `<svg x="${x}" y="${y}" width="${W}" height="${H}" `) }

function hero(theme) {
  const c = T[theme], s = 52, ox = 1000, oy = 84
  const stage = platform({ cols: 4.4, rows: 5.4, s, ox, oy }) + scene([
    { gx: .5, gy: .5, w: 3.2, d: 1.1, s, ox, oy, lane: 'rust', label: '/search' },
    { gx: .5, gy: 2.15, w: 3.2, d: 1.1, s, ox, oy, lane: 'go', label: '/export' },
    { gx: .5, gy: 3.8, w: 3.2, d: 1.1, s, ox, oy, lane: 'php', label: 'everything else' },
  ])
  return svg(theme, 1280, 440, 'laneshift: keep Laravel, move the hot routes to Rust or Go',
    logo(theme, 64, 44, 300) +
    text(64, 188, 'Keep Laravel.', 52, c.fg, 'font-weight="700"') + text(64, 256, 'Move the hot routes.', 52, c.sig, 'font-weight="700"') +
    text(64, 312, 'Serve selected routes from Rust or Go', 24, c.mute) + text(64, 346, 'behind one domain. PHP serves the rest.', 24, c.mute) +
    ['rust', 'go', 'php'].map((l, i) => `<rect x="${64 + i * 130}" y="384" width="16" height="16" fill="${c[l]}"/>` + text(90 + i * 130, 398, ['Rust', 'Go', 'PHP'][i], 20, c.fg)).join('') +
    stage)
}

function flow(theme) {
  const c = T[theme]
  const steps = ['route map: first match wins', 'canary split (if set)', 'edge rate limit (if set)', 'response cache (if set)', 'forward: HTTP, SSE, WebSocket', 'one JSON access-log line']
  const lanes = [['rust', 'Rust lane', '/search*', 96], ['go', 'Go lane', '/export/*', 226], ['php', 'Laravel (PHP)', 'everything else', 356]]
  return svg(theme, 1280, 640, 'Request flow: client to laneshift-proxy, which matches the route map and forwards to the Rust, Go or PHP lane; all three share Redis and SQL state',
    markers([c.fg, c.rust, c.go, c.php, c.mute]) +
    box(40, 250, 150, 70, c.line, c.card) + text(115, 293, 'client', 22, c.fg, 'text-anchor="middle"') +
    arrow('M190 285H266', c.fg) +
    box(276, 72, 420, 420, c.sig, c.card) + text(302, 116, 'laneshift-proxy', 26, c.sig, 'font-weight="700"') +
    steps.map((s, i) => box(302, 140 + i * 56, 368, 42, c.line, c.bg) + text(318, 167 + i * 56, `${i + 1}  ${s}`, 18, c.fg)).join('') +
    lanes.map(([l, name, p, y]) => arrow(`M696 285C770 285 760 ${y + 45} 836 ${y + 45}`, c[l]) +
      box(846, y, 394, 90, c[l], c.card) + `<rect x="846" y="${y}" width="10" height="90" fill="${c[l]}"/>` + text(878, y + 40, name, 24, c[l], 'font-weight="700"') + text(878, y + 70, p, 19, c.mute)).join('') +
    arrow('M696 440C760 440 770 428 836 428', c.mute, '7 7') + text(718, 470, 'shadow: GET/HEAD also replayed to PHP', 16, c.mute) +
    [456, 1180].map(x => `<path d="M${x} ${x < 800 ? 492 : 446}V532" stroke="${c.mute}" stroke-width="2" fill="none"/>`).join('') +
    box(276, 532, 964, 76, c.line, c.card) + text(758, 564, 'shared state: Redis and SQL', 22, c.fg, 'text-anchor="middle" font-weight="700"') +
    text(758, 592, 'sessions · cache · locks · queues · API tokens · rate-limit counters', 18, c.mute, 'text-anchor="middle"'))
}

function lanes(theme) {
  const c = T[theme]
  const L = [
    ['php', 'PHP', 'the default lane', ['your Laravel app, unchanged', 'answers every route', 'you have not moved']],
    ['rust', 'Rust', 'crates/laneshift', ['reads Laravel sessions,', 'cache, locks, queues;', 'optional axum feature']],
    ['go', 'Go', 'go/ module', ['same behaviour on', 'net/http; same Redis', 'keys and job payloads']],
  ]
  return svg(theme, 1280, 420, 'The three lanes: PHP, Rust and Go', L.map(([l, name, sub, lines], i) => {
    const x = 28 + i * 412, s = 46
    return box(x, 28, 400, 364, c.line, c.card) + `<rect x="${x}" y="28" width="400" height="8" rx="4" fill="${c[l]}"/>` +
      tile({ gx: 0, gy: 0, w: 2.6, d: 1.2, s, ox: x + 172, oy: 92, lane: l, label: name.toLowerCase() }) +
      text(x + 28, 244, name, 32, c[l], 'font-weight="700"') + text(x + 28, 274, sub, 18, c.mute) +
      lines.map((t, j) => text(x + 28, 314 + j * 26, t, 19, c.fg)).join('')
  }).join(''))
}

for (const theme of ['dark', 'light']) for (const [n, f] of Object.entries({ hero, flow, lanes })) w(`${out}/${n}-${theme}.svg`, f(theme))

// feature icons: self-contained dark tiles, so one file reads on both GitHub themes
const used = ['route-map', 'scaffold', 'proxy', 'health', 'doctor', 'suggest', 'sessions', 'sanctum', 'cache', 'queue', 'models', 'rate-limit', 'shadow', 'canary', 'flags', 'compose', 'bench', 'tracing', 'response-cache', 'console', 'streaming', 'signed-urls', 'crypt', 'validation', 'resources', 'storage', 'helper-php', 'dev', 'logs', 'export-config']
for (const [n, t, , body] of ICONS.filter(i => used.includes(i[0]))) {
  const inner = iconSvg(body, 24).replace(/var\(--signal-ink,#c6ff3d\)/g, '#c6ff3d').replace(/var\(--icon-fill,none\)/g, 'none').replace(/currentColor/g, '#ececef')
  w(`${out}/icons/${n}.svg`, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40" width="40" height="40" role="img" aria-label="${t}"><rect width="40" height="40" rx="9" fill="#0f1114"/>${inner.replace('<svg ', '<svg x="8" y="8" ')}</svg>`)
}
