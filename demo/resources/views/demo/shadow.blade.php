@extends('layout')
@section('title','Shadow requests')
@section('content')
<x-demo-page eyebrow="Routing" title="Shadow requests: test a lane with real traffic" lanes="rust,php" terms="lane,proxy,shadow" docs="/docs/features/shadow#shadow-requests" docs-label="Shadow requests" next="/demo/canary" next-label="Canary">
<x-slot:promise>The proxy answers every request with the primary lane (Rust or Go), then quietly replays a copy on PHP and compares the two. Visitors only ever see one answer.</x-slot:promise>

<x-steps>
<li><b>Send traffic</b>Press the button. It sends 10 searches to the primary lane you pick.</li>
<li><b>Wait a second</b>The page reloads itself so the report includes the replays.</li>
<li><b>Read the score</b>“Same status” and “same body” should equal the total. Any row marked “differs” is a bug to fix before moving the route.</li>
</x-steps>

<h2>Generate some traffic</h2>
<p class="sec-sub"><code>/api/v2/*</code> is served by Rust and <code>/api/v3/*</code> by Go; both have <code>shadow: true</code>, so each GET is copied to PHP in the background. The report is stored at <code>{{ $path }}</code>.</p>
<div class="row">primary lane: <select id="sl" aria-label="Primary lane"><option value="v2">rust (/api/v2)</option><option value="v3">go (/api/v3)</option></select> <button id="gen">Send 10 requests to the primary</button> <button id="base" class="alt">Compare with PHP now</button><span id="gstat" class="mut" aria-live="polite"></span><button class="alt" id="refresh">Refresh report</button></div>
<div id="basecmp" class="card out" style="margin:12px 0"></div>

<div id="shadow-data" aria-live="polite"><p class="mut">Loading the report…</p></div>

<x-what>
<p>The visitor's response comes from the primary lane and is never delayed by the copy. The shadow result is recorded afterwards, so you learn whether the new lane agrees with PHP using real requests, with no risk.</p>
</x-what>

</x-demo-page>
@endsection
@push('scripts')<script>
const loadData=()=>fetch('/demo/shadow/data',{credentials:'same-origin'}).then(r=>r.text()).then(h=>{document.getElementById('shadow-data').innerHTML=h;});
document.getElementById('refresh').onclick=loadData;loadData();
document.getElementById('gen').onclick=async()=>{const s=document.getElementById('gstat');let lanes=new Set();
 for(let i=0;i<10;i++){const r=await lane('/api/'+document.getElementById('sl').value+'/products?q='+['lamp','mug','clock','tray','wool','brass','maple','slate','bottle','stool'][i]);lanes.add(r.lane);s.textContent=`sent ${i+1}/10, answered by ${[...lanes]}`;}
 LS.toast('10 requests sent. Refreshing the report…');setTimeout(loadData,1200);};
document.getElementById('base').onclick=async()=>{const v=document.getElementById('sl').value,q='?q=mug';
 const [p,x]=await Promise.all([lane('/lane/php/api/products'+q),lane('/api/'+v+'/products'+q)]);
 const n=(r)=>JSON.stringify(r.data);
 document.getElementById('basecmp').innerHTML=badge(x.lane)+' vs '+badge(p.lane)+` <span class="badge ${n(x)===n(p)?'ok':'bad'}">${n(x)===n(p)?'same body':'bodies differ'}</span> <span class="ms">${x.ms.toFixed(0)} ms vs ${p.ms.toFixed(0)} ms</span>`;};
</script>@endpush
