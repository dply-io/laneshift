@extends('layout')
@section('title','Ops: maintenance, flags, suggest, compose')
@section('content')
<x-demo-page eyebrow="Ops" title="Ops: switches you flip in production" lanes="php,rust,go" terms="lane,maintenance,flag" docs="/docs/features/flags-maintenance" docs-label="Flags and maintenance" next="/demo/edge" next-label="Edge: streams, tracing, limits">
<x-slot:promise>Four everyday tools: take the whole app down politely, turn a feature on for some users, find the next route worth moving, and scaffold a new lane. Maintenance mode and flags are shared, so PHP writes them and Rust and Go obey.</x-slot:promise>

@include('demo.partials.pin-note', ['why' => 'suggest and compose are artisan output (/demo/ops/data), and flag writes from the rust lane (plus “Forget”) go to PHP. Everything else on this page talks to the lane that served it.'])
<x-steps>
<li><b>Go down</b>Press “php artisan down”. All three probe panels turn red with HTTP 503.</li>
<li><b>Come back</b>Press “php artisan up”. The panels turn green again.</li>
<li><b>Flip a flag</b>Set “new-checkout” on or to 50%, then ask each lane what it sees.</li>
</x-steps>

<h2>Maintenance mode <span id="dstate" class="badge">…</span></h2>
<p class="sec-sub">The buttons ask your lane to write <code>storage/framework/down</code>, the same file <code>php artisan down --retry=30</code> writes. PHP, the Rust lane and the Go lane then answer <b>503</b> with <code>Retry-After: 30</code>. This page and <code>/__laneshift/health</code> stay reachable. So that no visitor can leave the site down, the demo lifts maintenance mode by itself after a minute or two.</p>
<div class="row"><button id="down">php artisan down</button><button id="up" class="alt">php artisan up</button><button id="probe" class="alt">Probe all lanes</button></div>
<div class="lanecols">
@foreach ([['go','/shop'],['rust','/search?q=lamp'],['go','/export/products.json']] as [$l,$u])
<section class="panel" data-lane="{{ $l }}"><div class="panel-h"><span class="badge {{ $l }}">{{ $l }}</span><span class="t"><code>{{ $u }}</code></span></div><div class="panel-b"><div id="probe-{{ $l }}" class="out" data-url="{{ $u }}"><span class="mut">not probed yet</span></div></div></section>
@endforeach</div>

<h2>Feature flags</h2>
<p class="sec-sub">A flag is a named switch, stored as a Laravel cache entry <code>laneshift:feature:&lt;name&gt;</code>. PHP writes it with <code>Laneshift\Flags</code> (<code>php artisan laneshift:flags</code>); Rust and Go evaluate the same entry.</p>
<div class="row"><select id="fname" aria-label="Flag name"><option>new-checkout</option><option>dark-banner</option></select> <button id="fon">Set on</button><button id="f50" class="alt">50% rollout</button><button id="foff" class="alt">Set off</button><button id="fdel" class="alt">Forget</button></div>
<div class="card"><table><tr><th>flag</th><th>state</th><th>rollout</th></tr><tbody id="ftable"><tr><td colspan="3" class="mut">asking your lane…</td></tr></tbody></table></div>
<p class="mut" id="fby"></p>
<div class="row"><button id="fprobe" class="alt">Ask each lane to evaluate the demo flags</button></div>
<div class="lanecols">@foreach (array_slice(\App\Support\Lane::all(), 1) as $l)<x-panel id="flag-{{ $l }}" title="{{ $l }} lane" hint="{{ $l }}: not asked yet" />@endforeach</div>

<x-what>
<p>Both switches live in shared files and cache keys, not in any one lane's memory. That is why flipping one in PHP changes what Rust and Go do on the very next request.</p>
</x-what>

<h2>Suggest what to move next</h2>
<p class="sec-sub"><code>php artisan laneshift:suggest</code> ranks this app's routes by how safe and how valuable it would be to move them to a lane. Already-mapped routes are skipped.</p>
<div id="suggest" class="mut">running <code>laneshift:suggest</code>…</div>

<h2>Scaffold a new lane</h2>
<p class="sec-sub"><code>php artisan laneshift:make:lane rust|go &lt;name&gt;</code></p>
<p>It creates <code>lanes/&lt;name&gt;</code> with the health route, maintenance mode, flags and the generated models, and adds the route to <code>config/laneshift.php</code>. Example: <code>php artisan laneshift:make:lane go reports --route=/reports/*</code></p>

<h2>Run it with Docker</h2>
<p class="sec-sub"><code>php artisan laneshift:compose</code> previews the generated files.</p>
<div id="compose" class="mut">running <code>laneshift:compose</code>…</div>
<x-lane-views id="lv" path="" title="Ask every lane" />
</x-demo-page>
@endsection
@push('scripts')<script>
const HERE=document.getElementById('sb-lane').textContent.trim(), H={'X-Laneshift-Demo':'1'};
const post=(u,json)=>lane(u,{method:'POST',json,headers:H});
const probe=async()=>{for(const el of document.querySelectorAll('[id^=probe-]')){const r=await lane(el.dataset.url);
 show(el,r,`<span class="badge ${r.status===503?'bad':'ok'}">${r.status===503?'maintenance':'serving'}</span>`);}};
const state=d=>{const s=document.getElementById('dstate');s.textContent=d?'DOWN':'up';s.className='badge '+(d?'bad':'ok');};
const setDown=async d=>{const r=await post(`/lane/${HERE}/maintenance/${d?'down':'up'}`);if(r.data&&'down' in r.data)state(r.data.down);await probe();if(r.status===403)document.getElementById('dstate').textContent='sign in to take it down';};
down.onclick=()=>setDown(true);up.onclick=()=>setDown(false);document.getElementById('probe').onclick=probe;
const flags=async()=>{const r=await lane(`/lane/${HERE}/features`);const rows=((r.data&&r.data.flags)||[]).filter(f=>f.exists);
 ftable.innerHTML=rows.length?rows.map(f=>`<tr><td><code>${esc(f.name)}</code></td><td>${f.enabled?'on':'off'}</td><td>${f.percentage??100}%</td></tr>`).join(''):'<tr><td colspan="3" class="mut">No flags set.</td></tr>';
 fby.textContent=`read by the ${r.lane} lane`;};
// the rust crate's flags are read-only and no lane forgets one: those writes go to PHP (/demo/ops/flags, pinned)
const setFlag=async(value)=>{const name=fname.value;
 if(HERE!=='rust'&&value!==undefined)await post(`/lane/${HERE}/features`,{name,enabled:value!==false,percentage:typeof value==='number'?value:100});
 else await post('/demo/ops/flags',value===undefined?{name}:{name,value});
 await flags();};
f50.onclick=()=>setFlag(50);fon.onclick=()=>setFlag(true);foff.onclick=()=>setFlag(false);fdel.onclick=()=>setFlag();
fprobe.onclick=async()=>{for(const [l,u] of [['rust','/lane/rust/flags'],['go','/lane/go/features']]){show('#flag-'+l,await lane(u));}};
(async()=>{const r=await lane(`/lane/${HERE}/maintenance`);if(r.data&&'down' in r.data)state(r.data.down);await flags();})();
fetch('/demo/ops/data',{credentials:'same-origin'}).then(async r=>{const d=new DOMParser().parseFromString(r.ok?await r.text():'','text/html');
 for(const id of ['suggest','compose']){const el=document.getElementById(id),part=d.getElementById(id+'-part');el.className='';el.innerHTML=part?part.innerHTML:`<p class="err">HTTP ${r.status}</p>`;}});
</script>@endpush
