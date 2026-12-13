@extends('layout')
@section('title','Benchmarks')
@section('content')
<x-pb.page eyebrow="Speed" title="Benchmarks" :lanes="['php','rust','go']" mod="pb-bench" docs="/docs/operate#benchmarks" docs-label="How the benchmarks work" next="/demo/console" next-label="Live console"
  :terms="['req/s' => 'Requests per second: how many answers a lane can give each second. Bigger is better.', 'p50 / p95 / p99' => 'Latency percentiles. p50 is the typical request; p99 is the slow tail, the worst 1 in 100. Smaller is better.', 'concurrency' => 'How many clients ask at the same time.', 'direct vs via proxy' => 'Direct skips the proxy and talks to the lane alone; via proxy is what a visitor really gets, with the proxy in the middle.']">
<x-slot:promise>Real numbers, measured by a harness and read from a file. Compare how many requests each lane answers per second and how slow the slowest ones are.</x-slot:promise>
<x-steps>
<li><b>Pick a crowd size</b>Each section is a number of simultaneous clients.</li>
<li><b>Compare the bars</b>Left bars are speed (longer is better). Right bars are the slow tail (shorter is better).</li>
<li><b>Check the machine</b>Numbers only mean something next to the hardware that produced them.</li>
</x-steps>
<div id="bench" class="mut">reading <code>docs/bench/results.json</code>…</div>
<x-what>
<p>The harness fires a fixed number of requests at each lane and records how long each one took. The bars are drawn from that file, scaled to the biggest value, so nothing here is typed in by hand.</p>
</x-what>
</x-pb.page>
@endsection
@push('scripts')<script>
(async()=>{const el=document.getElementById('bench');
const r=await fetch('/demo/bench/results.json',{cache:'no-store'});let d=null,err='';
if(r.ok){try{d=await r.json();}catch(e){err=`<p class="err">docs/bench/results.json is not valid JSON: ${esc(e.message)}</p>`;}}
el.className='';
if(!d){el.innerHTML=`<p class="sec-sub">No results yet. This page only shows numbers measured by <code>laneshift-bench</code>; it has none of its own.</p>${err}<div class="card"><p>Start the stack, then run the harness from the repository root:</p><pre data-hl="shell">./demo/run.sh            # in one terminal
cd proxy && go run ./cmd/bench \\
  --base http://127.0.0.1:8080 \\
  --config ../demo/storage/laneshift/config.json \\
  --direct --out ../docs/bench/results.json</pre><p class="mut">Expected file: <code>docs/bench/results.json</code></p></div>`;return;}
const res=d.results||[], p99=x=>(x.latency_ms||{}).p99||0, maxRps=Math.max(1,...res.map(x=>x.rps||0)), maxP99=Math.max(.001,...res.map(p99));
const num=(v,n=0)=>Number(v||0).toLocaleString('en-US',{minimumFractionDigits:n,maximumFractionDigits:n});
const bar=(w,o)=>`<td style="width:14em"><div style="background:currentColor;opacity:${o};height:.7em;width:${Math.round(w)}%"></div></td>`;
const val=v=>esc(v&&typeof v==='object'?JSON.stringify(v):v);
const php=(res.find(x=>x.lane==='php'&&x.php_server)||{}).php_server, by=esc(r.headers.get('x-laneshift-lane')||'php');
let h=`<p class="sec-sub">Measured ${esc(d.generated_at||'')} on the machine below, by <code>${esc(d.tool||'laneshift-bench')}</code>. Read from <code>docs/bench/results.json</code> just now by the <span class="badge ${by}">${by}</span> lane; nothing on this page is typed in by hand.</p>
<p class="mut">PHP server measured: <strong>${esc(php||'not recorded (this run predates the X-Laneshift-Php-Server header)')}</strong>. <code>artisan serve</code> is a development server; the PHP numbers are only as good as the server behind it.</p>`;
for(const c of [...new Set(res.map(x=>x.concurrency))].sort((a,b)=>a-b)){
h+=`<h2>${esc(c)} concurrent ${c==1?'client':'clients'}</h2><div class="card" style="overflow:auto"><table><tr><th>Lane</th><th>Path</th><th>req/s</th><th></th><th>p50 ms</th><th>p95 ms</th><th>p99 ms</th><th></th><th>Requests</th><th>Errors</th></tr>`+
res.filter(x=>x.concurrency===c).map(x=>`<tr><td><span class="badge ${esc(x.lane)}">${esc(x.lane)}</span></td><td>${x.via==='direct'?'direct to lane':'via proxy'}</td><td><strong>${num(x.rps)}</strong></td>${bar(100*(x.rps||0)/maxRps,.55)}<td>${num((x.latency_ms||{}).p50,2)}</td><td>${num((x.latency_ms||{}).p95,2)}</td><td>${num(p99(x),2)}</td>${bar(100*p99(x)/maxP99,.35)}<td>${num(x.requests)}</td><td>${num(x.errors)}</td></tr>`).join('')+'</table></div>';}
h+='<p class="mut">Bars are scaled to the largest value in the file (req/s left, p99 right).</p><h2>Machine</h2><div class="card"><table>'+Object.entries(d.machine||{}).map(([k,v])=>`<tr><th>${esc(k)}</th><td>${val(v)}</td></tr>`).join('')+'</table></div><h2>Methodology</h2><div class="card">';
h+=Object.entries(d.methodology||{}).map(([k,v])=>v&&typeof v==='object'?`<strong>${esc(k)}</strong><ul>${Object.values(v).map(i=>`<li>${val(i)}</li>`).join('')}</ul>`:`<p><strong>${esc(k)}</strong>: ${val(v)}</p>`).join('');
el.innerHTML=h+(d.notes?`<p><strong>notes</strong>: ${val(d.notes)}</p>`:'')+'</div>';
document.dispatchEvent(new Event('ls:bench'));})();
</script>@endpush
