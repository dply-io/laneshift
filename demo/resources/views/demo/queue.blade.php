@extends('layout')
@section('title','Queue bridge')
@section('content')
<x-demo-page eyebrow="State" title="Queues: push here, run there" lanes="php,rust,go" terms="lane,queue" docs="/docs/features/cache#queue-bridge" docs-label="Queue bridge" next="/demo/models" next-label="Model import">
<x-slot:promise>Any lane can drop a job on the same Redis queue Laravel uses, and any lane's worker can run it. Pick a pair and watch the job land in the table.</x-slot:promise>

<x-steps>
<li><b>Pick a pair</b>Rows are who pushes the job, columns are who runs it. Press one “push” button.</li>
<li><b>Watch the rail</b>The request goes to the pushing lane; the job then waits in Redis.</li>
<li><b>See it run</b>Within a couple of seconds a new row appears below with the lane that ran it.</li>
</x-steps>

<h2>Push a job</h2>
<p class="sec-sub">A job “runs in php” when <code>php artisan queue:work</code> handles it, and “runs in rust” or “go” when that lane's worker does.</p>
<div class="card"><table><tr><th>pushed by ↓ / runs in →</th><th>php</th><th>rust</th><th>go</th></tr>
@foreach (\App\Support\Lane::all() as $from)<tr><td><span class="badge {{ $from }}">{{ $from }}</span></td>
@foreach (\App\Support\Lane::all() as $to)<td><button class="alt" data-from="{{ $from }}" data-to="{{ $to }}" aria-label="push from {{ $from }}, run in {{ $to }}">push</button></td>@endforeach</tr>@endforeach</table></div>
<x-panel id="push" title="Last push" />

<h2>Jobs that ran <span class="mut" id="stamp" style="font:12px var(--font-mono)"></span></h2>
<p class="sec-sub">Newest first. Read from the database the job handlers write to; refreshes every 2 seconds.</p>
<div class="card"><table id="ev"><tr><th>#</th><th>pushed by</th><th>ran in</th><th>kind</th><th>payload</th><th>at</th></tr></table></div>

<x-what>
<p>The pushing lane writes a job to Redis in Laravel's own format. A worker, in any lane, pops it and runs the handler. The handler records a row, which is what you see in the table.</p>
</x-what>
</x-demo-page>
@endsection
@push('scripts')<script>
const b=(l)=>`<span class="badge ${l}">${l}</span>`;
let seen=new Set(),first=true;
async function refresh(){const r=await lane('/demo/events',{quiet:true});if(!r.data)return;
 const fresh=r.data.filter(e=>!seen.has(e.id));
 document.getElementById('ev').innerHTML='<tr><th>#</th><th>pushed by</th><th>ran in</th><th>kind</th><th>payload</th><th>at</th></tr>'+
 r.data.map(e=>`<tr class="${!first&&!seen.has(e.id)?'hl':''}"><td>${e.id}</td><td>${b(e.origin)}</td><td>${b(e.ran_in)}</td><td>${esc(e.kind)}</td><td><code>${esc(JSON.stringify(e.payload))}</code></td><td>${e.at}</td></tr>`).join('');
 if(!first&&fresh.length)LS.toast(`${fresh.length} job${fresh.length>1?'s':''} ran: ${fresh.map(e=>e.origin+' → '+e.ran_in).join(', ')}`);
 r.data.forEach(e=>seen.add(e.id));first=false;
 document.getElementById('stamp').textContent='updated '+new Date().toLocaleTimeString();}
document.querySelectorAll('[data-from]').forEach(btn=>btn.onclick=async()=>{
 const r=await lane(`/lane/${btn.dataset.from}/queue`,{method:'POST',json:{target:btn.dataset.to,note:`${btn.dataset.from} → ${btn.dataset.to} at ${new Date().toLocaleTimeString()}`}});
 show('#push',r);setTimeout(refresh,800);});
refresh();setInterval(refresh,2000);
</script>@endpush
