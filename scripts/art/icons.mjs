// One icon language: 24px grid, 1.5px stroke, round caps/joins, one lime accent detail, optional lane-colour fill.
// P = base stroke path, A = accent stroke path, D = accent dot, F = lane-tinted fill (set --icon-fill on the consumer).
const ACC = 'var(--signal-ink,#c6ff3d)'
const P = d => `<path d="${d}"/>`
const A = d => `<path d="${d}" stroke="${ACC}"/>`
const D = (x, y, r = 1.4) => `<circle cx="${x}" cy="${y}" r="${r}" fill="${ACC}" stroke="none"/>`
const F = d => `<path d="${d}" fill="var(--icon-fill,none)" fill-opacity=".22" stroke="none"/>`
const R = (x, y, w, h, r = 1.5) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}"/>`
const AR = (x, y, w, h, r = 1.5, extra = '') => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" stroke="${ACC}" ${extra}/>`
const FR = (x, y, w, h, r = 1.5) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" fill="var(--icon-fill,none)" fill-opacity=".22" stroke="none"/>`
const C = (x, y, r) => `<circle cx="${x}" cy="${y}" r="${r}"/>`

// [name, title, group, body]
export const ICONS = [
  ['route-map', 'Route map', 'routing', P('M2.5 12h6.5M9 12c3.5 0 3.5-6 7-6h5.5M9 12h12.5M9 12c3.5 0 3.5 6 7 6h5.5') + D(9, 12, 2)],
  ['scaffold', 'Lane scaffolding', 'tooling', FR(4, 4, 12, 12) + R(4, 4, 12, 12) + P('M8 20h12V8') + A('M10 7v6M7 10h6')],
  ['sessions', 'Sessions', 'auth', FR(3, 6, 18, 12) + R(3, 6, 18, 12, 2) + C(8.5, 11, 2) + P('M5.5 15.5c.6-1.6 4.4-1.6 5 0') + A('M14 10.5h4.5M14 13.5h3')],
  ['proxy', 'Proxy', 'routing', FR(8, 7, 8, 10) + R(8, 7, 8, 10) + P('M2 12h6M16 12h4.5') + A('M18.5 9.5l3 2.5-3 2.5')],
  ['fallback', 'Fallback lane', 'routing', P('M3 6h10c4 0 4 6 8 6M3 12h18') + A('M3 18h10c4 0 4-6 8-6') + D(21, 12)],
  ['health', 'Health check', 'routing', P('M2 12h5l1.8-4M13 16.5l1.8-4.5H22') + A('M8.8 8l4.2 8.5')],
  ['cache', 'Cache', 'state', F('M5 6c0 1.7 3.1 3 7 3s7-1.3 7-3-3.1-3-7-3-7 1.3-7 3z') + P('M5 6c0 1.7 3.1 3 7 3s7-1.3 7-3-3.1-3-7-3-7 1.3-7 3zM5 6v12c0 1.7 3.1 3 7 3s7-1.3 7-3V6') + A('M5 12c0 1.7 3.1 3 7 3s7-1.3 7-3')],
  ['locks', 'Locks', 'state', FR(5, 11, 14, 10, 2) + R(5, 11, 14, 10, 2) + P('M8 11V8a4 4 0 0 1 8 0v3') + D(12, 15.5, 1.5) + A('M12 16.5v2')],
  ['queue', 'Queue bridge', 'state', P('M3 6h10M3 12h10M3 18h6') + A('M15 18h6M18.5 15l2.5 3-2.5 3')],
  ['models', 'Model import', 'tooling', P('M8 4C6 4 5 5 5 7v2c0 1.5-1 3-2 3 1 0 2 1.5 2 3v2c0 2 1 3 3 3M16 4c2 0 3 1 3 3v2c0 1.5 1 3 2 3-1 0-2 1.5-2 3v2c0 2-1 3-3 3') + A('M10 12h4')],
  ['shadow', 'Shadow requests', 'observability', FR(3, 3, 12, 12) + R(3, 3, 12, 12) + AR(9, 9, 12, 12, 1.5, 'stroke-dasharray="2.5 2.5"')],
  ['doctor', 'Doctor', 'tooling', P('M9 3h6v6h6v6h-6v6H9v-6H3V9h6z') + A('M6.5 12h3l1.5-3 2 6 1.5-3h3')],
  ['sanctum', 'Sanctum tokens', 'auth', F('M12 3l8 3v6c0 4.5-3.2 7.8-8 9-4.8-1.2-8-4.5-8-9V6z') + P('M12 3l8 3v6c0 4.5-3.2 7.8-8 9-4.8-1.2-8-4.5-8-9V6z') + A('M8.5 12l2.5 2.5 4.5-5')],
  ['rate-limit', 'Rate limiting', 'state', P('M3.5 17a8.5 8.5 0 1 1 17 0M12 5.5v1.5M5.6 9l1.2.8M18.4 9l-1.2.8') + A('M12 17l4-5') + D(12, 17, 1.6)],
  ['tracing', 'Tracing', 'observability', R(3, 4, 9, 4, 1) + R(8, 10, 10, 4, 1) + R(13, 16, 8, 4, 1) + A('M10 8v2M15.5 14v2')],
  ['bench', 'Benchmarks', 'observability', C(12, 13.5, 7.5) + P('M9.5 2.5h5M12 6v1.5') + A('M12 13.5l3.5-3.5')],
  ['suggest', 'make:lane suggest', 'tooling', P('M3 6h7M3 12h5M3 18h4') + A('M17 3.5l1.3 3.6 3.7 1.3-3.7 1.3L17 13.3l-1.3-3.6L12 8.4l3.7-1.3z')],
  ['streaming', 'SSE and WebSocket', 'routing', P('M2 9q2.5-5 5 0t5 0 5 0 5 0') + A('M2 16h6M11 16h3M17 16h5')],
  ['flags', 'Feature flags', 'state', P('M5 21V4') + F('M5 5h12l-2.5 4 2.5 4H5z') + A('M5 5h12l-2.5 4 2.5 4H5')],
  ['maintenance', 'Maintenance mode', 'state', FR(3, 7, 18, 6, 1) + R(3, 7, 18, 6, 1) + P('M6 13v8M18 13v8') + A('M9 7l-3 6M14 7l-3 6M19 7l-3 6')],
  ['compose', 'Docker compose', 'tooling', R(3, 14, 8, 7, 1.5) + R(13, 14, 8, 7, 1.5) + FR(8, 3, 8, 7, 1.5) + R(8, 3, 8, 7, 1.5) + A('M12 10v2M7 14v-2h10v2')],
  ['canary', 'Canary rollout', 'rollout', P('M2.5 12H8c3 0 3-6 6-6h7.5') + A('M8 12c3 0 3 6 6 6h4') + D(20, 18, 1.5) + P('M18.5 3.5L21.5 6l-3 2.5')],
  ['response-cache', 'Response cache', 'state', F('M12 3l9 4.5-9 4.5-9-4.5z') + P('M12 3l9 4.5-9 4.5-9-4.5zM3 12l9 4.5 9-4.5') + A('M3 16.5l9 4.5 9-4.5')],
  ['console', 'Live console', 'observability', R(3, 4, 18, 16, 2) + P('M3 8.5h18') + A('M6.5 16l3-3.5 2.5 2 4-4.5 1.5 1.5')],
  ['signed-urls', 'Signed URLs', 'auth', P('M9.5 13.5a3 3 0 0 0 4.2 0l2.3-2.3a3 3 0 0 0-4.2-4.2l-.8.8M12.5 10.5a3 3 0 0 0-4.2 0L6 12.8a3 3 0 0 0 4.2 4.2l.8-.8') + `<circle cx="18" cy="18" r="3.2" fill="var(--icon-fill,none)" fill-opacity=".3" stroke="${ACC}"/>` + A('M16.7 18l1 1 1.7-2')],
  ['crypt', 'Crypt', 'auth', C(8, 15.5, 4.5) + P('M11.2 12.3L20.5 3M17 6.5l2.5 2.5') + D(8, 15.5, 1.3)],
  ['hash', 'Hash', 'auth', P('M9.5 3L7.5 21M16.5 3l-2 18') + A('M4 9h17M3 15h17')],
  ['validation', 'Validation', 'data', FR(5, 4, 14, 17, 2) + R(5, 4, 14, 17, 2) + P('M9.5 4V3h5v1M8.5 8.5h7M8.5 12h4') + A('M9 16.5l2 2 4-4')],
  ['resources', 'API resources', 'data', R(3, 4, 18, 16, 2) + FR(7.5, 8.5, 9, 7, 1) + AR(7.5, 8.5, 9, 7, 1)],
  ['pagination', 'Pagination', 'data', P('M7 8l-4 4 4 4M17 8l4 4-4 4') + FR(9.5, 7, 5, 10, 1.5) + AR(9.5, 7, 5, 10, 1.5)],
  ['storage', 'Storage', 'data', FR(3, 14, 18, 6, 2) + R(3, 14, 18, 6, 2) + P('M5.5 14l2-9h9l2 9M7 17h5') + D(17, 17, 1.2)],
  ['broadcasting', 'Broadcasting', 'data', D(12, 12, 2) + P('M8.2 8.2a5.4 5.4 0 0 0 0 7.6M15.8 8.2a5.4 5.4 0 0 1 0 7.6M5 5a10 10 0 0 0 0 14M19 5a10 10 0 0 1 0 14')],
  ['dev', 'laneshift:dev', 'tooling', R(3, 4, 18, 16, 2) + P('M7 10l3 2-3 2') + A('M12.5 15.5H17')],
  ['helper-rust', 'Rust helper crate', 'libraries', F('M12 3l8 4.5v9L12 21l-8-4.5v-9z') + P('M12 3l8 4.5v9L12 21l-8-4.5v-9zM4 7.5l8 4.5 8-4.5') + A('M12 12v9')],
  ['helper-go', 'Go helper module', 'libraries', F('M12 3l7.8 4.5v9L12 21l-7.8-4.5v-9z') + P('M12 3l7.8 4.5v9L12 21l-7.8-4.5v-9z') + A('M9.5 10l2.5 2-2.5 2M13 14.5h2.5')],
  ['helper-php', 'PHP package', 'libraries', FR(4, 9, 16, 12, 1.5) + R(4, 9, 16, 12, 1.5) + R(3, 4, 18, 5, 1) + A('M10 14h4')],
  ['csrf', 'CSRF', 'auth', R(3, 6, 18, 12, 2) + D(8, 12) + D(12, 12) + D(16, 12)],
  ['auth', 'Auth', 'auth', C(10, 8, 3.5) + P('M3.5 20c.5-4 3-6 6.5-6s6 2 6.5 6') + A('M16.5 9.5l2 2 3.5-4')],
  ['logs', 'JSON logs', 'observability', FR(5, 3, 14, 18, 2) + R(5, 3, 14, 18, 2) + P('M8.5 12h7M8.5 16h4') + A('M8.5 8h7')],
  ['export-config', 'Export config', 'tooling', P('M6 3h8l4 4v14H6zM14 3v4h4') + A('M9 14.5h6M12.5 12l2.5 2.5-2.5 2.5')],
]
export const iconSvg = (body, size = 24, extra = '') => `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"${extra}>${body}</svg>`
export const sprite = () => `<svg xmlns="http://www.w3.org/2000/svg" style="display:none">${ICONS.map(([n, t, , b]) => `<symbol id="ls-${n}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><title>${t}</title>${b}</symbol>`).join('')}</svg>`
