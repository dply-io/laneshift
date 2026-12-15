// Order page (all three lanes): poll the timeline until the worker has finished. Every row is a recorded event; nothing is simulated.
(function () {
  const root = document.getElementById('order');
  const prefix = (location.pathname.match(/^\/lane\/(php|rust|go)\//) || [''])[0].replace(/\/$/, '');
  const el = (tag, cls, text) => { const n = document.createElement(tag); if (cls) n.className = cls; if (text != null) n.textContent = text; return n; };
  const link = (href, text) => { const a = el('a', '', text); a.href = href; return a; };
  const time = (ms) => new Date(ms).toLocaleTimeString([], { hour12: false }) + '.' + String(Math.floor(ms % 1000)).padStart(3, '0');

  const why = el('p', '', 'What you are looking at: your order went through the proxy to Laravel, which saved it and queued a job for Rust. Rust packed it and queued a receipt job for Go. Go sent the receipt and queued the last job back to PHP. The badge on each step says what ran it.');
  const head = el('h2'); head.setAttribute('aria-live', 'polite');
  const note = el('p', 'mut'); note.setAttribute('role', 'status');
  const list = el('ol', 'timeline');
  const nav = el('p', 'row');
  nav.append(link('/demo/queue', 'see the raw queue'), ' · ', link(prefix + '/shop', 'back to the shop'));
  root.replaceChildren(why, head, list, note, nav);

  // The sentence is built from the steps that really ran: a step that is missing is "waiting", a failed one says so.
  const PIPE = [['saved', 'PHP', 'saved your order', 'save your order'], ['packed', 'Rust', 'packed it', 'pack it'],
    ['receipt', 'Go', 'sent the receipt', 'send the receipt'], ['completed', 'PHP', 'completed it', 'complete it']];
  function headline(steps) {
    const by = Object.fromEntries(steps.filter((s) => s.key).map((s) => [s.key, s]));
    const out = [];
    for (const [key, who, did, verb] of PIPE) {
      const s = by[key];
      if (s && s.status === 'failed') { out.push(`${who} failed to ${verb}`); break; }
      if (!s) { out.push(`waiting for ${who} to ${verb}`); break; }
      out.push(`${who} ${did}`);
    }
    return out.join(', ');
  }

  let tries = 0;
  async function poll() {
    let t;
    try {
      const r = await fetch(`/lane/php/orders/${root.dataset.id}/timeline`, { credentials: 'same-origin', headers: { Accept: 'application/json' } });
      if (r.status === 404) { note.textContent = 'This order is not in your session, so there is nothing to show.'; return; }
      if (!r.ok) throw new Error(r.status);
      t = await r.json();
    } catch (_) { note.textContent = 'Could not load the timeline; retrying…'; return again(); }
    head.textContent = headline(t.steps);
    list.replaceChildren(...t.steps.map((s) => {
      const li = el('li', 'card');
      li.append(el('span', `badge ${s.runtime}`, s.runtime), ' ', ...(s.status === 'failed' ? [el('span', 'badge bad', 'failed'), ' '] : []), el('strong', '', s.title), el('br'),
        el('span', 'mut', time(s.at) + (s.ms == null ? '' : ` · took ${s.ms < 10 ? s.ms.toFixed(2) : Math.round(s.ms)} ms`)));
      for (const [k, v] of Object.entries(s.data || {})) li.append(el('br'), el('code', '', `${k}: ${typeof v === 'object' ? JSON.stringify(v) : v}`));
      return li;
    }));
    const failed = t.steps.some((s) => s.status === 'failed');
    note.textContent = failed ? 'A step failed, so the pipeline stopped. The worker log has the reason.' : t.done ? 'Done: PHP, Rust and Go each ran a step.' : 'Waiting for the next worker…';
    if (!t.done) again();
  }
  // ~30 s of polling, then stop: a worker that has not answered by then is not running
  function again() { if (++tries < 60) setTimeout(poll, 500); else note.textContent = 'No worker has finished this job yet. Reload to check again.'; }
  poll();
})();
