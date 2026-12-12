// Calls a URL on the real origin and reports which lane answered. The lane is read from X-Laneshift-Lane, which the
// proxy sets from the route it actually forwarded to; never from the response body, which a lane writes about itself.
window.lane = async function (url, opts = {}) {
  const csrf = document.querySelector('meta[name=csrf-token]').content;
  const init = { method: 'GET', credentials: 'same-origin', ...opts, headers: { Accept: 'application/json', ...(opts.headers || {}) } };
  if (init.method !== 'GET' && init.method !== 'HEAD') {
    init.headers['X-CSRF-TOKEN'] = opts.csrf === false ? 'wrong-token' : csrf;
    if (opts.json !== undefined) { init.headers['Content-Type'] = 'application/json'; init.body = JSON.stringify(opts.json); }
  }
  const t = performance.now();
  let res, text, out;
  try { res = await fetch(url, init); text = await res.text(); }
  catch (e) { out = { ok: false, lane: 'unreachable', status: 0, ms: performance.now() - t, body: String(e), data: null }; lastCall(out, init.method, url); return out; }
  let data = null; try { data = JSON.parse(text); } catch (_) {}
  out = { ok: res.ok, status: res.status, lane: res.headers.get('X-Laneshift-Lane') || 'unknown', ms: performance.now() - t, body: text, data, headers: Object.fromEntries(res.headers) };
  lastCall(out, init.method, url);
  return out;
};
window.badge = (lane) => `<span class="badge ${esc(lane)}">answered by ${esc(lane)}</span>`;
window.show = function (el, r, extra = '') {
  if (typeof el === 'string') el = document.querySelector(el);
  let pretty = r.body; try { pretty = JSON.stringify(JSON.parse(r.body), null, 2); } catch (_) {}
  el.innerHTML = `<div class="who">${badge(r.lane)} <span class="badge ${r.ok ? 'ok' : 'bad'}">HTTP ${r.status}</span> <span class="ms">${r.ms.toFixed(1)} ms</span><span class="mut">round trip</span> ${extra}</div><pre data-hl></pre>`;
  el.querySelector('pre').textContent = pretty.length > 6000 ? pretty.slice(0, 6000) + '\n…' : pretty;
};
window.esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));

// status bar: the most recent lane call, live
function lastCall(r, method, url) {
  const el = document.getElementById('sb-last'); if (!el) return;
  el.innerHTML = `<span class="mut">last call</span> <span class="badge ${esc(r.lane)}">${esc(r.lane)}</span> <b>${esc(method)} ${esc(String(url).split('?')[0])}</b> <span class="ms">${r.ms.toFixed(1)} ms</span>`;
}

// status bar: which lane really answered this page. Navigation responses expose no headers to script, so ask the
// same URL again with HEAD and read X-Laneshift-Lane from that answer (the proxy routes it exactly as it routed the page).
(function () {
  const b = document.getElementById('sb-lane'); if (!b) return;
  fetch(location.pathname + location.search, { method: 'HEAD', credentials: 'same-origin' }).then((r) => {
    const l = r.headers.get('X-Laneshift-Lane') || 'unknown';
    b.textContent = l; b.className = 'badge ' + l; b.title = 'X-Laneshift-Lane: ' + l + ' (HEAD ' + location.pathname + ')';
  }).catch(() => { b.className = 'badge'; b.textContent = 'unknown'; });
})();

// status bar: how this page itself was delivered (Navigation Timing)
addEventListener('load', () => setTimeout(() => {
  const n = performance.getEntriesByType('navigation')[0]; if (!n) return;
  const f = (v) => v.toFixed(0) + ' ms';
  document.getElementById('sb-ttfb').textContent = f(n.responseStart - n.requestStart);
  document.getElementById('sb-load').textContent = f(n.loadEventStart > 0 ? n.loadEventStart : performance.now());
}, 0));

