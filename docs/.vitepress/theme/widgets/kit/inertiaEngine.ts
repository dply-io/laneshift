// Plain module (not a component, the register glob ignores .ts): the inertia-laravel 3.8 rules from
// Middleware::handle, PropsResolver, Response::toResponse, ported to JS. Verified against tests/Fixtures/inertia/*.json
// by docs/.vitepress/theme/widgets/kit/inertiaEngine.check.mjs. Same names as ARCHITECTURE.md section 32.
export type Spec = any
export type Session = { errors?: Record<string, Record<string, string[]>>; old?: any; flash?: any; clear_history?: boolean; preserve_fragment?: boolean }
export type Cfg = { component: string; version?: string | null; shared?: Record<string, Spec>; props?: Record<string, Spec> | any[]; encrypt_history?: boolean; respond?: { redirect?: string; location?: string; empty?: boolean }; page_mode?: 'script' | 'attribute'; root_id?: string; with_all_errors?: boolean; origin?: string }
export type Req = { method: string; uri: string; headers?: Record<string, string>; session?: Session }
export type Res = { status: number; headers: Record<string, string>; body: string; page?: any; session: Session }

const isSpec = (s: any) => s && typeof s === 'object' && !Array.isArray(s) && typeof s.$ === 'string'
const isArr = (v: any) => v && typeof v === 'object' // PHP arrays: JSON objects and lists
const split = (h?: string) => (h ?? '').split(',').filter((x) => x !== '' && x !== '0')

// PHP json_encode: "/" -> "\/", non-ASCII -> \uXXXX (lowercase), JSON_HEX_TAG -> \u003C \u003E (uppercase)
export function phpJson(v: any, hexTag = false) {
  let s = JSON.stringify(v).replace(/\//g, '\\/').replace(/[\u0080-\uffff]/g, (c) => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'))
  if (hexTag) s = s.replace(/</g, '\\u003C').replace(/>/g, '\\u003E')
  return s
}
const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#039;')

// Request::fullUrl() minus origin, then the trailing-slash rule from Response::getUrl
export function pageUrl(uri: string) {
  const [raw, q] = [uri.split('?')[0], uri.includes('?') ? uri.slice(uri.indexOf('?') + 1) : '']
  // Symfony normalizeQueryString: decode, sort by key, re-encode (RFC 3986)
  const dec = (s: string) => { try { return decodeURIComponent(s.replace(/\+/g, ' ')) } catch { return s } }
  const enc = (s: string) => encodeURIComponent(s).replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase())
  const pairs = q.split('&').filter(Boolean).map((p) => { const i = p.indexOf('='); return i < 0 ? [dec(p), ''] : [dec(p.slice(0, i)), dec(p.slice(i + 1))] })
  const qs = pairs.sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0)).map(([k, v]) => `${enc(k)}=${enc(v)}`).join('&')
  const path = '/' + raw.replace(/^\/+/, '').replace(/\/+$/, '')
  const url = path + (qs ? '?' + qs : '')
  return raw.endsWith('/') ? (path.endsWith('/') ? path : path + '/') + (qs ? '?' + qs : '') : url
}

function unpackDots(props: Record<string, any>) {
  for (const k of Object.keys(props)) {
    if (!k.includes('.')) continue
    const v = props[k]; delete props[k]
    const seg = k.split('.'); let cur = props
    for (const s of seg.slice(0, -1)) { if (!isArr(cur[s]) || isSpec(cur[s])) cur[s] = {}; cur = cur[s] }
    cur[seg[seg.length - 1]] = v
  }
  return props
}

