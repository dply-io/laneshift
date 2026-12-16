// Real calls to the Laneshift stack (Go proxy -> php/rust/go lanes) for the widgets.
// Base URL, first match wins: ?stack=<url> (remembered for this tab only, sessionStorage; empty ?stack= forgets it) > window.__LANESHIFT_STACK__ > '' (same origin,
// i.e. the docs are served by the proxy at /docs/, as ./run.sh and laneshift.test do). A cross-origin base needs CORS + exposed X-Laneshift-* headers.
// When the stack does not answer GET /__laneshift/health, `call()` returns null and the widget falls back to its in-browser copy of the same
// logic (static hosting), which the frame badge states ("offline"). The internal mode name for that is 'simulated'.
import { computed, onBeforeUnmount, onMounted, reactive, ref, shallowRef, watch, type Ref } from 'vue'

export interface Hit { ok: boolean; status: number; lane: string; ms: number; url: string; method: string; headers: Record<string, string>; text: string; json: any }
export type LiveState = { mode: 'probing' | 'live' | 'simulated'; lane: string; status: number; ms: number; url: string; base: string; why: string; signIn?: boolean }

export function stackBase(): string {
  if (typeof window === 'undefined') return ''
  const w = window as any
  try {
    const q = new URLSearchParams(location.search).get('stack')
    if (q != null) { q ? sessionStorage.setItem('laneshift.stack', q) : sessionStorage.removeItem('laneshift.stack') }
    return (sessionStorage.getItem('laneshift.stack') ?? w.__LANESHIFT_STACK__ ?? '').replace(/\/+$/, '')
  } catch { return (w.__LANESHIFT_STACK__ ?? '').replace(/\/+$/, '') }
}

let probing: Promise<boolean> | undefined
export const stack = reactive({ online: undefined as boolean | undefined, base: '' })
/** Is the proxy up? Cached for the page; pass force to re-check. */
export function probe(force = false): Promise<boolean> {
  if (!probing || force) {
    const base = (stack.base = stackBase())
    probing = fetch(base + '/__laneshift/health', { cache: 'no-store', signal: AbortSignal.timeout(2500) })
      .then(async (r) => r.ok && (await r.json().catch(() => null))?.ok === true)
      .catch(() => false)
      .then((ok) => (stack.online = ok))
  }
  return probing
}

export async function live(path: string, init: RequestInit & { json?: unknown; form?: Record<string, string> } = {}): Promise<Hit> {
  const base = stackBase(), url = /^https?:/.test(path) ? path : base + path
  const headers = new Headers(init.headers)
  let body = init.body
  if (init.json !== undefined) { body = JSON.stringify(init.json); headers.set('Content-Type', 'application/json'); headers.set('Accept', 'application/json') }
  if (init.form) { body = new URLSearchParams(init.form); headers.set('Accept', headers.get('Accept') || 'application/json') }
  const method = (init.method || (body ? 'POST' : 'GET')).toUpperCase()
  const t0 = performance.now()
  const r = await fetch(url, { ...init, method, headers, body, redirect: init.redirect ?? 'manual', credentials: init.credentials ?? (base ? 'omit' : 'same-origin') })
  const text = r.type === 'opaqueredirect' ? '' : await r.text()
  const hs: Record<string, string> = {}; r.headers.forEach((v, k) => (hs[k] = v))
  let json: any = null; try { json = JSON.parse(text) } catch { /* not json */ }
  return { ok: r.ok, status: r.type === 'opaqueredirect' ? 302 : r.status, lane: hs['x-laneshift-lane'] || hs['x-served-by'] || (/^\/__laneshift\//.test(path) ? 'proxy' : '?'), ms: Math.round(performance.now() - t0), url: path, method, headers: hs, text, json }
}

/** Per-widget handle: `lv.call(...)` does a real request, or returns null (and flips the badge to "offline") when the stack is unreachable. */
export function useLive() {
  const st: Ref<LiveState> = ref({ mode: 'probing', lane: '', status: 0, ms: 0, url: '', base: '', why: '' })
  async function call(path: string, init?: Parameters<typeof live>[1]): Promise<Hit | null> {
    if (!(await probe())) { st.value = { ...st.value, mode: 'simulated', why: 'stack offline', base: stack.base }; return null }
    try {
      const h = await live(path, init)
      // a public demo keeps its signing and writing endpoints for signed-in visitors: fall back to the browser copy
      if (h.json?.sign_in_required) {
        st.value = { mode: 'simulated', lane: h.lane, status: h.status, ms: h.ms, url: `${h.method} ${path}`, base: stack.base, why: 'sign in to use the real stack', signIn: true }
        return null
      }
      st.value = { mode: 'live', lane: h.lane, status: h.status, ms: h.ms, url: `${h.method} ${path}`, base: stack.base, why: '' }
      return h
    } catch (e: any) {
      // one failed request is not an offline stack: ask /__laneshift/health again before saying so
      const up = await probe(true)
      st.value = { ...st.value, mode: up ? 'live' : 'simulated', status: 0, why: 'request failed: ' + (e?.message || e), base: stack.base }
      return null
    }
  }
  probe().then((ok) => { if (st.value.mode === 'probing') st.value = { ...st.value, mode: ok ? 'live' : 'simulated', why: ok ? 'stack online, no request yet' : 'stack offline', base: stack.base } })
  return { st, call, online: () => stack.online === true }
}

/**
 * Output produced by the real generator on the PHP lane. `body()` is watched (debounced) and re-sent; a `null` body sends a GET
 * once. `data` stays null while offline, where the widget shows its in-browser copy instead (`offline`).
 */
export function useServer<T = any>(path: () => string, body: () => unknown = () => null) {
  const { st, call } = useLive()
  const data = shallowRef<T | null>(null), error = ref(''), busy = ref(false)
  let timer: ReturnType<typeof setTimeout> | undefined, seq = 0
  async function load() {
    const mine = ++seq, b = body()
    busy.value = true
    const h = await call(path(), b == null ? {} : { method: 'POST', json: b })
    if (mine !== seq) return
    busy.value = false
    if (!h) { if (st.value.mode === 'live') error.value = 'the request did not get through; change something to retry'; return }
    if (h.ok && h.json) { data.value = h.json; error.value = '' }
    else error.value = h.status === 429 ? 'rate limited: try again in a minute' : h.json?.message || `HTTP ${h.status}`
  }
  onMounted(() => {
    load()
    watch(() => path() + JSON.stringify(body()), () => { clearTimeout(timer); timer = setTimeout(load, 400) })
  })
  onBeforeUnmount(() => clearTimeout(timer))
  return { st, data, error, busy, load, offline: computed(() => st.value.mode === 'simulated') }
}