// theme toggle (dark by default, follows the OS until you pick)
function toggleTheme() {
  const cur = document.documentElement.dataset.theme || (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark');
  const next = cur === 'dark' ? 'light' : 'dark';
  document.documentElement.dataset.theme = next;
  try { localStorage.setItem('vitepress-theme-appearance', next); } catch (_) {}
}
document.getElementById('theme').onclick = toggleTheme;
addEventListener('keydown', (e) => {
  if (e.key !== 't' || e.metaKey || e.ctrlKey || e.altKey || /^(INPUT|SELECT|TEXTAREA)$/.test(document.activeElement.tagName)) return;
  toggleTheme();
});

// scroll reveals: only what starts below the fold is hidden, so nothing already painted blinks out and back
const io = new IntersectionObserver((es) => es.forEach((e) => { if (e.isIntersecting) { e.target.classList.remove('pre'); io.unobserve(e.target); } }), { threshold: .1 });
// a reload, back/forward or #anchor lands mid-page after this runs: hide nothing then
if (!location.hash && performance.getEntriesByType('navigation')[0]?.type === 'navigate') document.querySelectorAll('.rv').forEach((el) => { if (el.getBoundingClientRect().top > innerHeight) { el.classList.add('pre'); io.observe(el); } });

// ---- render-lane switcher: timing history and the Compare panel (switchable pages only; see demo/render-pages.md) ----
(function () {
  const hist = document.getElementById('sb-hist'), btn = document.getElementById('cmp-btn'), panel = document.getElementById('cmp');
  if (!hist || !btn || !panel) return;
  let LANES = ['php', 'rust', 'go']; const KEY = 'ls-timings', here = document.getElementById('sb-lane').textContent.trim();
  const load = () => { try { return JSON.parse(localStorage.getItem(KEY)) || {}; } catch (_) { return {}; } };
  const renderMs = (h) => { const m = /render;dur=([\d.]+)/.exec(h || ''); return m ? +m[1] : null; };
  const fmt = (v) => v == null ? '–' : v < 10 ? v.toFixed(1) : v.toFixed(0);
  function paint() {
    const all = load();
    hist.innerHTML = LANES.map((l) => `<span class="badge ${l}">${l}</span> <span title="last ${(all[l] || []).length} loads of this page with ${l}: first byte ms (server render ms)">${(all[l] || []).map((e) => `${fmt(e.t)}<i class="mut">(${fmt(e.r)})</i>`).join(' ') || '<span class="mut">–</span>'}</span>`).join(' ');
  }
  addEventListener('load', () => setTimeout(() => {
    const n = performance.getEntriesByType('navigation')[0]; if (!n || !LANES.includes(here)) return paint();
    const st = (n.serverTiming || []).find((s) => s.name === 'render');
    const all = load(); (all[here] = all[here] || []).push({ t: n.responseStart - n.requestStart, r: st ? st.duration : null });
    all[here] = all[here].slice(-5);
    try { localStorage.setItem(KEY, JSON.stringify(all)); } catch (_) {}
    paint();
  }, 0));
  paint();
  // lanes the server markup does not name (e.g. node): the proxy says which exist, so add their pill and timings here
  fetch('/__laneshift/fallback', { cache: 'no-store' }).then((r) => r.json()).then(({ lanes }) => {
    for (const l of lanes.filter((x) => !LANES.includes(x))) {
      LANES.push(l);
      const pill = Object.assign(document.createElement('a'), { className: `pill ${l}`, href: `/lane/${l}${panel.dataset.path}`, textContent: l });
      pill.dataset.lane = l;
      if (l === here) pill.setAttribute('aria-current', 'true');
      document.querySelector('.statusbar .pills')?.append(pill);
    }
    paint();
  }).catch(() => {});

  const pct = (xs, p) => { const s = [...xs].sort((a, b) => a - b); return s.length ? s[Math.min(s.length - 1, Math.ceil(p / 100 * s.length) - 1)] : null; };
  btn.onclick = async () => {
    if (!panel.hidden && !btn.disabled && panel.dataset.ran) { panel.hidden = true; btn.setAttribute('aria-expanded', 'false'); return; }
    panel.hidden = false; btn.setAttribute('aria-expanded', 'true'); btn.disabled = true;
    const body = document.getElementById('cmp-body'), N = 20, WARM = 3, res = Object.fromEntries(LANES.map((l) => [l, { t: [], r: [], err: 0 }]));
    for (let i = 0; i < WARM + N; i++) {
      body.innerHTML = `<span class="mut">${i < WARM ? 'warm-up' : 'measuring'} ${i < WARM ? i + 1 : i - WARM + 1}/${i < WARM ? WARM : N}…</span>`;
      for (const l of LANES) {
        const t0 = performance.now();
        try {
          const r = await fetch(`/lane/${l}${panel.dataset.path}`, { cache: 'no-store', credentials: 'same-origin', headers: { Accept: 'text/html' } });
          const t = performance.now() - t0; await r.text();
          if (!r.ok) { if (i >= WARM) res[l].err++; continue; }
          if (i >= WARM) { res[l].t.push(t); const m = renderMs(r.headers.get('Server-Timing')); if (m != null) res[l].r.push(m); }
        } catch (_) { if (i >= WARM) res[l].err++; }
      }
    }
    const max = Math.max(1, ...LANES.map((l) => pct(res[l].t, 95) || 0));
    body.innerHTML = LANES.map((l) => {
      const p50 = pct(res[l].t, 50), p95 = pct(res[l].t, 95);
      if (p50 == null) return `<div class="cmp-row"><span class="badge ${l}">${l}</span><span class="err">no successful responses</span></div>`;
      return `<div class="cmp-row"><span class="badge ${l}">${l}</span><div class="bars" role="img" aria-label="${l}: ttfb p50 ${fmt(p50)} ms, p95 ${fmt(p95)} ms">
        <div class="bar ${l}" style="width:${(p50 / max * 100).toFixed(1)}%"><b>p50 ${fmt(p50)} ms</b></div>
        <div class="bar ${l} hi" style="width:${(p95 / max * 100).toFixed(1)}%"><b>p95 ${fmt(p95)} ms</b></div></div>
        <span class="mut">server render p50 ${fmt(pct(res[l].r, 50))} ms${res[l].err ? ` · ${res[l].err} failed` : ''}</span></div>`;
    }).join('') + `<p class="mut cmp-note">ttfb in this browser, ${N} requests per lane after ${WARM} warm-up, round-robin. dev machine, includes proxy hop; nothing cached.</p>`;
    panel.dataset.ran = '1'; btn.disabled = false;
  };
})();

// the "?" button explains every number in the status bar
(function () {
  const b = document.getElementById('sb-help'), p = document.getElementById('sb-explain'); if (!b || !p) return;
  b.onclick = () => { const open = p.hidden; p.hidden = !open; b.setAttribute('aria-expanded', open); };
})();

// Add to cart without leaving the page: bump the header's Cart (n) link and toast, so the change is noticed (all three lanes load this).
document.addEventListener('submit', async (e) => {
  const f = e.target;
  if (!(f instanceof HTMLFormElement) || !/\/cart\/add$/.test(f.getAttribute('action') || '')) return;
  const link = document.querySelector('.lsh-tools a.logout[href$="/cart"]');
  if (!link || !window.fetch) return;
  e.preventDefault();
  try {
    const r = await fetch(f.action, { method: 'POST', body: new URLSearchParams(new FormData(f)), credentials: 'same-origin', headers: { 'X-Requested-With': 'XMLHttpRequest' } });
    if (!r.ok) throw new Error(r.status);
  } catch (_) { f.submit(); return; }
  const n = (parseInt((link.textContent.match(/\((\d+)\)/) || [])[1], 10) || 0) + 1;
  link.textContent = `Cart (${n})`;
  link.classList.remove('cart-bump'); void link.offsetWidth; link.classList.add('cart-bump');
  const name = f.closest('article,li,.card,div')?.querySelector('h2,h3,a')?.textContent?.trim();
  let t = document.getElementById('cart-toast');
  if (!t) { t = document.createElement('div'); t.id = 'cart-toast'; t.setAttribute('role', 'status'); document.body.appendChild(t); }
  t.innerHTML = `<b>Added to cart</b>${name ? ' · ' + name.replace(/</g, '&lt;') : ''} <a href="${link.getAttribute('href')}">View cart (${n})</a>`;
  t.classList.add('show'); clearTimeout(t._h); t._h = setTimeout(() => t.classList.remove('show'), 3500);
});

// One order per click: a second submit of the checkout form would replace the order page with an error.
document.addEventListener('submit', (e) => {
  if (e.target.getAttribute('action') !== '/checkout') return;
  if (e.target.dataset.sent) e.preventDefault();
  e.target.dataset.sent = '1';
});