// kind traits, as the PHP prop classes expose them
function traits(s: Spec) {
  if (!isSpec(s)) return { plain: true } as any
  const k = s.$, m = k === 'merge' ? s : s.merge != null ? s.merge : null
  const t: any = { always: k === 'always', ignoreFirst: k === 'optional' || k === 'defer', defer: k === 'defer', group: s.group ?? 'default', once: k === 'once', onceKey: s.as ?? null, object: k === 'object', merge: m !== null, deep: !!m?.deep, append: true, appendPaths: [] as string[], prependPaths: [] as string[], matchOn: [] as string[] }
  if (m) {
    if (m.prepend === true) t.append = false
    for (const a of Array.isArray(m.append) ? m.append : []) { if (Array.isArray(a)) { t.appendPaths.push(a[0]); if (a[1]) t.matchOn.push(`${a[0]}.${a[1]}`) } else t.appendPaths.push(a) }
    for (const a of Array.isArray(m.prepend) ? m.prepend : []) t.prependPaths.push(a)
    for (const a of Array.isArray(m.prepend_paths) ? m.prepend_paths : []) t.prependPaths.push(a)
    if (m.match_on) t.matchOn = [...t.matchOn, ...(Array.isArray(m.match_on) ? m.match_on : [m.match_on])].length && (t.matchOn = [...(Array.isArray(m.match_on) ? m.match_on : [m.match_on])]) // matchOn() replaces
  }
  return t
}

export class PropsResolver {
  isPartial: boolean; isInertia: boolean; only: string[] | null; except: string[] | null; reset: string[]; loadedOnce: string[]
  meta: Record<string, any> = { mergeProps: [], prependProps: [], deepMergeProps: [], matchPropsOn: [], deferredProps: {}, onceProps: {} }
  sharedKeys: string[] = []
  component: string
  constructor(h: Record<string, string>, component: string) {
    this.component = component
    this.isPartial = h['x-inertia-partial-component'] === component
    this.isInertia = !!h['x-inertia']
    const p = (k: string) => { const a = split(h[k]); return a.length ? a : null }
    this.only = p('x-inertia-partial-data'); this.except = p('x-inertia-partial-except')
    this.reset = p('x-inertia-reset') ?? []; this.loadedOnce = p('x-inertia-except-once-props') ?? []
  }
  resolve(shared: Record<string, Spec>, props: Record<string, Spec>) {
    this.sharedKeys = [...new Set(Object.keys(shared).map((k) => k.split('.')[0]))]
    const out = this.resolveProps(unpackDots({ ...shared, ...props }))
    const m: any = { sharedProps: this.sharedKeys, ...this.meta }
    for (const k of Object.keys(m)) if (Array.isArray(m[k]) ? !m[k].length : !Object.keys(m[k]).length) delete m[k]
    return [out, m] as const
  }
  private sameOrDesc = (p: string, parent: string) => p === parent || p.startsWith(parent + '.')
  private matchesOnly = (p: string) => this.only!.some((o) => this.sameOrDesc(p, o))
  private leadsToOnly = (p: string) => this.only!.some((o) => o.startsWith(p + '.'))
  private matchesExcept = (p: string) => this.except!.some((o) => this.sameOrDesc(p, o))
  private inPartialMeta(p: string) { return !((this.only && !this.matchesOnly(p)) || (this.except && this.matchesExcept(p))) }
  private include(t: any, p: string, parentResolved: boolean) {
    if (!this.isPartial || t.always || parentResolved) return true
    if (this.only && !this.matchesOnly(p) && !this.leadsToOnly(p)) return false
    return !(this.except && this.matchesExcept(p))
  }
  private loaded(t: any, p: string) { return t.once && this.loadedOnce.includes(t.onceKey ?? p) }
  private mergeMeta(t: any, p: string) {
    if (this.reset.includes(p)) return
    if (this.isPartial && !this.inPartialMeta(p)) return
    const m = this.meta
    if (t.deep) m.deepMergeProps.push(p)
    else if (t.append && !t.appendPaths.length && !t.prependPaths.length) m.mergeProps.push(p)
    else if (!t.append && !t.appendPaths.length && !t.prependPaths.length) m.prependProps.push(p)
    else { t.appendPaths.forEach((a: string) => m.mergeProps.push(`${p}.${a}`)); t.prependPaths.forEach((a: string) => m.prependProps.push(`${p}.${a}`)) }
    t.matchOn.forEach((a: string) => m.matchPropsOn.push(`${p}.${a}`))
  }
  private onceMeta(t: any, p: string) {
    if (this.isPartial && !this.inPartialMeta(p)) return
    this.meta.onceProps[t.onceKey ?? p] = { prop: p, expiresAt: null }
  }
  // true = excluded from the first load (metadata collected before removal)
  private excludeFirst(t: any, p: string) {
    if (t.ignoreFirst) {
      if (t.defer && !this.loaded(t, p)) (this.meta.deferredProps[t.group] ??= []).push(p)
      if (t.merge) this.mergeMeta(t, p)
      if (t.once) this.onceMeta(t, p)
      return true
    }
    if (this.isInertia && this.loaded(t, p)) { this.onceMeta(t, p); return true }
    return false
  }
  private resolveProps(props: any, prefix = '', parentResolved = false): any {
    const out: any = Array.isArray(props) ? [] : {}
    for (const key of Object.keys(props)) {
      const path = prefix === '' ? key : `${prefix}.${key}`
      let prop = props[key], t = traits(prop)
      if (!this.include(t, path, parentResolved)) continue
      if (!this.isPartial && this.excludeFirst(t, path)) continue
      let value = isSpec(prop) ? (t.object ? prop.props : prop.value) : prop
      if (isSpec(value)) { prop = value; t = traits(prop); if (!this.isPartial && this.excludeFirst(t, path)) continue; value = t.object ? prop.props : prop.value } // closure returned a prop type
      if (t.merge) this.mergeMeta(t, path)
      if (t.once) this.onceMeta(t, path)
      const wasArray = !isSpec(prop) || t.object
      out[Array.isArray(props) ? out.length : key] = isArr(value) && !(prop?.opaque) ? this.resolveProps(value, path, parentResolved || !wasArray ? true : false) : value
    }
    return out
  }
}

