@extends('layout')
@section('title','Shared cache and lock')
@section('content')
<x-demo-page eyebrow="State" title="One cache, one lock, three lanes" lanes="php,rust,go" terms="lane,cache,lock" docs="/docs/data#cache-and-locks" docs-label="Cache and locks" next="/demo/queue" next-label="Queues">
<x-slot:promise>Rust and Go read and write the same Redis keys Laravel uses. A value computed by one lane is a cache hit for the others, and a lock held by one lane keeps the others out.</x-slot:promise>

<x-steps>
<li><b>Remember</b>Press “Forget the key”, then “Remember via php”. It is a miss and takes about 400 ms.</li>
<li><b>Hit it again</b>Press “Remember via rust”. Same key, so it is a hit and returns at once.</li>
<li><b>Hold the lock</b>Press the lock button: one lane holds it for 3 seconds and the others report “busy”.</li>
</x-steps>

<h2>Remember across lanes</h2>
<p class="sec-sub">The first lane to miss computes the value (a pretend 400 ms job). Everyone after that hits the cache.</p>
<div class="row"><button id="flush" class="alt">Forget the key (via PHP)</button>
@foreach (\App\Support\Lane::all() as $l)<button data-rem="{{ $l }}">Remember via {{ $l }}</button>@endforeach</div>
<div class="lanecols">@foreach (\App\Support\Lane::all() as $l)<x-panel id="rem-{{ $l }}" title="{{ $l }} lane" hint="{{ $l }}: not called yet" />@endforeach</div>

<h2>Write in one lane, read in another</h2>
<p class="sec-sub">Proof the lanes share one store: whatever the writer saves, the reader returns.</p>
<div class="row"><input id="val" value="hello from the browser" aria-label="Value"> writer: <select id="w" aria-label="Writer lane"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select> reader: <select id="r" aria-label="Reader lane"><option>go</option><option>rust</option><option>php</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select> <button id="wr">Write then read</button></div>
<div class="lanecols"><x-panel id="wout" title="Write" /><x-panel id="rout" title="Read back" /></div>
<p id="rdiff" class="mut" aria-live="polite"></p>

<h2>Lock contention</h2>
<p class="sec-sub">A lock lets one lane work while the others back off. Choose who holds it.</p>
<div class="row">holder: <select id="holder" aria-label="Lock holder"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select> <button id="lk">Hold the lock 3 s and let the others try</button></div>
<div class="lanecols"><x-panel id="lk-php" title="php" /><x-panel id="lk-rust" title="rust" /><x-panel id="lk-go" title="go" /></div>

<x-what>
<p>All three lanes talk to the same Redis with the same key names Laravel's <code>Cache</code> and <code>Cache::lock()</code> use. That is why a PHP write is visible to Go with no sync step.</p>
<p>The lock panels turn green for the lane that got it and red for the lanes that found it taken.</p>
</x-what>
</x-demo-page>
@endsection
@push('scripts')<script>
document.querySelectorAll('[data-rem]').forEach(b=>b.onclick=async()=>{const l=b.dataset.rem;const r=await lane(`/lane/${l}/cache/remember`);
 show('#rem-'+l,r,r.data&&`<span class="badge ${r.data.hit?'ok':'bad'}">${r.data.hit?'cache hit':'miss: computed here'}</span>`);});
document.getElementById('flush').onclick=async()=>{const r=await lane('/lane/php/cache/forget',{method:'POST',json:{key:'remember'}});
 document.querySelectorAll('[id^=rem-]').forEach(e=>e.innerHTML='<span class="mut">key forgotten</span>');};
document.getElementById('wr').onclick=async()=>{const w=wsel('w'),rd=wsel('r'),v=document.getElementById('val').value;
 const a=await lane(`/lane/${w}/cache`,{method:'POST',json:{key:'greeting',value:v}}); show('#wout',a);
 const b=await lane(`/lane/${rd}/cache?key=greeting`); show('#rout',b);
 const got=b.data&&(b.data.value??b.data.v);
 document.getElementById('rdiff').innerHTML=got===undefined?'':(got===v?`<span class="badge ok">match</span> ${esc(rd)} read back exactly what ${esc(w)} wrote`:`<span class="badge bad">differs</span> ${LS.diff(v,String(got))}`);};
function wsel(id){return document.getElementById(id).value}
document.getElementById('lk').onclick=async()=>{const h=wsel('holder');const others=@json(\App\Support\Lane::all()).filter(x=>x!==h);
 document.querySelectorAll('[id^=lk-]').forEach(e=>e.innerHTML='<div class="skel"><i></i><i></i></div>');
 const held=lane(`/lane/${h}/lock`,{method:'POST',json:{hold_ms:3000}}).then(r=>show('#lk-'+h,r,'<span class="badge ok">holder</span>'));
 await new Promise(r=>setTimeout(r,500));
 await Promise.all(others.map(async o=>{const r=await lane(`/lane/${o}/lock`,{method:'POST',json:{hold_ms:0}});
  show('#lk-'+o,r,`<span class="badge ${r.data&&r.data.acquired?'ok':'bad'}">${r.data&&r.data.acquired?'got the lock':'lock busy'}</span>`);}));await held;};
</script>@endpush
