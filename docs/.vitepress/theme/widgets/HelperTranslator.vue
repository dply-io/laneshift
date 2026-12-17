<script setup lang="ts">
// Snippets use the real names from crates/laneshift/src and go/ (session.rs, cache.rs, queue.rs, ratelimit.rs, sanctum.rs ...).
import { computed, onMounted, ref, watch } from 'vue'
import { useLive } from './kit/live'
import { lh } from './kit/csrf'
import { copy } from './kit/util'

const TASKS: Record<string, { label: string; hint: string; php: string; rust: string; go: string }> = {
  session: { label: 'session user id', hint: 'Read the logged-in user from the shared Laravel session',
    php: `$id = auth()->id();   // or $request->user()?->id`,
    rust: `let session = Session::load(&ls, req.headers()).await?;\nlet user_id: Option<String> = session.user_id;   // None = guest`,
    go: `s, err := sessions.Load(r)\nif err != nil || !s.Authenticated() { http.Error(w, "unauthorized", 401); return }\nid, _ := s.UserIDInt()` },
  csrf: { label: 'csrf check', hint: 'X-CSRF-TOKEN / X-XSRF-TOKEN / _token against session _token',
    php: `// VerifyCsrfToken middleware does this for web routes.\nabort_unless(hash_equals(session()->token(), (string) $request->header('X-CSRF-TOKEN')), 419);`,
    rust: `let session = Session::load(&ls, req.headers()).await?;\nif !verify_csrf(&ls, req.headers(), form_token, &session) {\n    return (StatusCode::from_u16(419)?, "CSRF token mismatch.").into_response();\n}`,
    go: `s, _ := sessions.Load(r)\nif !sessions.VerifyCSRF(r, s) {\n    http.Error(w, "CSRF token mismatch.", 419)\n    return\n}` },
  cache: { label: 'cache remember', hint: 'Same key + PHP-serialized value, shared hit with Laravel',
    php: `$stats = Cache::remember('stats', 60, fn () => computeStats());`,
    rust: `let cache = ls.cache()?;\nlet stats = cache.remember("stats", Duration::from_secs(60), || async { Ok(compute_stats().await) }).await?;`,
    go: `stats, err := cache.Remember(ctx, "stats", time.Minute, func() (any, error) {\n    return computeStats(), nil\n})` },
  lock: { label: 'lock', hint: 'SET NX PX with an owner token, compare-and-delete release',
    php: `Cache::lock('report', 10)->get(function () {\n    buildReport();\n});`,
    rust: `if let Some(guard) = Lock::acquire(&cache, "report", Duration::from_secs(10)).await? {\n    build_report().await;\n    guard.release().await?;   // compare-and-delete\n}`,
    go: `acquired, err := cache.WithLock(ctx, "report", 10*time.Second, func() error {\n    return buildReport()\n})\n// acquired == false: someone else holds it` },
  queue: { label: 'queue push', hint: 'Laravel Redis queue payload; delayed jobs go to the :delayed zset',
    php: `SendInvoice::dispatch($id)->onQueue('default')->delay(now()->addSeconds(30));`,
    rust: `let uuid = ls.queue()?\n    .push("default", "SendInvoice", "send_invoice", &json!({ "id": 42 }), Some(Duration::from_secs(30)))\n    .await?;`,
    go: `uuid, err := queue.Push(ctx, "default", "SendInvoice", "send_invoice",\n    map[string]any{"id": 42}, 30*time.Second)` },
  rate: { label: 'rate limit', hint: 'Same counter and :timer keys as Illuminate RateLimiter',
    php: `if (RateLimiter::tooManyAttempts($key, 60)) {\n    abort(429);\n}\nRateLimiter::hit($key, 60);`,
    rust: `let t = ls.rate_limiter()?.throttle(&key, 60, Duration::from_secs(60)).await?;\nif !t.allowed {\n    // 429, Retry-After: t.retry_after\n}`,
    go: `if blocked, _ := limiter.TooManyAttempts(ctx, key, 60); blocked {\n    http.Error(w, "Too Many Requests", 429)\n    return\n}\nlimiter.Hit(ctx, key, time.Minute)` },
  sanctum: { label: 'sanctum token', hint: 'Authorization: Bearer <id>|<secret> against personal_access_tokens',
    php: `$token = $request->user()->currentAccessToken();\nabort_unless($token->can('orders:read'), 403);`,
    rust: `match ls.authenticate(req.method(), req.headers()).await? {\n    Auth::Token(t) if t.can("orders:read") => { /* ok */ }\n    Auth::Guest => { /* 401 */ }\n    _ => { /* 403 */ }\n}`,
    go: `tok, err := sanctum.Authenticate(r)\nif err != nil || tok == nil { http.Error(w, "Unauthenticated.", 401); return }\nif !tok.Can("orders:read") { http.Error(w, "Invalid ability provided.", 403); return }` },
}
const ids = Object.keys(TASKS)
const task = ref('session'), view = ref<'tabs' | 'side'>('side'), tab = ref('rust')
const cur = computed(() => TASKS[task.value])
const tabs = computed(() => (['php', 'rust', 'go'] as const).map((l) => ({ id: l, label: l, lane: l, code: cur.value[l] })))
const all = computed(() => `// ${cur.value.label}\n\n// php\n${cur.value.php}\n\n// rust\n${cur.value.rust}\n\n// go\n${cur.value.go}\n`)
const copied = ref('')
async function copyAll() { copied.value = (await copy(all.value)) ? 'copied' : 'press ⌘C'; setTimeout(() => (copied.value = ''), 1600) }
// Live: the same task on all three lanes of the running stack (the demo's /lane/{php,rust,go}/... endpoints, one shared Redis and session).
type Lane = 'php' | 'rust' | 'go'
type Out = { lane: Lane; status: number; ms: number; text: string }
const { st, call } = useLive()
const out = ref<Out[]>([]), busy = ref(false)
const LIVE: Record<string, (l: Lane) => Parameters<typeof call>> = {
  session: (l) => [`/lane/${l}/session`],
  csrf: (l) => [`/lane/${l}/csrf`, { method: 'POST' }],
  cache: (l) => [`/lane/${l}/cache/remember`],
  lock: (l) => [`/lane/${l}/lock`, { json: { hold_ms: 100 } }],
  queue: (l) => [`/lane/${l}/queue`, { json: { target: l, note: 'docs widget' } }],
  rate: (l) => [{ php: '/lane/php/widgets/limited', rust: '/lane/rust/limited', go: '/lane/go/rate-limit' }[l]],
  sanctum: (l) => [`/lane/${l}/${l === 'go' ? 'me' : 'protected'}`],
}
const ran = ref(false), touched = ref(false), needLogin = ref(false) // the sanctum task mints only for a signed-in visitor
async function run() {
  const id = task.value
  busy.value = true; out.value = []; ran.value = false; needLogin.value = false
  let bearer: Record<string, string> = {}
  if (id === 'sanctum') {
    const m = await call('/lane/php/widgets/sanctum/mint', { json: { abilities: ['read'] }, headers: await lh('php') })
    needLogin.value = m?.status === 401
    if (m?.json?.token) bearer = { Authorization: 'Bearer ' + m.json.token }
  }
  const csrfAll = id === 'csrf' || id === 'lock' || id === 'queue' ? await lh('php') : {} // one shared session: the same token is valid in every lane
  for (const lane of ['php', 'rust', 'go'] as const) {
    const [path, init = {}] = LIVE[id](lane)
    const h = await call(path, { ...init, headers: { ...csrfAll, ...bearer } })
    if (!h || task.value !== id) break
    out.value = [...out.value, { lane, status: h.status, ms: h.ms, text: h.text.trim().slice(0, 400) }]
  }
  busy.value = false; ran.value = task.value === id
}
// read-only or idempotent tasks show real output as soon as they are picked; queue, lock, rate and sanctum write, so they wait for a click
const AUTO = ['session', 'csrf', 'cache']
const auto = () => AUTO.includes(task.value) && run()
watch(task, () => { touched.value = true; out.value = []; ran.value = false; auto() })
onMounted(auto)
const tip = computed(() => {
  if (!touched.value) return ''
  const L = { php: 'PHP', rust: 'Rust', go: 'Go' }
  if (ran.value) {
    if (needLogin.value) return 'Sign in to the demo (/login, demo@example.com / password) and run again: without it no token is minted, so every lane refuses the request.'
    if (!out.value.length) return st.value.mode === 'simulated' ? 'Nothing ran: the demo stack is offline, so only the code above is shown.' : `The request failed: ${st.value.why || 'no lane answered'}.`
    const r = out.value.map((o) => `${L[o.lane]} ${o.status}`).join(', ')
    const same = new Set(out.value.map((o) => o.status)).size === 1
    return `Ran “${cur.value.label}” on ${out.value.length === 3 ? 'all three lanes' : 'only ' + out.value.length + ' of 3 lanes'}: ${r}. ` + (out.value.length === 3 ? (same ? 'Every lane gave the same status.' : 'The statuses differ between lanes.') : 'The rest did not answer.')
  }
  return `Showing “${cur.value.label}” in PHP, Rust and Go: ${cur.value.hint}.`
})
const reset = () => {
  out.value = []; ran.value = false; touched.value = false;  task.value = 'session'; view.value = 'side'; tab.value = 'rust' }
