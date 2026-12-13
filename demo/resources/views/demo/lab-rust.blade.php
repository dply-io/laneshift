{{-- Exported as a shell (demo:export-pages); the Rust lane serves it at /lane/rust/lab. --}}
@extends('layout')
@section('title','Rust lane lab')
@section('content')
<x-pb.page eyebrow="Lane lab" title="Rust lane lab" :lanes="['rust']" docs="/docs/login#api-tokens" docs-label="Sanctum tokens" next="/lane/go/round2" next-label="Go lane lab"
  :terms="['token' => 'A long secret string a program sends instead of a password.', 'rate limit' => 'A cap on how many calls one client may make in a time window.', 'request id' => 'A label stamped on one request, so every log line about it can be found.', 'maintenance mode' => '<code>php artisan down</code>: the site answers 503 until <code>up</code>.', 'feature flag' => 'A switch that turns something on without a deploy.']">
<x-slot:promise>Five things the Rust lane shares with Laravel: Sanctum tokens, one rate-limit counter, one request id across lanes, maintenance mode and feature flags. Every button calls the Rust lane through the proxy and shows the real answer.</x-slot:promise>

<x-steps>
<li><b>Log in</b><a href="/login">demo@example.com / password</a>, needed to mint tokens.</li>
<li><b>Press the buttons</b>Each panel shows the lane that answered, the status and the raw reply.</li>
</x-steps>
<div id="banner" class="flash" role="status" hidden>Feature flag <code>lane-banner</code> is ON. Rust read it from the shared Redis hash PHP writes.</div>
<p class="mut" id="me">checking session…</p>

<h2>Sanctum token auth</h2>
<p class="sec-sub">Mint a token (the same <code>personal_access_tokens</code> row <code>createToken()</code> writes), then call a protected route with <code>Authorization: Bearer id|token</code>. A cookie session wins over a token.</p>
<div class="row"><label for="abil">Abilities</label><select id="abil"><option value="read">read</option><option value="read,write">read, write</option><option value="*">* (everything)</option></select>
  <button id="mint">Mint token (needs login)</button><input id="tok" size="46" placeholder="id|token" aria-label="Bearer token"></div>
<div class="row"><button class="alt" data-need="read">GET /protected (needs read)</button><button class="alt" data-need="write">GET /protected (needs write)</button><button class="alt" id="noauth">…without any credentials</button><button class="alt" id="who">Who am I (cookie)</button></div>
<x-panel id="out-auth" title="/lane/rust/tokens · /protected · /whoami" />

<h2>Shared rate limit (5 per 30 s)</h2>
<p class="sec-sub">Same Redis keys as <code>Illuminate\Cache\RateLimiter</code>, so a PHP <code>RateLimiter::hit()</code> counts against the same limit.</p>
<div class="row"><button id="hit">Hit it</button><button class="alt" id="burst">Fire 7 in a row</button><button class="alt" id="clear">Reset</button></div>
<x-panel id="out-rl" title="/lane/rust/limited" />

<h2>One request id across lanes</h2>
<p class="sec-sub">The proxy tags each request with <code>X-Laneshift-Request-Id</code>; Rust adopts it, joins the W3C <code>traceparent</code> trace and logs a JSON line carrying the id.</p>
<div class="row"><input id="rid" size="26" placeholder="request id (optional)" aria-label="Request id"><input id="tp" size="58" value="00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01" aria-label="traceparent"><button id="trace">Send</button></div>
<x-panel id="out-tr" title="/lane/rust/trace" />

<h2>Maintenance mode</h2>
<p class="sec-sub">Run <code>php artisan down --secret=demo-bypass --retry=30</code> in <code>demo/</code>. The Rust lane then answers 503 with <code>Retry-After</code> like Laravel; this page and the status call stay reachable.</p>
<div class="row"><button id="mt">Check status</button><button class="alt" id="probe">Call /search (guarded route)</button></div>
<x-panel id="out-mt" title="/lane/rust/maintenance · /search" />

