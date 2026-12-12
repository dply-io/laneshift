/* laneshift lane switch (ARCHITECTURE §29): one per-visitor switch for the whole site, plus a badge with the lane that
   actually answered this page. Loaded by header.js; pages without the shared header include it directly. */
(() => {
  if (window.laneshiftSwitch) return
  window.laneshiftSwitch = true
  // a lane sent us through /lane/boot to get a session: drop the loop guard from the address bar
  if (/[?&]booted=1(&|$)/.test(location.search)) history.replaceState(history.state, '', location.pathname + location.search.replace(/([?&])booted=1&?/, '$1').replace(/[?&]$/, '') + location.hash)

  const LABELS = { node: 'AdonisJS' } // lane name -> the runtime people know it by
  const label = (lane) => LABELS[lane] || lane
  const NAMES = { livewire: 'Livewire components are PHP objects; no lane can run them' }
  let state = null, answered = null, href = location.pathname + location.search

  // The page's own response headers are unreadable from script, so the proxy mirrors X-Laneshift-* into Server-Timing.
  // Client-side navigation (docs) and browsers without serverTiming re-ask for the URL and read the header itself.
  const fromNavigation = () => {
    const t = performance.getEntriesByType('navigation')[0]?.serverTiming || [], get = (n) => t.find((e) => e.name === n)?.description
    return get('lane') ? { lane: get('lane'), pin: get('pin'), failover: get('failover') } : null
  }
  const fromHeaders = () => fetch(location.href, { method: 'HEAD', cache: 'no-store' }).then((r) => r.headers.get('X-Laneshift-Lane')
    ? { lane: r.headers.get('X-Laneshift-Lane'), pin: r.headers.get('X-Laneshift-Pinned'), failover: r.headers.get('X-Laneshift-Failover') } : null)

  const style = document.createElement('style')
  style.textContent = `.lsw{display:inline-flex;align-items:center;gap:4px;flex:none;font:500 11px/1 var(--font-mono,ui-monospace,monospace)}
.lsw .ls-sel{width:auto!important}
.lsw select:not([data-ls]){-webkit-appearance:auto;appearance:auto;width:auto;height:26px;padding:0 2px;font:inherit;color:inherit;background:var(--card,Canvas);border:1px solid var(--edge,#8886);border-radius:2px}
.lsw .ls-sel{min-width:96px}
.lsw details{position:relative;margin:0;padding:0;border:0;background:none}.lsw summary::after{content:none!important}.lsw summary{margin:0;font:inherit;list-style:none;cursor:pointer;display:flex;align-items:center;gap:5px;height:26px;padding:0 7px;border:1px solid var(--c,#888);border-radius:999px;white-space:nowrap}
.lsw summary::-webkit-details-marker{display:none}.lsw summary::before{content:'';width:7px;height:7px;border-radius:50%;background:var(--c,#888)}
.lsw details>div{position:absolute;right:0;top:calc(100% + 6px);z-index:70;width:min(290px,80vw);margin:0;padding:10px;line-height:1.5;white-space:normal;text-transform:none;letter-spacing:0;color:var(--foreground,CanvasText);background:var(--card,Canvas);border:1px solid var(--edge,#8886);border-radius:4px;box-shadow:0 8px 30px #0005}
.lsw p{margin:0;font:inherit}.lsw details>div .lsw-pick{display:block;margin-bottom:8px}
.lsw-float{position:fixed;left:10px;bottom:10px;z-index:70;padding:5px;background:var(--card,Canvas);color:var(--foreground,CanvasText);border-radius:4px}.lsw-float details>div{right:auto;left:0;top:auto;bottom:calc(100% + 6px)}
@media(max-width:699px){.lsw summary span{display:none}.lsw summary{padding:0 6px}.lsw summary b{display:inline-block;max-width:4ch;overflow:hidden;text-overflow:ellipsis}}`

  const el = document.createElement('span')
  el.className = 'lsw'
  el.innerHTML = `<span class="lsw-pick"><select aria-label="Serve the whole site with" title="Serve the whole site with this lane (only for you)"></select></span>`
    + '<details><summary aria-live="polite"><b></b><span></span></summary><div><p></p></div></details>'
  const select = el.querySelector('select'), pick = el.firstElementChild, badge = el.querySelector('details')
  // phones: the header has no room for both, so the menu moves inside the badge's popover
  const phone = matchMedia('(max-width:699px)')
  const place = () => (phone.matches ? badge.lastElementChild.prepend(pick) : el.prepend(pick))
  phone.addEventListener('change', place)
  place()

  function why({ lane, pin, failover }) {
    if (pin) return `Pinned to ${lane}: ${NAMES[pin] || pin.replaceAll('`', '')}.`
    if (failover) return `The ${failover} lane failed, so the proxy retried this request on ${lane}.`
    if (lane !== state.lane) return `This URL has its own route to the ${lane} lane. Your choice (${state.lane}) applies to every URL without one.`
    return state.source === 'cookie' ? `Served by the lane you picked. Other visitors are not affected.` : `Served by the site's default lane.`
  }
  function paint() {
    select.value = state.lane
    select.disabled = !state.cookie
    badge.hidden = !answered && !phone.matches
    if (!answered) return
    badge.style.setProperty('--c', `var(--lane-${answered.lane},var(--${answered.lane},#888))`) // a lane with no colour is grey
    el.querySelector('b').textContent = label(answered.lane)
    el.querySelector('summary span').textContent = answered.pin ? 'pinned' : answered.failover ? 'failover' : 'answered'
    el.querySelector('p').textContent = `The ${label(answered.lane)} lane answered this page. ${why(answered)}`
    el.querySelector('summary').title = why(answered)
  }
  function mount() {
    const bar = document.querySelector('#lsh .lsh-in')
    el.classList.toggle('lsw-float', !bar)
    if (bar) bar.insertBefore(el, bar.querySelector('.lsh-gh'))
    else document.body.append(el)
    if (!style.isConnected) document.head.append(style)
    // the home page's route table: its last row follows the visitor's lane
    const row = document.querySelector('#rt tr[data-i=fallback]')
    if (row) { row.className = state.lane; const b = row.querySelector('.badge'); b.className = 'badge ' + state.lane; b.textContent = state.lane }
  }

  // also used by the docs' fallback widget: the one place that writes the visitor's choice ('' forgets it)
  const choose = (lane) => {
    document.cookie = `${state.cookie}=${lane}; Path=/; Max-Age=${lane ? 31536000 : 0}; SameSite=Lax`
    state.lane = lane || state.configured
    state.source = lane ? 'cookie' : 'config'
    // rust/go also pick the language the site and docs are written for (php/node/rails here are servers, not that choice)
    if (lane === 'rust' || lane === 'go') try { localStorage.setItem('ls-lane', lane) } catch {}
    paint()
  }
  select.addEventListener('change', () => {
    choose(select.value)
    const prefixed = location.pathname.match(new RegExp(`^/lane/(?:${state.lanes.join('|')})(/(?:shop|cart).*)$`)) // a lane-prefixed shop page would ignore the choice
    if (prefixed) location.href = prefixed[1] + location.search
    else location.reload()
  })

  // no proxy (a static host): there are no lanes to switch, so show nothing
  fetch('/__laneshift/fallback', { cache: 'no-store' }).then((r) => (r.ok ? r.json() : Promise.reject())).then(async (s) => {
    state = s
    select.append(...[s.origin, ...s.lanes.filter((l) => l !== s.origin)].map((l) => new Option(label(l), l))) // the proxy says which lanes exist
    window.laneshiftFallback = s.lane
    window.laneshiftLanes = [...select.options].map((o) => o.value) // the demo menu's pills
    window.laneshiftChoose = choose
    // optional lanes (rails needs Ruby): no pill for one this proxy does not have
    document.querySelectorAll('a.pill[data-lane]').forEach((a) => { a.hidden = a.dataset.lane !== s.origin && !s.lanes.includes(a.dataset.lane) })
    answered = fromNavigation() || await fromHeaders().catch(() => null)
    mount(); paint()
    // VitePress re-renders the header on hydration and swaps pages without a document load
    new MutationObserver(() => {
      if (!el.isConnected) mount()
      const now = location.pathname + location.search
      if (now === href) return
      href = now; badge.open = false
      fromHeaders().then((a) => { answered = a; paint() }).catch(() => {})
    }).observe(document.body, { childList: true, subtree: true })
    // the Compare panel times "php": say which PHP server that is, from its header
    const cmp = document.getElementById('cmp')
    if (cmp) fetch('/lane/php/ping', { cache: 'no-store', headers: { Accept: 'application/json' } }).then((r) => {
      const p = document.createElement('p'); p.className = 'mut php-server'
      p.textContent = `PHP measured on: ${r.headers.get('X-Laneshift-Php-Server') || 'unknown php server'}`; cmp.append(p)
    }).catch(() => {})
  }).catch(() => {})
})()
