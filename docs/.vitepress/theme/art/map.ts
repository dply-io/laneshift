// Which icon and hero illustration a docs page gets, by path slug (no base, no extension). Edit here, never in the .md pages.
// Heroes live in ./hero/<name>.svg, icons in the sprite (public/art/icons.svg, id ls-<name>). Unknown pages simply get nothing.
export interface PageArt { icon: string; hero?: string; kicker?: string }

const f = (icon: string, hero = icon, kicker = ''): PageArt => ({ icon, hero, kicker })

// the first page of each sidebar section gets that section's small diagram (./section/<name>.svg, scripts/art/sections.mjs)
export const SECTIONS: Record<string, string> = {
  '': 'start', 'move-a-route': 'move', 'features/sessions': 'share', 'features/shadow': 'rollout', 'features/doctor': 'operate', 'reference/commands': 'reference',
}

export const PAGES: Record<string, PageArt> = {
  // start, guides, reference: icon only (sidebar), no hero
  '': { icon: 'route-map' },
  'quick-start': { icon: 'dev' },
  playground: { icon: 'scaffold' },
  'move-a-route': { icon: 'queue' },
  compatibility: { icon: 'health' },
  'send-work': { icon: 'queue' },
  'send-jobs': { icon: 'cache' },
  'send-rust-lane': { icon: 'helper-rust' },
  'send-go-lane': { icon: 'helper-go' },
  'reference/limits': { icon: 'rate-limit' },
  icons: { icon: 'suggest' },
  'reference/commands': { icon: 'dev' },
  'reference/rust': { icon: 'helper-rust' },
  'reference/go': { icon: 'helper-go' },
  'reference/helpers': { icon: 'helper-rust' },
  // features that exist today
  'features/route-map': f('route-map'),
  // no hero art: sidebar icon only
  'features/contracts': { icon: 'export-config' },
  'features/sessions': f('sessions'),
  'features/proxy': f('proxy'),
  'features/cache': f('cache'),
  'features/models': f('models'),
  'features/shadow': f('shadow'),
  'features/doctor': f('doctor'),
  'features/sanctum': f('sanctum'),
  'features/rate-limit': f('rate-limit'),
  'features/tracing': f('tracing'),
  'features/bench': f('bench'),
  'features/make-lane': f('suggest', 'make-lane'),
  'features/streaming': f('streaming'),
  'features/flags-maintenance': f('flags', 'flags-maintenance'),
  'features/compose': f('compose'),
  // round 3 and friends: pages land from other workstreams, the art is ready for them
  'features/response-cache': f('response-cache'),
  'features/console': f('console'),
  'features/signed-urls': f('signed-urls'),
  'features/validation': f('validation'),
  'features/resources': f('resources'),
  'features/storage': f('storage', 'storage'),
  // 29 and 30 land from other branches; the art is ready for them
  'features/inertia': f('sessions'),
  'features/livewire': f('streaming'),
  'features/dev': f('dev'),
  'ROADMAP-IDEAS': { icon: 'suggest' },
}

// near-miss slugs from other workstreams resolve by their last path segment
const ALIASES: Record<string, string> = {
  crypt: 'features/signed-urls', hash: 'features/signed-urls', encryption: 'features/signed-urls', 'crypt-and-hash': 'features/signed-urls',
  pagination: 'features/resources', 'api-resources': 'features/resources', signed: 'features/signed-urls', 'signed-url': 'features/signed-urls',
  'live-console': 'features/console', broadcasting: 'features/storage', 'storage-broadcasting': 'features/storage', rcache: 'features/response-cache', 'cache-tags': 'features/response-cache', 'response-cache-tags': 'features/response-cache',
  canaries: 'features/shadow', flags: 'features/flags-maintenance', maintenance: 'features/flags-maintenance', suggest: 'features/make-lane', 'make-lane-suggest': 'features/make-lane',
  'rate-limiting': 'features/rate-limit', logs: 'features/tracing', websocket: 'features/streaming', sse: 'features/streaming',
}

export function slugOf(path: string, base = '/docs/'): string {
  const p = path.startsWith(base) ? path.slice(base.length) : path.replace(/^\//, '')
  return p.replace(/[?#].*$/, '').replace(/\.html$/, '').replace(/\/index$/, '').replace(/\/$/, '')
}

export function artFor(slug: string): PageArt | undefined {
  if (PAGES[slug]) return PAGES[slug]
  const last = slug.split('/').pop() || ''
  return PAGES[`features/${last}`] || (ALIASES[last] ? PAGES[ALIASES[last]] : undefined)
}
