@extends('layout')
@section('title','Edge: streams, tracing, rate limit')
@section('content')
<x-demo-page eyebrow="Ops" title="Edge: streams, tracing and rate limits" lanes="php,rust,go" terms="lane,proxy,sse,trace,rate limit" docs="/docs/operate#use-your-own-proxy" docs-label="The proxy" next="/demo/doctor" next-label="Doctor">
<x-slot:promise>Everything on this page passes through <code>laneshift-proxy</code>, including the page itself. Nothing is simulated: each panel shows what your browser actually received, timed with <code>performance.now()</code>.</x-slot:promise>

<x-steps>
<li><b>Stream</b>Press “Start” on a stream. Ticks should arrive about half a second apart, not all at once.</li>
<li><b>Trace</b>Press “Ping php, rust and go” and follow one trace id through every lane and the access log.</li>
<li><b>Hit the limit</b>Fire 8 requests at the limited route. The first few pass, the rest get HTTP 429.</li>
</x-steps>

<h2>1. Server-Sent Events</h2>
<p class="sec-sub">8 ticks, 500 ms apart. If the proxy held the data back, everything would arrive at once after about 4 seconds. Flushed correctly, the time offsets climb steadily.</p>
<div class="lanecols">
@foreach (\App\Support\Lane::all() as $l)
<section class="panel" data-lane="{{ $l }}"><div class="panel-h"><span class="badge {{ $l }}">{{ $l }}</span><span class="t">/lane/{{ $l }}/sse</span><button data-sse="{{ $l }}" style="margin-left:auto">Start</button></div>
<div class="panel-b"><pre data-hl="log" id="sse-{{ $l }}" style="min-height:11em;margin:0">idle</pre></div></section>
@endforeach
</div>

<h2>2. WebSocket</h2>
<p class="sec-sub">A two-way connection the proxy tunnels to the lane. PHP under <code>artisan serve</code> has no WebSocket server, so there is no PHP panel: that lane honestly stays out.</p>
<div class="lanecols">
@foreach (array_slice(\App\Support\Lane::all(), 1) as $l)
<section class="panel" data-lane="{{ $l }}"><div class="panel-h"><span class="badge {{ $l }}">{{ $l }}</span><span class="t">/lane/{{ $l }}/ws</span><button data-ws="{{ $l }}" style="margin-left:auto">Connect</button></div>
<div class="panel-b"><div class="row"><input id="wsin-{{ $l }}" value="hello" size="14" aria-label="Message to send"><button data-wssend="{{ $l }}" disabled>Send</button></div>
<pre data-hl="log" id="ws-{{ $l }}" style="min-height:8em;margin:0">closed</pre></div></section>
@endforeach
</div>

<h2>3. Request id and traceparent</h2>
<p class="sec-sub">The proxy mints (or keeps) <code>X-Laneshift-Request-Id</code>, joins or starts a W3C trace, and gives the lane a new span id. Each lane's <code>/ping</code> echoes what it received, so you can check the trace id survived the hop.</p>
<div class="row"><button id="trace">Ping php, rust and go with one traceparent</button><span id="tstat" class="mut"></span></div>
<div class="card" style="overflow:auto"><table id="ttable"><tr><th>Lane</th><th>Request id (response header)</th><th>Trace id</th><th>traceparent the lane saw</th><th>Parent matches?</th></tr></table></div>
<h3>Access log for the same trace</h3>
<p class="sec-sub">From <code>{{ $accessLog }}</code>, written by the proxy as JSON lines.</p>
<div class="card" style="overflow:auto"><table id="logtable"><tr><th>Time</th><th>Lane</th><th>Request</th><th>Status</th><th>ms</th><th>Kind</th><th>Span</th><th>Parent span</th></tr></table></div>

<h2>4. Edge rate limit</h2>
@if ($limit)
<p class="sec-sub">Route <code>{{ $limitPath }}</code> allows <strong>{{ $limit['max'] }}</strong> requests per <strong>{{ $limit['window'] }} s</strong> per client IP. The proxy counts in Redis under the same key Laravel's <code>RateLimiter</code> uses, so PHP sees the same counter.</p>
@else
<p class="err">No route has a <code>rate_limit</code> in <code>config/laneshift.php</code>.</p>
@endif
<div class="row"><button id="burst">Fire 8 requests at {{ $limitPath }}</button><button id="phphit" class="alt">PHP: RateLimiter::hit()</button><button id="clear" class="alt">PHP: RateLimiter::clear()</button><span id="rstat" class="mut"></span></div>
<div class="card" style="overflow:auto"><table id="rtable"><tr><th>#</th><th>Status</th><th>Served by</th><th>X-RateLimit-Remaining</th><th>Retry-After</th></tr></table></div>
<section class="panel"><div class="panel-h"><span class="t">What PHP's RateLimiter sees</span></div><div class="panel-b"><pre data-hl="log" id="phpview" style="margin:0">…</pre></div></section>

