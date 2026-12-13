@extends('layout')
@section('title','Route map')
@section('content')
<x-demo-page eyebrow="Routing" title="The route map: who answers which URL" lanes="php,rust,go" terms="lane,route map,proxy" docs="/docs/move-a-route" docs-label="Route map" next="/demo/search" next-label="Search, answered by Rust">
<x-slot:promise>One short file decides which lane handles each path. The proxy reads it, so changing a route is an edit to a list, not a rewrite.</x-slot:promise>

@include('demo.partials.pin-note', ['why' => 'the generated proxy rules are artisan output (/demo/routes/data). The rest of this page is served by your lane.'])
<x-steps>
<li><b>Read the table</b>Each row is a path pattern and the lane that owns it. The first matching row wins.</li>
<li><b>See the fallback</b>The last row catches everything else and sends it to PHP.</li>
<li><b>Check it live</b>The “which lane answers” table below calls real URLs and shows who actually replied.</li>
</x-steps>

<h2>Routes, from <code>config/laneshift.php</code></h2>
<div class="card"><table><tr><th>Path</th><th>Lane</th><th>Methods</th><th>Shadow</th></tr>
@foreach ($routes as $r)<tr><td><code>{{ $r['path'] }}</code></td><td><span class="badge {{ $r['lane'] }}">{{ $r['lane'] }}</span></td><td>{{ implode(', ', $r['methods'] ?? ['any']) }}</td><td>{{ ($r['shadow'] ?? false) ? 'yes' : '' }}</td></tr>@endforeach
<tr><td><code>*</code> (everything else)</td><td><span class="badge php">php</span></td><td>any</td><td></td></tr></table></div>

<h2>Which lane answers which path</h2>
<p class="sec-sub">Your browser is calling these right now. The badge is the proxy's <code>X-Laneshift-Lane</code> header: the lane it actually forwarded to.</p>
<div class="card"><table id="probe"><tr><th>Path</th><th>Answered by</th><th>Status</th></tr></table></div>

<x-what>
<p>The proxy matches the request path against this list from the top. A hit means “send to this lane”. No hit means PHP, which is why an unlisted URL still works exactly as before.</p>
</x-what>

<h2>Proxy rules for Caddy, Nginx or Traefik</h2>
<p class="sec-sub">Prefer your own front door? <code>php artisan laneshift:proxy</code> prints the same map as server config.</p>
<div id="routes-data" class="mut">running <code>laneshift:proxy</code>…</div>
<x-lane-views id="lv" path="/search" title="Ask every lane" />
</x-demo-page>
@endsection
@push('scripts')<script>
fetch('/demo/routes/data',{credentials:'same-origin'}).then(async r=>{const el=document.getElementById('routes-data');el.className='';el.innerHTML=r.ok?await r.text():`<p class="err">HTTP ${r.status}</p>`;});
(async()=>{for(const p of ['/shop','/search?q=lamp','/export/products.json','/lane/rust/session','/lane/go/session','/lane/php/session','/api/v2/products?q=mug']){
 const r=await lane(p);document.getElementById('probe').insertAdjacentHTML('beforeend',`<tr class="hl"><td><code>${esc(p)}</code></td><td>${badge(r.lane)}</td><td>${r.status}</td></tr>`);}})();
</script>@endpush