// Middleware::resolveValidationErrors
export function resolveErrors(session: Session | undefined, headers: Record<string, string>, all = false) {
  if (!session?.errors) return {}
  const bags: Record<string, any> = {}
  for (const [name, msgs] of Object.entries(session.errors)) bags[name] = Object.fromEntries(Object.entries(msgs).map(([f, m]) => [f, all ? m : m[0]]))
  const hb = headers['x-inertia-error-bag']
  if ('default' in bags && hb) return { [hb]: bags.default }
  if ('default' in bags) return bags.default
  return bags
}

const redirectBody = (to: string) => `<!DOCTYPE html>\n<html>\n    <head>\n        <meta charset="UTF-8" />\n        <meta http-equiv="refresh" content="0;url='${esc(to)}'" />\n\n        <title>Redirecting to ${esc(to)}</title>\n    </head>\n    <body>\n        Redirecting to <a href="${esc(to)}">${esc(to)}</a>.\n    </body>\n</html>`

export function handle(cfg: Cfg, req: Req): Res {
  const origin = cfg.origin ?? 'http://localhost', method = req.method.toUpperCase()
  const h: Record<string, string> = {}
  for (const [k, v] of Object.entries(req.headers ?? {})) h[k.toLowerCase()] = v
  const abs = (u: string) => (/^[a-z][a-z0-9+.-]*:/i.test(u) ? u : origin + (u.startsWith('/') ? u : '/' + u))
  const version = cfg.version ?? '', sess: Session = JSON.parse(JSON.stringify(req.session ?? {}))
  const inertia = !!h['x-inertia']
  let flashPulled = false

  // --- route handler ---
  let status = 200, headers: Record<string, string> = {}, body = '', page: any, isRedirect = false, vary = true
  const r = cfg.respond
  const reflashed = { v: false }
  if (r?.redirect) { status = 302; headers = { 'content-type': 'text/html; charset=utf-8', location: abs(r.redirect) }; body = redirectBody(headers.location); isRedirect = true }
  else if (r?.location) { status = inertia ? 409 : 302; headers = inertia ? { 'content-type': 'text/html; charset=utf-8', 'x-inertia-location': r.location } : { 'content-type': 'text/html; charset=utf-8', location: abs(r.location) }; body = inertia ? '' : redirectBody(r.location); if (inertia) reflashed.v = true; isRedirect = !inertia }
  else if (r?.empty) { status = 200; headers = { 'content-type': 'text/html; charset=utf-8' } }
  else {
    const shared: Record<string, Spec> = { errors: { $: 'always', value: resolveErrors(sess, h, cfg.with_all_errors), opaque: true }, ...(cfg.shared ?? {}) }
    const props = Array.isArray(cfg.props) ? {} : { ...(cfg.props ?? {}) }
    const [rp, meta] = new PropsResolver(h, cfg.component).resolve(shared, props)
    const flash = sess.flash && Object.keys(sess.flash).length ? sess.flash : null
    page = { component: cfg.component, props: rp, url: pageUrl(req.uri), version, ...meta }
    if (sess.clear_history) page.clearHistory = true
    if (cfg.encrypt_history) page.encryptHistory = true
    if (flash) { page.flash = flash; flashPulled = true }
    if (sess.preserve_fragment) page.preserveFragment = true
    if (inertia) { status = 200; headers = { 'content-type': 'application/json', 'x-inertia': 'true' }; body = phpJson(page) }
    else {
      const id = cfg.root_id ?? 'app'
      const shell = cfg.page_mode === 'attribute' ? `<div id="${id}" data-page="${esc(phpJson(page).replace(/\\\//g, '/').replace(/\\u([0-9a-f]{4})/g, (_, x) => String.fromCharCode(parseInt(x, 16))))}"></div>` : `<script data-page="${id}" type="application/json">${phpJson(page, true)}</script><div id="${id}"></div>`
      status = 200; headers = { 'content-type': 'text/html; charset=utf-8' }
      body = `<!DOCTYPE html>\n<html lang="en">\n<head><meta charset="utf-8"><title>Inertia</title></head>\n<body>\n${shell}</body>\n</html>\n`
    }
  }

  // --- Middleware::handle tail ---
  headers.vary = 'X-Inertia'
  const isLocation = status === 409 && 'x-inertia-location' in headers
  let reflash = isRedirect || isLocation
  const out = (): Res => {
    const after: Session = { ...sess }
    delete after.errors; delete after.old // flash.new ages out at the end of the request; reflash/reflash() below keeps it
    if (flashPulled && !reflash) delete after.flash
    if (flashPulled && !reflash) delete after.clear_history
    if (sess.clear_history && page) delete after.clear_history
    if (page) delete after.preserve_fragment
    if (reflash) { after.flash = sess.flash; if (sess.errors && versionChanged) after.errors = sess.errors }
    if (!after.flash) delete after.flash
    return { status, headers: Object.fromEntries(Object.entries(headers).sort()), body, page, session: after }
  }
  let versionChanged = false
  if (!inertia) return out()
  if (method === 'GET' && (h['x-inertia-version'] ?? '') !== version) {
    versionChanged = true; reflash = true
    status = 409; body = ''; headers = { 'content-type': 'text/html; charset=utf-8', 'x-inertia-location': abs(req.uri), 'x-inertia-version': version }
    flashPulled = false
  }
  if (status === 200 && body === '') { // Redirect::back()
    const to = h['referer'] || origin + '/'
    status = 302; headers = { 'content-type': 'text/html; charset=utf-8', location: to }; body = redirectBody(to); reflash = true
  }
  if (status === 302 && ['PUT', 'PATCH', 'DELETE', 'QUERY'].includes(method)) status = 303
  if (isRedirect && (headers.location ?? '').includes('#') && ![h['x-moz'], h['purpose'], h['sec-purpose']].some((v) => v?.toLowerCase() === 'prefetch')) {
    headers = { 'content-type': 'text/html; charset=utf-8', 'x-inertia-redirect': headers.location }; status = 409; body = ''
  }
  return out()
}
