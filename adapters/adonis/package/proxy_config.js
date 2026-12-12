// No lane may log anyone in or out (docs/plans/login-writes.md). The proxy has these built in, and more spellings;
// they are exported too so the config says so. Add this app's own auth paths to `pins` with reason 'auth'.
const AUTH_PATHS = [
  '/login', '/logout', '/register', '/signup', '/forgot-password', '/reset-password', '/reset-password/*', '/password', '/password/*',
]

/**
 * Turns config/laneshift.ts into the JSON laneshift-proxy reads (ARCHITECTURE.md §1).
 * AdonisJS is the proxy's `origin`, under the lane name `origin` (default "node"). `pins`
 * (after the auth paths), `fallback_cookie` and per-lane `capabilities` pass through as written.
 */
export function toProxyConfig({ app_url: appUrl, lanes = {}, routes = [], ...rest }) {
  const origin = rest.origin ?? 'node'
  // The origin can do everything.
  const all = { ...lanes, [origin]: { capabilities: ['*'], ...lanes[origin], url: appUrl } }

  for (const [name, lane] of Object.entries(all)) {
    if (!/^https?:\/\/[^/]+/.test(lane?.url ?? '')) {
      throw new Error(`lane "${name}" has an invalid url "${lane?.url}" (check app_url and lanes)`)
    }
  }
  for (const [i, route] of routes.entries()) {
    if (!/^[/*]/.test(route.path ?? '')) throw new Error(`route ${i}: path must start with / or *`)
    if (!Object.hasOwn(all, route.lane)) {
      throw new Error(`route ${i} (${route.path}): unknown lane "${route.lane}"`)
    }
    // The proxy skips its response cache for cookies named *_session, which
    // `adonis-session` is not: without this, one user's page is served to the next.
    if (route.cache && !route.cache.vary?.some((name) => name.toLowerCase() === 'cookie')) {
      throw new Error(`route ${i} (${route.path}): cache needs vary: ['Cookie'] on AdonisJS`)
    }
  }
  // The proxy silently drops a malformed pin, which would let the path move off the origin.
  for (const [i, pin] of (rest.pins ?? []).entries()) {
    if (!pin?.path?.startsWith('/')) throw new Error(`pin ${i}: path must start with /`)
  }
  const fallback = rest.fallback_lane ?? origin
  if (!Object.hasOwn(all, fallback)) throw new Error(`fallback_lane: unknown lane "${fallback}"`)

  const pins = [...AUTH_PATHS.map((path) => ({ path, reason: 'auth' })), ...(rest.pins ?? [])]

  return { ...rest, origin, lanes: all, routes, fallback_lane: fallback, pins }
}