<x-what>
<p>The proxy is the one place every request passes, so streaming, tracing and limits live there once instead of in three apps. Each lane still sees the trace id and can add its own spans.</p>
</x-what>
<x-lane-views id="lv" path="" title="Ask every lane" />
</x-demo-page>
@endsection
@push('scripts')<script>
const $=id=>document.getElementById(id), t0=()=>performance.now();
const esc=s=>String(s).replace(/[&<>]/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;'}[c]));

// SSE
document.querySelectorAll('[data-sse]').forEach(b=>b.onclick=()=>{
  const l=b.dataset.sse, out=$('sse-'+l), start=t0(); out.textContent='connecting…';
  const es=new EventSource(`/lane/${l}/sse?count=8&interval=500`); let n=0;
  es.addEventListener('tick',e=>{const d=JSON.parse(e.data);out.textContent=(n++?out.textContent:'')+`+${Math.round(t0()-start).toString().padStart(5)} ms  tick ${d.n}/${d.of}\n`;});
  es.addEventListener('done',e=>{out.textContent+='done (stream closed by lane)';es.close();});
  es.onerror=()=>{if(es.readyState===2||n===0){out.textContent+='\nerror / closed';es.close();}};
});

// WebSocket
const socks={};
document.querySelectorAll('[data-ws]').forEach(b=>b.onclick=()=>{
  const l=b.dataset.ws, out=$('ws-'+l), send=document.querySelector(`[data-wssend=${l}]`);
  if(socks[l]){socks[l].close();return;}
  out.textContent='connecting…';
  const s=new WebSocket(`${location.protocol==='https:'?'wss':'ws'}://${location.host}/lane/${l}/ws`); socks[l]=s;
  s.onopen=()=>{out.textContent='open\n';b.textContent='Close';send.disabled=false;};
  s.onmessage=e=>{out.textContent+='← '+e.data+'\n';};
  s.onclose=e=>{out.textContent+=`closed (code ${e.code})`;b.textContent='Connect';send.disabled=true;delete socks[l];};
  s.onerror=()=>{out.textContent+='error\n';};
});
document.querySelectorAll('[data-wssend]').forEach(b=>b.onclick=()=>{const l=b.dataset.wssend,v=$('wsin-'+l).value;
  socks[l]?.send(v);$('ws-'+l).textContent+='→ '+v+'\n';});

// trace
const hex=n=>[...crypto.getRandomValues(new Uint8Array(n))].map(x=>x.toString(16).padStart(2,'0')).join('');
$('trace').onclick=async()=>{
  const tid=hex(16), pid=hex(8), tp=`00-${tid}-${pid}-01`, tb=$('ttable');
  tb.innerHTML=tb.rows[0].outerHTML; $('tstat').textContent='sent traceparent '+tp;
  for(const l of @json(\App\Support\Lane::all())){
    const r=await fetch(`/lane/${l}/ping`,{headers:{traceparent:tp}}), j=await r.json();
    const seen=j.traceparent||'', ok=seen.split('-')[1]===tid;
    tb.insertAdjacentHTML('beforeend',`<tr><td><span class="badge ${l}">${l}</span></td><td><code>${esc(r.headers.get('x-laneshift-request-id')||'')}</code></td><td><code>${esc(r.headers.get('x-laneshift-trace-id')||'')}</code></td><td><code>${esc(seen)}</code></td><td><span class="badge ${ok?'ok':'bad'}">${ok?'same trace, new span':'differs'}</span></td></tr>`);
  }
  setTimeout(async()=>{const d=await (await fetch('/demo/edge/log?trace='+tid)).json(), lt=$('logtable');
    lt.innerHTML=lt.rows[0].outerHTML;
    if(!d.available){lt.insertAdjacentHTML('beforeend','<tr><td colspan="8" class="mut">No access log at '+esc(d.path)+' (start the proxy with run.sh).</td></tr>');return;}
    d.rows.forEach(r=>lt.insertAdjacentHTML('beforeend',`<tr><td>${esc((r.ts||'').slice(11,23))}</td><td><span class="badge ${esc(r.lane||'')}">${esc(r.lane||'?')}</span></td><td><code>${esc(r.method)} ${esc(r.path)}</code></td><td>${r.status}</td><td>${r.duration_ms}</td><td>${esc(r.kind)}</td><td><code>${esc(r.span_id)}</code></td><td><code>${esc(r.parent_span_id||'')}</code></td></tr>`));
    if(!d.rows.length)lt.insertAdjacentHTML('beforeend','<tr><td colspan="8" class="mut">No lines for that trace yet.</td></tr>');
  },400);
};

// rate limit
async function phpview(){const j=await (await fetch('/demo/edge/limiter')).json();
  $('phpview').textContent=`client ip     ${j.ip}\nredis key     ${j.key}\nattempts()    ${j.attempts}\navailableIn() ${j.available_in} s`;}
const post=(u)=>fetch(u,{method:'POST',headers:{'X-CSRF-TOKEN':document.querySelector('meta[name=csrf-token]')?.content||''}}).then(r=>r.json());
$('burst').onclick=async()=>{const tb=$('rtable');tb.innerHTML=tb.rows[0].outerHTML;
  for(let i=1;i<=8;i++){const r=await fetch('{{ $limitPath }}'),ok=r.status===200;
    tb.insertAdjacentHTML('beforeend',`<tr><td>${i}</td><td><span class="badge ${ok?'ok':'bad'}">${r.status}</span></td><td>${esc(r.headers.get('x-laneshift-lane')||'?')}</td><td>${esc(r.headers.get('x-ratelimit-remaining')??'')}</td><td>${esc(r.headers.get('retry-after')??'')}</td></tr>`);}
  phpview();};
$('phphit').onclick=async()=>{await post('/demo/edge/limiter/hit');phpview();};
$('clear').onclick=async()=>{await post('/demo/edge/limiter/clear');phpview();};
phpview();
</script>@endpush
