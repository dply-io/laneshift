@extends('layout')
@section('title','Typed endpoints')
@section('content')
<h1>Typed endpoints</h1>
<p class="lead">One PHP class describes an operation: path, typed request, typed response, error codes. From it laneshift generates the JSON Schema, the Rust and Go handler traits, and the PHP request class, then runs the same cases against PHP, Rust and Go through the proxy and prints one matrix. Below is the real billing description of this demo, the real generated files, a live run, and a button that makes a breaking change.</p>
<p class="mut">The code panels are excerpts PHP cuts from the generated files. <b>Run</b> and <b>Break</b> run on PHP: the cross-lane tester and differ are artisan commands.</p>

<div class="card">
 <div class="row" id="ops">@foreach ($ops as $o)<button data-op="{{ $o }}" class="{{ $loop->first ? '' : 'alt' }}">{{ $o }}</button> @endforeach</div>
 <div class="ctgrid">
  <div><h3>PHP: the description <small class="mut" id="ph"></small></h3><pre class="out" id="c-php" data-hl="php"></pre></div>
  <div>
   <div class="row" id="tabs"><button data-t="schema">JSON Schema</button> <button data-t="rust" class="alt">Rust</button> <button data-t="go" class="alt">Go</button> <button data-t="formrequest" class="alt">PHP request</button></div>
   <pre class="out" id="c-gen" data-hl></pre>
  </div>
 </div>
</div>

<div class="card">
 <h2>The same cases, three lanes</h2>
 <p class="mut">Every case is sent over HTTP to the proxy once per lane with <code>X-Laneshift-Force-Lane</code> (allowed here because <code>allow_force_lane</code> is on in the demo config). Status, normalized JSON and error shape must match. A lane the proxy failed over to PHP (<code>X-Laneshift-Failover</code>) fails its cell.</p>
 <button id="run">Run <code>laneshift:contracts:test</code></button> <span id="rs" class="mut"></span>
 <div style="overflow-x:auto"><table id="matrix" class="mx"></table></div>
 <div id="why"></div>
</div>

<div class="card">
 <h2>Make a breaking change</h2>
 <p class="mut">Pick an edit; <code>laneshift:contracts:diff</code> compares it with the committed <code>contracts/openapi.json</code> and exits non-zero on a breaking change, so CI stops the merge.</p>
 <div class="row"><button data-b="rename">Rename total_cents to total</button> <button data-b="required" class="alt">Add a required request field</button> <button data-b="status" class="alt">Change create 201 to 200</button></div>
 <pre class="out" id="brk" data-hl="shell">$ php artisan laneshift:contracts:diff --git=main</pre>
</div>
<style>.ctgrid{display:grid;gap:14px;grid-template-columns:repeat(auto-fit,minmax(min(100%,420px),1fr))}.ctgrid pre{height:520px;overflow:auto;font-size:12px;background:var(--secondary);padding:12px;border:1px solid var(--border);margin:6px 0}.mx{border-collapse:collapse;margin:10px 0;font:12px var(--font-mono)}.mx th,.mx td{border:1px solid var(--border);padding:4px 10px;text-align:left}.okc{color:var(--ok)}.badc{color:var(--bad)}</style>
<x-code-used page="contracts" />
@endsection
@push('scripts')<script>
const $=s=>document.querySelector(s), csrf=document.querySelector('meta[name=csrf-token]').content;
let data={}, tab='schema', op='billing.invoice.find';
const esc=s=>s.replace(/[&<>]/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;'}[c]));
function paint(){$('#c-php').textContent=data.php||'';$('#c-gen').textContent=data[tab]||'';$('#ph').textContent=data.method?data.method+' '+data.path:'';
 document.querySelectorAll('#tabs button').forEach(b=>b.classList.toggle('alt',b.dataset.t!==tab));
 document.querySelectorAll('#ops button').forEach(b=>b.classList.toggle('alt',b.dataset.op!==op));}
async function load(){data=await (await fetch('/demo/contracts/data?op='+op)).json();paint();}
$('#ops').onclick=e=>{if(e.target.dataset.op){op=e.target.dataset.op;load();}};
$('#tabs').onclick=e=>{if(e.target.dataset.t){tab=e.target.dataset.t;paint();}};
$('#run').onclick=async()=>{$('#rs').textContent='running...';
 const m=await (await fetch('/demo/contracts/matrix',{method:'POST',headers:{'X-CSRF-TOKEN':csrf,Accept:'application/json'}})).json();
 $('#rs').textContent=m.ok?'all lanes agree':'lanes disagree';
 $('#matrix').innerHTML='<tr><th>operation / case</th>'+m.lanes.map(l=>`<th><span class="pill ${l}">${l}</span></th>`).join('')+'</tr>'+
  m.rows.map(r=>`<tr><td>${esc(r.op)} / ${esc(r.case)}</td>`+m.lanes.map(l=>{const c=r.cells[l];return `<td class="${c.ok?'okc':'badc'}">${c.ok?'✔':'✘'} ${c.status} <small>${c.ms}ms</small></td>`}).join('')+'</tr>').join('');
 $('#why').innerHTML=m.rows.flatMap(r=>Object.entries(r.cells).filter(([,c])=>!c.ok).map(([l,c])=>`<p class="err">✘ ${esc(r.op)} / ${esc(r.case)} [${l}]: ${esc(c.reason||'')}</p>`)).join('');};
document.querySelectorAll('[data-b]').forEach(b=>b.onclick=async()=>{
 const r=await (await fetch('/demo/contracts/break',{method:'POST',headers:{'X-CSRF-TOKEN':csrf,'Content-Type':'application/json',Accept:'application/json'},body:JSON.stringify({change:b.dataset.b})})).json();
 $('#brk').textContent='$ php artisan laneshift:contracts:diff --git=main\n'+r.findings.map(f=>`${f.level.toUpperCase().padEnd(8)} ${f.op}: ${f.message}`).join('\n')+'\n'+(r.breaking?r.findings.filter(f=>f.level==='breaking').length+' breaking change(s)':'No breaking changes')+'\n$ echo $?\n'+r.exit;});
load();
</script>@endpush
