import { dioBody } from './dio.mjs'
import { isoCss } from './isotheme.mjs'
import { wordmarkGroup, PAL } from './logo.mjs'
const FONT = "Menlo, 'JetBrains Mono', 'DejaVu Sans Mono', monospace"
const ART = { home: 'route-map', docs: 'compose', demo: 'console' }
const COPY = {
  home: { tag: 'laravel package', h: ['Keep Laravel.', 'Move the hot routes.'], sub: 'Serve selected routes from Rust or Go behind one domain.' },
  docs: { tag: 'documentation', h: ['Docs for', 'every lane.'], sub: 'Route map, sessions, cache, queues, shadow requests and more.' },
  demo: { tag: 'live demo', h: ['See a request', 'pick its lane.'], sub: 'A demo Laravel app with Rust and Go lanes behind the proxy.' },
}
const VARS = '--lane-rust:#ff7a3d;--lane-go:#2fd0e8;--lane-php:#a78bfa;--signal-ink:#c6ff3d;--edge:#343840;--muted-foreground:#8a8f99;--destructive:#ff6b5e;--warn:#ffb224;--card:#0d0e10;--foreground:#ececef;--plus:#565c66;--font-mono:Menlo,monospace'
export const og = k => { const c = COPY[k], p = PAL.dark, wm = wordmarkGroup(p, 70, 74, 1.7), lines = c.sub.length > 46 ? [c.sub.slice(0, c.sub.lastIndexOf(' ', 46)), c.sub.slice(c.sub.lastIndexOf(' ', 46) + 1)] : [c.sub]
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1200 630" width="1200" height="630" class="iso lh" font-family="${FONT}" font-size="12"><style>${isoCss('dark')}.iso{${VARS}}</style><defs><pattern id="g" width="30" height="30" patternUnits="userSpaceOnUse"><circle cx="1" cy="1" r="1.1" fill="#565c66" opacity=".45"/></pattern><radialGradient id="r" cx="78%" cy="72%" r="55%"><stop offset="0" stop-color="#c6ff3d" stop-opacity=".1"/><stop offset="1" stop-color="#c6ff3d" stop-opacity="0"/></radialGradient></defs>` +
    `<rect width="1200" height="630" fill="#08090a"/><rect width="1200" height="630" fill="url(#g)"/><rect width="1200" height="630" fill="url(#r)"/><rect x="24" y="24" width="1152" height="582" fill="none" stroke="#1f2226"/>` +
    `<g transform="translate(560 250) scale(1.38)">${dioBody(ART[k])}</g>` + wm.svg +
    `<g transform="translate(1130 70)"><rect x="-${c.tag.length * 11 + 32}" y="-22" width="${c.tag.length * 11 + 32}" height="40" rx="2" fill="#08090a" stroke="#c6ff3d"/><text x="-16" y="4" text-anchor="end" font-size="18" fill="#c6ff3d">${c.tag}</text></g>` +
    `<text x="70" y="270" font-size="60" font-weight="700" fill="#ececef">${c.h[0]}</text><text x="70" y="344" font-size="60" font-weight="700" fill="#c6ff3d">${c.h[1]}</text>` +
    lines.map((l, i) => `<text x="70" y="${410 + i * 30}" font-size="22" fill="#8a8f99">${l}</text>`).join('') +
    `<g font-size="22"><rect x="70" y="540" width="14" height="14" fill="#ff7a3d"/><rect x="92" y="540" width="14" height="14" fill="#2fd0e8"/><rect x="114" y="540" width="14" height="14" fill="#a78bfa"/><text x="148" y="553" fill="#8a8f99">github.com/dply-io/laneshift</text></g></svg>` }
