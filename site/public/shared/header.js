/* laneshift shared header. The markup is header.html, included by every app (works without JS). */
(() => {
  const src = (f) => new URL(f, document.currentScript?.src || location.origin + '/shared/header.js').href
  const load = (url) => { const s = document.createElement('script'); s.src = url; document.head.append(s) }
  const lsw = src('lane-switch.js')
  // custom dropdowns for every <select> (shared/select.js + select.css, imported by header.css); the docs use widgets/kit/Select.vue instead
  if (!window.__lsSelect && !document.querySelector('script[src$="select.js"]')) { window.__lsSelect = 1; load(src('select.js')) }
  // Demo pages fill the account slot (Shop, Cart, log in). Only they get the lane switch and the "answered" badge.
  if (document.querySelector('#lsh .lsh-acct > *')) load(lsw)
  const p = location.pathname, section = p.startsWith('/docs') ? 'docs' : /^\/(demo|lane|login|shop|cart|checkout|order)/.test(p) ? 'demo' : ''
  document.querySelector(`#lsh .lsh-nav a[data-s="${section}"]`)?.setAttribute('aria-current', 'page')
})()