function key(e: KeyboardEvent) { const d = e.key === 'ArrowDown' || e.key === 'ArrowRight' ? 1 : e.key === 'ArrowUp' || e.key === 'ArrowLeft' ? -1 : 0; if (d) { task.value = ids[(ids.indexOf(task.value) + d + ids.length) % ids.length]; e.preventDefault() } }
</script>

<template>
  <WidgetFrame title="Same task in PHP, Rust and Go" goal="Pick a task to see how each language does it. Press “run on all three lanes” to send a real request to each and compare the answers."  :live="st" :announce="`${cur.label}: ${cur.hint}`" @reset="reset">
    <div class="wg-presets" role="group" aria-label="Task" @keydown="key">
      <span class="wg-label">task</span>
      <button v-for="(t, id) in TASKS" :key="id" type="button" class="wg-btn sm" :aria-pressed="task === id" :title="t.hint" @click="task = id as string">{{ t.label }}</button>
    </div>
    <p class="wg-hint" style="margin:0">{{ cur.hint }}</p>
    <Takeaway :text="tip" />
    <div class="wg-row">
      <button type="button" class="wg-btn sm" :aria-pressed="view === 'side'" @click="view = 'side'">side by side</button>
      <button type="button" class="wg-btn sm" :aria-pressed="view === 'tabs'" @click="view = 'tabs'">tabs</button>
    </div>
    <div v-if="view === 'side'" class="wg-lanes">
      <div v-for="l in (['php', 'rust', 'go'] as const)" :key="l" :data-lane="l" style="min-width:0">
        <LanePill :lane="l" />
        <CodeOut :code="cur[l]" :file="l" />
      </div>
    </div>
    <CodeOut v-else v-model="tab" :tabs="tabs" />
    <div class="wg-row">
      <button type="button" class="wg-btn primary" :disabled="busy" @click="touched = true; run()">{{ busy ? 'running…' : 'run on all three lanes' }}</button>
      <button type="button" class="wg-btn" @click="copyAll">{{ copied || 'copy all three' }}</button>
      <span class="wg-hint">the demo's endpoint for this task in each lane, not the snippet verbatim</span>
    </div>
    <ul v-if="out.length" class="wg-log" style="list-style:none;margin:0;padding:6px 10px">
      <li v-for="o in out" :key="o.lane" style="overflow-wrap:anywhere"><LanePill :lane="o.lane" /> <b :class="o.status < 400 ? 'wg-ok' : 'wg-bad'">{{ o.status }}</b> <span class="wg-dim">{{ o.ms }}ms</span> <code>{{ o.text }}</code></li>
    </ul>
  </WidgetFrame>
</template>

<style>
/* .vp-doc resets pre padding inside .wg; restore it for code panels */
.vp-doc .wg .wg-code pre { padding: 10px 12px; }
</style>
