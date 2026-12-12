// Order page (all three lanes): poll the timeline until the worker has finished. Every row is a recorded event; nothing is simulated.
(function () {
  const root = document.getElementById('order');
  const prefix = (location.pathname.match(/^\/lane\/(php|rust|go|node|rails)\//) || [''])[0].replace(/\/$/, '');
  const el = (tag, cls, text) => { const n = document.createElement(tag); if (cls) n.className = cls; if (text != null) n.textContent = text; return n; };
  const link = (href, text) => { const a = el('a', '', text); a.href = href; return a; };
  const time = (ms) => new Date(ms).toLocaleTimeString([], { hour12: false }) + '.' + String(Math.floor(ms % 1000)).padStart(3, '0');

  const why = el('p', '', 'What you are looking at: your order went through the proxy to Laravel, which saved it and put a job on a queue shared by all three languages. A worker then took the job off the queue and finished it. The badge on each step says what ran it.');
  const note = el('p', 'mut'); note.setAttribute('role', 'status');
  const list = el('ol', 'timeline');
  const nav = el('p', 'row');
  nav.append(link('/demo/queue', 'see the raw queue'), ' · ', link(prefix + '/shop', 'back to the shop'));
  root.replaceChildren(why, list, note, nav);

  let tries = 0;
  async function poll() {
    let t;
    try {
      const r = await fetch(`/lane/php/orders/${root.dataset.id}/timeline`, { credentials: 'same-origin', headers: { Accept: 'application/json' } });
      if (r.status === 404) { note.textContent = 'This order is not in your session, so there is nothing to show.'; return; }
      if (!r.ok) throw new Error(r.status);
      t = await r.json();
    } catch (_) { note.textContent = 'Could not load the timeline; retrying…'; return again(); }
    list.replaceChildren(...t.steps.map((s) => {
      const li = el('li', 'card');
      li.append(el('span', `badge ${s.runtime}`, s.runtime), ' ', el('strong', '', s.title), el('br'),
        el('span', 'mut', time(s.at) + (s.ms == null ? '' : ` · took ${s.ms < 10 ? s.ms.toFixed(2) : Math.round(s.ms)} ms`)));
      for (const [k, v] of Object.entries(s.data || {})) li.append(el('br'), el('code', '', `${k}: ${typeof v === 'object' ? JSON.stringify(v) : v}`));
      return li;
    }));
    note.textContent = t.done ? 'Done.' : `Waiting for a ${t.lane} worker to take the job…`;
    if (!t.done) again();
  }
  // ~30 s of polling, then stop: a worker that has not answered by then is not running
  function again() { if (++tries < 60) setTimeout(poll, 500); else note.textContent = 'No worker has finished this job yet. Reload to check again.'; }
  poll();
})();
