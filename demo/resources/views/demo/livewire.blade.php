@extends('layout')
@section('title','Livewire coexistence')
@section('content')
<h1>Livewire calls → pinned to PHP</h1>
<p class="lead">Lanes cannot run Livewire components, so the proxy pins Livewire traffic to PHP. Everything <em>else</em> a Livewire page calls can be a lane. Click +1, search, and read the trace below: <code>/livewire/update</code> says <b>php, pinned</b> while the search and CSRF calls go to the lane that built this page.</p>
<p class="mut">The counter itself is fetched from <code>/demo/livewire/counter</code>, pinned to PHP on every lane: Livewire renders it and signs its state.</p>
@livewireStyles
<style>#lw-slot{min-height:365px}@media(max-width:699px){#lw-slot{min-height:429px}}</style>
<div id="lw-slot"><p class="mut">loading the counter from PHP…</p></div>
<div class="card"><h2 style="margin-top:0">What the proxy did</h2>
<table class="tbl" id="lw-trace" style="table-layout:fixed"><thead><tr><th>request</th><th>lane</th><th>pinned</th><th>status</th><th>ms</th></tr></thead><tbody><tr class="none"><td colspan="5" class="mut">no requests yet</td></tr></tbody></table></div>
<x-code-used page="livewire" />
@endsection
@push('scripts')
@livewireScripts
<script>
// Records the proxy's answer (X-Laneshift-Lane / -Pinned) for every fetch on this page, Livewire's own included.
(() => { const f = window.fetch, body = document.querySelector('#lw-trace tbody');
  window.fetch = async function (input, init) {
    const t = performance.now(), url = new URL(typeof input === 'string' ? input : input.url, location.href), method = (init && init.method) || 'GET';
    const res = await f.apply(this, arguments), lane = res.headers.get('X-Laneshift-Lane') || '?', pin = res.headers.get('X-Laneshift-Pinned');
    body.querySelector('.none')?.remove();
    const tr = body.insertRow(0);
    tr.innerHTML = `<td><code>${esc(method)} ${esc(url.pathname)}</code></td><td><span class="badge ${esc(lane)}">${esc(lane)}</span></td><td>${pin ? 'pinned: ' + esc(pin) : '–'}</td><td>${res.status}</td><td class="ms">${(performance.now() - t).toFixed(1)}</td>`;
    while (body.rows.length > 12) body.deleteRow(-1);
    return res; }; })();
// Livewire picks up the inserted component by itself.
fetch('/demo/livewire/counter').then(r => r.ok ? r.text() : Promise.reject(r.status)).then(h => { document.getElementById('lw-slot').innerHTML = h; })
  .catch(s => { document.getElementById('lw-slot').innerHTML = '<p class="err">counter fragment failed: ' + s + '</p>'; });
</script>
@endpush
