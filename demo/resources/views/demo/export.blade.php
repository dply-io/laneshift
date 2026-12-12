@extends('layout')
@section('title','Export lane')
@section('content')
<x-demo-page eyebrow="Routing" title="Export, answered by the lane you pick" lanes="go" terms="lane,proxy" docs="/docs/features/route-map" docs-label="Mapping a path to Go" next="/demo/session" next-label="One session, three lanes">
<x-slot:promise>Download your product list as CSV or JSON. A lane of your choice (Go, Rust or PHP) builds the file and streams it, so large exports never tie up your PHP workers.</x-slot:promise>

<x-steps>
<li><b>Preview</b>Press “Preview CSV here” to fetch the first lines without leaving the page.</li>
<li><b>Download</b>“Download products.csv” saves the full file. “Open products.json” shows the JSON version.</li>
<li><b>Check the lane</b>The badge shows the lane the proxy reported in <code>X-Laneshift-Lane</code>.</li>
</x-steps>

<h2>Get the file</h2>
<p class="sec-sub">Pick the lane that builds the file. <code>/export/*</code> is mapped to Go in the route map; <code>/lane/&lt;lane&gt;/export/*</code> reaches each lane directly.</p>
<div class="row">lane: <select id="exl" aria-label="Lane"><option>go</option><option>rust</option><option>php</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select>
<a class="btn" id="dl" href="/lane/go/export/products.csv" download>Download products.csv</a> <a class="btn alt" id="oj" href="/lane/go/export/products.json" target="_blank">Open products.json</a>
<button id="prev">Preview CSV here</button> <button id="cmp" class="alt">Compare all three lanes</button></div>
<x-panel id="out" title="GET /lane/&lt;lane&gt;/export/products.csv  (first 8 lines)" />
<div id="cmpout" class="card out"></div>

<x-what>
<p>The proxy sent <code>/export/products.csv</code> straight to Go. Go read the products table and wrote CSV rows as it went, instead of building the whole file in memory first.</p>
<p>The preview only shows the first lines so the page stays short; the download button gets everything.</p>
</x-what>
</x-demo-page>
@endsection
@push('scripts')<script>
const xl=()=>document.getElementById('exl').value;
const sync=()=>{document.getElementById('dl').href=`/lane/${xl()}/export/products.csv`;document.getElementById('oj').href=`/lane/${xl()}/export/products.json`;};
document.getElementById('exl').onchange=sync;
document.getElementById('prev').onclick=async()=>{const r=await lane(`/lane/${xl()}/export/products.csv`);
 r.body=r.body.split('\n').slice(0,8).join('\n')+'\n…'; show('#out',r,`<span class="mut">${r.ok?'':'failed'}</span>`);};
document.getElementById('cmp').onclick=async()=>{const rs=await Promise.all(['go','rust','php', ...@json(array_values(array_intersect(\App\Support\Lane::all(), ['rails'])))].map(l=>lane(`/lane/${l}/export/products.csv`)));
 const same=rs.every(r=>r.ok&&r.body===rs[0].body);
 document.getElementById('cmpout').innerHTML=rs.map(r=>`${badge(r.lane)} <span class="ms">${r.body.length} bytes, ${r.body.trim().split('\n').length} lines, ${r.ms.toFixed(0)} ms</span>`).join('<br>')+`<br><span class="badge ${same?'ok':'bad'}">${same?'byte-identical CSV':'CSV differs'}</span>`;};
</script>@endpush
