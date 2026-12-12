/* laneshift select enhancer: upgrades every <select> in place. The real select stays (hidden) as the source of truth:
   change/input events fire on it, forms submit it, sel.value = x (or selectedIndex) updates the button, new selects are picked up. */
(() => {
  const LANES = ['php', 'rust', 'go', 'node', 'rails']
  const mk = (tag, cls, attrs) => Object.assign(document.createElement(tag), { className: cls }, attrs)
  const vd = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')
  const sd = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'selectedIndex')
  let uid = 0, current = null

  function enhance(sel) {
    if (sel.dataset.ls || sel.multiple || sel.size > 1) return
    const native = sel.getBoundingClientRect() // measure before data-ls drops the pre-upgrade styles, and keep that box: no reflow
    sel.dataset.ls = '1'
    const wrap = mk('span', 'ls-sel'), id = 'ls' + ++uid
    sel.before(wrap); wrap.append(sel); sel.tabIndex = -1; sel.setAttribute('aria-hidden', 'true')
    const btn = mk('button', 'ls-btn', { type: 'button', id: id + '-b' }), txt = mk('span', 'ls-txt')
    btn.append(txt); wrap.append(btn)
    if (native.width) { wrap.style.width = native.width + 'px'; btn.style.height = btn.style.minHeight = native.height + 'px' }
    btn.setAttribute('role', 'combobox'); btn.setAttribute('aria-haspopup', 'listbox'); btn.setAttribute('aria-expanded', 'false'); btn.setAttribute('aria-controls', id)
    const name = () => sel.getAttribute('aria-label') || [...(sel.labels || [])].map(l => { const c = l.cloneNode(true); c.querySelectorAll('.ls-sel').forEach(n => n.remove()); return c.textContent.trim() }).join(' ')
    let pop = null, act = -1, typed = '', typedAt = 0
    const opts = () => [...sel.options]
    const lane = o => LANES.includes(o?.value) ? o.value : LANES.includes(o?.textContent.trim()) ? o.textContent.trim() : null
    const sync = () => {
      const o = sel.options[sel.selectedIndex], l = lane(o)
      txt.textContent = o ? o.textContent : ''; l ? txt.dataset.lane = l : delete txt.dataset.lane
      btn.disabled = sel.disabled; btn.setAttribute('aria-label', [name(), o ? o.textContent : ''].filter(Boolean).join(': '))
      if (pop) paint()
    }
    const paint = () => {
      pop.replaceChildren(...opts().map((o, i) => {
        const li = mk('li', 'ls-opt' + (i === act ? ' act' : ''), { id: id + '-' + i }), l = lane(o)
        li.setAttribute('role', 'option'); li.setAttribute('aria-selected', String(i === sel.selectedIndex)); if (o.disabled) li.setAttribute('aria-disabled', 'true'); if (l) li.dataset.lane = l
        li.append(mk('span', '', { textContent: o.textContent })); li.dataset.i = i; return li
      }))
      btn.setAttribute('aria-activedescendant', act >= 0 ? id + '-' + act : '')
      pop.children[act]?.scrollIntoView({ block: 'nearest' })
    }
    const place = () => {
      const r = btn.getBoundingClientRect(), below = innerHeight - r.bottom - 8, above = r.top - 8
      pop.style.minWidth = r.width + 'px'; pop.style.maxHeight = ''
      const up = Math.min(pop.scrollHeight + 2, 280) > below && above > below
      pop.classList.toggle('up', up); pop.style.maxHeight = Math.min(280, up ? above : below) + 'px'
      pop.style.left = Math.max(8, Math.min(r.left, innerWidth - pop.offsetWidth - 8)) + 'px'
      pop.style.top = up ? 'auto' : r.bottom + 4 + 'px'; pop.style.bottom = up ? innerHeight - r.top + 4 + 'px' : 'auto'
    }
    const move = (to, dir) => { const n = opts().length; for (let k = 0; k < n; k++) { const i = (((to + k * dir) % n) + n) % n; if (!sel.options[i].disabled) { act = i; break } } paint() }
    const pick = i => { const o = sel.options[i]; if (!o || o.disabled) return; const ch = i !== sel.selectedIndex; sd.set.call(sel, i); sync(); hide(); btn.focus(); if (ch) for (const t of ['input', 'change']) sel.dispatchEvent(new Event(t, { bubbles: true })) }
    const onDoc = e => { if (!wrap.contains(e.target) && !pop?.contains(e.target)) hide() }
    const onScroll = e => { if (pop && !pop.contains(e.target)) place() }
    const hide = () => { if (!pop) return; pop.remove(); pop = null; current = null; btn.setAttribute('aria-expanded', 'false'); btn.removeAttribute('aria-activedescendant'); document.removeEventListener('pointerdown', onDoc, true); removeEventListener('resize', place); removeEventListener('scroll', onScroll, true) }
    const show = () => {
      if (pop || btn.disabled) return
      current?.(); pop = mk('ul', 'ls-pop', { id }); pop.setAttribute('role', 'listbox'); pop.setAttribute('aria-labelledby', btn.id)
      act = Math.max(0, sel.selectedIndex); document.body.append(pop); paint(); place(); current = hide
      btn.setAttribute('aria-expanded', 'true')
      document.addEventListener('pointerdown', onDoc, true); addEventListener('resize', place); addEventListener('scroll', onScroll, true)
      pop.addEventListener('click', e => { const li = e.target.closest('.ls-opt'); if (li) { e.preventDefault(); pick(+li.dataset.i) } })
      pop.addEventListener('pointermove', e => { const li = e.target.closest('.ls-opt'); if (li && +li.dataset.i !== act && !li.matches('[aria-disabled]')) { act = +li.dataset.i; paint() } })
    }
    const typeahead = e => {
      if (e.key.length !== 1 || e.ctrlKey || e.metaKey || e.altKey) return
      const now = Date.now(); typed = (now - typedAt > 700 ? '' : typed) + e.key.toLowerCase(); typedAt = now
      const os = opts(), from = pop ? act : sel.selectedIndex, hit = os.map((_, i) => (from + (typed.length > 1 ? 0 : 1) + i) % os.length).find(i => !os[i].disabled && os[i].textContent.trim().toLowerCase().startsWith(typed))
      if (hit != null) pop ? (act = hit, paint()) : pick(hit)
    }
    btn.addEventListener('click', () => pop ? hide() : show())
    btn.addEventListener('keydown', e => {
      const k = e.key, n = opts().length
      if (k === 'Tab') return hide()
      if (k === 'Escape') { if (pop) { e.preventDefault(); e.stopPropagation(); hide() } return }
      if (['ArrowDown', 'ArrowUp', 'Home', 'End', 'Enter', ' '].includes(k)) e.preventDefault()
      if (!pop) { if (k === 'ArrowDown' || k === 'ArrowUp' || k === 'Enter' || k === ' ') show(); else if (k === 'Home' || k === 'End') pick(k === 'Home' ? 0 : n - 1); else typeahead(e); return }
      if (k === 'ArrowDown') move(act + 1, 1); else if (k === 'ArrowUp') move(act - 1, -1)
      else if (k === 'Home') move(0, 1); else if (k === 'End') move(n - 1, -1)
      else if (k === 'Enter' || k === ' ') pick(act); else typeahead(e)
    })
    // programmatic sel.value = x / selectedIndex = n update the button
    Object.defineProperty(sel, 'value', { configurable: true, get() { return vd.get.call(this) }, set(v) { vd.set.call(this, v); sync() } })
    Object.defineProperty(sel, 'selectedIndex', { configurable: true, get() { return sd.get.call(this) }, set(v) { sd.set.call(this, v); sync() } })
    new MutationObserver(sync).observe(sel, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ['disabled', 'selected', 'aria-label'] })
    sel.addEventListener('change', sync); sel.addEventListener('focus', () => btn.focus()); sel.form?.addEventListener('reset', () => setTimeout(sync))
    sync()
  }

  const scan = root => (root.matches?.('select') ? [root] : []).concat([...(root.querySelectorAll?.('select') || [])]).forEach(enhance)
  const init = () => { scan(document); new MutationObserver(ms => ms.forEach(m => m.addedNodes.forEach(n => n.nodeType === 1 && scan(n)))).observe(document.documentElement, { childList: true, subtree: true }) }
  document.readyState === 'loading' ? document.addEventListener('DOMContentLoaded', init) : init()
})()
