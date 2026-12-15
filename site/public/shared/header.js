/* laneshift shared header. The markup is header.html, included by every app (works without JS). */
(() => {
  // custom dropdowns for every <select> (shared/select.js + select.css, imported by header.css); the docs use widgets/kit/Select.vue instead
  if (!window.__lsSelect && !document.querySelector('script[src$="select.js"]')) { window.__lsSelect = 1; const s = document.createElement('script'); s.src = new URL('select.js', document.currentScript?.src || location.origin + '/shared/header.js').href; document.head.append(s) }
  const nav = document.querySelector('#lsh .lsh-nav'); if (!nav) return
  const section = () => { const p = location.pathname
    if (p.startsWith('/docs')) return 'docs'
    if (p.startsWith('/shop') || p.startsWith('/cart')) return 'shop'
    if (/^\/(demo|lane|login)/.test(p)) return 'demo'
    return location.hash === '#features' ? 'features' : p === '/' || p.startsWith('/site') ? 'home' : '' }
  const mark = () => nav.querySelectorAll('a[data-s]').forEach(a => a.dataset.s === section() ? a.setAttribute('aria-current', 'page') : a.removeAttribute('aria-current'))
  mark(); addEventListener('hashchange', mark)
  // search: the docs and the marketing site have their own (they set data-lsh-search); everywhere else it opens the docs search
  const own = () => 'lshSearch' in document.documentElement.dataset, go = () => (location.href = '/docs/?search')
  document.addEventListener('click', e => { if (!own() && e.target.closest('#cmd')) go() })
  addEventListener('keydown', e => { if (!own() && (e.metaKey || e.ctrlKey) && e.key === 'k') { e.preventDefault(); go() } })
  // static pages (docs, site) ship the guest account links; PHP knows who is logged in
  const acct = document.querySelector('#lsh .lsh-acct')
  if (acct?.querySelector('[data-static]')) fetch('/shared/account').then(r => { if (!r.ok) throw 0; return r.text() }).then(h => (acct.innerHTML = h)).catch(() => {})
  // the Features and DEMO mega-menus + breadcrumb (demo-menu.js); without it both stay plain links
  if (nav.querySelector('a[data-s="demo"]')) { const s = document.createElement('script'); s.src = new URL('demo-menu.js', document.currentScript?.src || location.origin + '/shared/header.js').href; document.head.append(s) }
})()