<h2>Shared feature flags</h2>
<p class="sec-sub">PHP owns the flags, lanes only read. Run <code>php artisan laneshift:flags set lane-banner true</code> (or <code>false</code>) in <code>demo/</code>, then press Refresh.</p>
<div class="row"><button id="fl">Refresh</button></div>
<x-panel id="out-fl" title="/lane/rust/flags" />
</x-pb.page>
@endsection
@push('scripts')<script>
(() => {
const $=s=>document.querySelector(s);
const call=(url,o)=>lane(url,o);
const hdrs=r=>Object.fromEntries(Object.entries(r.headers||{}).filter(([k])=>/^(x-rate|x-laneshift|retry|traceparent|refresh)/.test(k)));
const say=(id,r)=>show(id,{...r,body:JSON.stringify({headers:hdrs(r),body:r.data??r.body})});
async function me(){const r=await call('/lane/rust/session');
  if(r.data?.csrf_token)document.querySelector('meta[name=csrf-token]').content=r.data.csrf_token;
  $('#me').textContent=r.data?.authenticated?`Logged in as user #${r.data.user_id} (cookie session read by Rust).`:'Not logged in: log in (demo@example.com / password) to mint tokens.';}
async function banner(){const r=await call('/lane/rust/flags');$('#banner').hidden=!r.data?.banner;return r;}
$('#mint').onclick=async()=>{const abilities=$('#abil').value.split(',');
  const r=await call('/lane/rust/tokens',{method:'POST',json:{name:'lab '+abilities.join('+'),abilities}});
  if(r.data?.token)$('#tok').value=r.data.token;say('#out-auth',r);};
document.querySelectorAll('[data-need]').forEach(b=>b.onclick=async()=>say('#out-auth',await call('/lane/rust/protected?ability='+b.dataset.need,{headers:$('#tok').value?{Authorization:'Bearer '+$('#tok').value}:{}})));
$('#noauth').onclick=async()=>say('#out-auth',await call('/lane/rust/protected',{credentials:'omit'}));
$('#who').onclick=async()=>say('#out-auth',await call('/lane/rust/whoami'));
$('#hit').onclick=async()=>say('#out-rl',await call('/lane/rust/limited'));
$('#burst').onclick=async()=>{const rows=[];
  for(let i=1;i<=7;i++){const r=await call('/lane/rust/limited');rows.push(`<tr><td>${i}</td><td><span class="badge ${r.ok?'ok':'bad'}">${r.status}</span></td><td>${esc(r.headers?.['x-ratelimit-remaining']??'')}</td><td>${esc(r.headers?.['retry-after']??'')}</td></tr>`);}
  $('#out-rl').innerHTML=`<table><tr><th>#</th><th>status</th><th>X-RateLimit-Remaining</th><th>Retry-After</th></tr>${rows.join('')}</table>`;};
$('#clear').onclick=async()=>say('#out-rl',await call('/lane/rust/limited',{method:'DELETE'}));
$('#trace').onclick=async()=>{const h={};if($('#rid').value)h['X-Laneshift-Request-Id']=$('#rid').value;if($('#tp').value)h.traceparent=$('#tp').value;
  const r=await call('/lane/rust/trace',{headers:h}),id=r.headers?.['x-laneshift-request-id']||'';
  const logs=await call('/lane/rust/logs?request_id='+encodeURIComponent(id));say('#out-tr',r);
  $('#out-tr').insertAdjacentHTML('beforeend',`<p class="mut">JSON log lines Rust wrote for request id <code>${esc(id)}</code> (also in <code>demo/.run/rust.log</code>):</p><pre>${esc((logs.data?.logs||[]).map(l=>JSON.stringify(l)).join('\n'))}</pre>`);};
$('#mt').onclick=async()=>say('#out-mt',await call('/lane/rust/maintenance'));
$('#probe').onclick=async()=>say('#out-mt',await call('/search?q=a'));
$('#fl').onclick=async()=>say('#out-fl',await banner());
me().then(banner);
})();
</script>@endpush
