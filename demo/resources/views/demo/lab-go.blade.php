{{-- Exported as a shell (demo:export-pages); the Go lane serves it at /lane/go/round2. --}}
@extends('layout')
@section('title','Go lane lab')
@section('content')
<x-pb.page eyebrow="Lane lab" title="Go lane lab" :lanes="['go']" docs="/docs/login#api-tokens" docs-label="Sanctum tokens" next="/lane/rust/lab" next-label="Rust lane lab"
  :terms="['token' => 'A long secret string a program sends instead of a password.', 'rate limit' => 'A cap on how many calls one client may make in a time window.', 'request id' => 'A label stamped on one request, so every log line about it can be found.', 'feature flag' => 'A switch that turns something on without a deploy.', 'maintenance mode' => 'The site answers 503 until it is brought back up.']">
<x-slot:promise>Every button calls the Go lane and shows its raw answer. State is shared with Laravel through Redis, the database and storage. Sanctum tokens need the shop login (<a href="/login">demo@example.com / password</a>).</x-slot:promise>

<h2>Rate limiting</h2>
<p class="sec-sub">5 hits per minute per client under the limiter name <code>demo</code>: the same Redis key <code>throttle:demo</code> uses, so Laravel and Go drain one bucket.</p>
<div class="row"><button data-call="GET /lane/go/rate-limit" data-out="rl">Hit it</button><button class="alt" data-call="POST /lane/go/rate-limit/reset" data-out="rl">Reset counter</button></div>
<x-panel id="rl" title="/lane/go/rate-limit" hint="press “Hit it” six times" />

<h2>Sanctum tokens</h2>
<p class="sec-sub">Mint a token for the logged-in user (a <code>personal_access_tokens</code> row Laravel can read), then call a protected route with it.</p>
<div class="row"><label for="abil">Abilities</label><input id="abil" value="read" size="18"><button id="mint">Create token</button><button class="alt" id="callme">GET /me</button><button class="alt" id="callexp">GET /me/export (needs “export”)</button></div>
<x-panel id="tok" title="/lane/go/tokens · /me" hint="log in first, then create a token" />

<h2>Tracing</h2>
<p class="sec-sub">Each request gets <code>X-Laneshift-Request-Id</code> and a W3C <code>traceparent</code> (a child span when you send one).</p>
<div class="row"><button id="trace">GET /trace</button><button class="alt" id="tracein">GET /trace with a traceparent</button><button class="alt" id="logs">Show last log lines</button></div>
<x-panel id="tr" title="/lane/go/trace · /logs" />

<h2>Feature flags</h2>
<p class="sec-sub">Flags are the cache entries <code>laneshift:feature:&lt;name&gt;</code>. Percentage rollouts use <code>crc32(name:user) % 100</code>, identical in PHP.</p>
<div class="row"><label for="fname">Flag</label><input id="fname" value="new-checkout" size="16"><label for="fpct">Percent</label><input id="fpct" type="number" min="0" max="100" value="50" style="width:6em"><button id="fon">Enable</button><button class="alt" id="foff">Disable</button><button class="alt" id="flist">Refresh</button></div>
<x-panel id="ft" title="/lane/go/features" />

<h2>Maintenance mode <span class="badge" id="mpill">…</span></h2>
<p class="sec-sub">Writes (or removes) Laravel's <code>storage/framework/down</code> with secret <code>letmein</code>. While down, the PHP shop and Go routes like <code>/lane/go/products</code> answer 503; this page stays reachable. Visit <code>/letmein</code> for the bypass cookie.</p>
<div class="row"><button id="mdown">Go down</button><button class="alt" id="mup">Bring back up</button><button class="alt" id="mprobe">Probe /lane/go/products</button></div>
<x-panel id="mt" title="/lane/go/maintenance" />
</x-pb.page>
@endsection
@push('scripts')<script>
(() => {
const $=id=>document.getElementById(id);
const hdrs=r=>Object.fromEntries(Object.entries(r.headers||{}).filter(([k])=>/^(x-rate|x-laneshift|retry|traceparent|refresh)/.test(k)));
async function call(method,url,id,json,headers={}){
  const r=await lane(url,{method,json,headers:{...(method==='POST'?{'X-Laneshift-Demo':'1'}:{}),...headers}});
  show('#'+id,{...r,body:JSON.stringify({headers:hdrs(r),body:r.data??r.body})});return r;}
document.querySelectorAll('[data-call]').forEach(b=>b.onclick=()=>{const [m,u]=b.dataset.call.split(' ');call(m,u,b.dataset.out);});
let token='';
$('mint').onclick=async()=>{const r=await call('POST','/lane/go/tokens','tok',{abilities:$('abil').value.split(',').map(s=>s.trim()).filter(Boolean)});if(r.data?.token)token=r.data.token;};
const withTok=u=>call('GET',u,'tok',undefined,token?{Authorization:'Bearer '+token}:{});
$('callme').onclick=()=>withTok('/lane/go/me');
$('callexp').onclick=()=>withTok('/lane/go/me/export');
$('trace').onclick=()=>call('GET','/lane/go/trace','tr');
$('tracein').onclick=()=>{const hex=n=>[...crypto.getRandomValues(new Uint8Array(n))].map(b=>b.toString(16).padStart(2,'0')).join('');call('GET','/lane/go/trace','tr',undefined,{traceparent:`00-${hex(16)}-${hex(8)}-01`});};
$('logs').onclick=()=>call('GET','/lane/go/logs','tr');
const flag=en=>call('POST','/lane/go/features','ft',{name:$('fname').value,enabled:en,percentage:+$('fpct').value});
$('fon').onclick=()=>flag(true);$('foff').onclick=()=>flag(false);
const flist=()=>call('GET','/lane/go/features','ft');$('flist').onclick=flist;
const mstate=async(method,url)=>{const r=await call(method,url,'mt');if(r.data&&'down' in r.data){$('mpill').textContent=r.data.down?'down':'up';$('mpill').className='badge '+(r.data.down?'bad':'ok');}};
$('mdown').onclick=()=>mstate('POST','/lane/go/maintenance/down');
$('mup').onclick=()=>mstate('POST','/lane/go/maintenance/up');
$('mprobe').onclick=()=>call('GET','/lane/go/products?limit=1','mt');
fetch('/lane/go/session').then(r=>r.json()).then(d=>{if(d.csrf_token)document.querySelector('meta[name=csrf-token]').content=d.csrf_token;});
mstate('GET','/lane/go/maintenance');flist();
})();
</script>@endpush
