// The small diagram at the top of each sidebar section: request -> proxy -> Laravel or a lane, with what that section is about.
// 400 wide so its 14px labels stay readable on a phone. Materials and motion are the heroes' (iso.css).
import { tile } from '../../site/src/iso.js'
import { ICONS } from './icons.mjs'
// the icon the sidebar uses for that section
const icon = n => `<g transform="translate(2 3) scale(.75)" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">${ICONS.find(i => i[0] === n)[3]}</g>`
const esc = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
const S = 30
// a block whose footprint is centred on (x, y)
const at = (x, y, o = {}) => { const { w = 1.4, d = 1.4 } = o; return tile({ ...o, w, d, s: S, ox: x - (w - d) * .433 * S, oy: y - (w + d) * .25 * S }) }
const text = (x, y, s, fill = 'var(--foreground,#ececef)') => `<text x="${x}" y="${y}" text-anchor="middle" fill="${fill}">${esc(s)}</text>`
const note = (x, y, s) => text(x, y, s, 'var(--muted-foreground,#8a8f99)')
const rail = (d, cls = '', delay = 0) => `<path class="rail ${cls}" d="${d}"/><g class="pkt" style="offset-path:path('${d}');animation-delay:${delay}s"><circle r="3.5" fill="var(--signal-ink,#c6ff3d)"/></g>`

// php and lane are the two targets; `up`/`down` label their rails, `extra` draws on top
function flow({ ic, name, alt, x = 322, proxy = 'proxy', php = 'Laravel', lane = 'Rust/Go lane', up = '', down = '', dash = '', extra = '' }) {
  const a = `M52 110L160 110`, b = `M160 110L225 58L${x} 58`, c = `M160 110L225 162L${x} 162`
  return `<svg class="lh iso" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 236" role="img" aria-label="${esc(alt)}" font-family="var(--font-mono,ui-monospace,Menlo,monospace)" font-size="14">` +
    icon(ic) + `<text x="26" y="17" class="k2">${esc(name)}</text>` +
    rail(a) + rail(b, `php ${dash}`, 1.2) + rail(c, 'rust', 2.4) +
    at(48, 110, { port: false }) + at(160, 110, { h: 22, cls: 'sig' }) + at(x, 58, { lane: 'php' }) + at(x, 162, { lane: 'rust' }) +
    text(48, 158, 'request') + text(160, 158, proxy) + text(x, 108, php) + text(x, 212, lane) +
    (up ? note(208, 50, up) : '') + (down ? note(208, 186, down) : '') + extra + '</svg>'
}

export const SECTIONS = {
  start: flow({ ic: 'proxy', name: 'one domain', alt: 'Every request reaches the proxy on one domain. The proxy sends it to Laravel, or to a Rust or Go lane.' }),
  move: flow({ ic: 'route-map', name: 'move one route', alt: 'A rule in the route map sends one path, /search, to a Rust or Go lane. Every path without a rule goes to Laravel by default.', up: 'the rest', down: '/search' }),
  share: flow({ ic: 'sessions', name: 'shared state', alt: 'The proxy sends a request to Laravel or to a lane. Lanes read the session Laravel writes, and both use the same cache and queues, in Redis or the database.', x: 254, lane: 'lane',
    extra: rail('M254 58L344 110', 'php', .6) + rail('M254 162L344 110', 'rust', 1.8) + at(344, 110, { h: 14 }) + text(344, 158, 'Redis / DB') + note(344, 178, 'sessions') + note(344, 196, 'cache, queues') }),
  rollout: flow({ ic: 'shadow', name: 'shadow, a sample', alt: 'Shadow: on a shadowed route the lane answers the request, and the proxy replays a sample of GET and HEAD requests to Laravel and compares the two responses.', up: 'copy', down: 'answers', dash: 'dash' }),
  operate: flow({ ic: 'compose', name: 'check and watch', alt: 'laneshift:doctor checks the Laravel setup and the health URL of each lane, and the proxy writes one log line for every request.', proxy: 'proxy + log', lane: 'lane health ✓' }),
  reference: flow({ ic: 'dev', name: 'what to call', alt: 'Requests reach Laravel or a Rust or Go lane through the proxy. This section lists the artisan commands you run on the Laravel side and the Rust and Go APIs a lane calls.', up: 'artisan', down: 'Rust/Go API', lane: 'lane' }),
}
