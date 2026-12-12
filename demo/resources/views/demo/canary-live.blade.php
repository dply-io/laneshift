@extends('layout')
@section('title','Live canary rollback')
@section('content')
<x-pb.page eyebrow="Safe releases" title="Live canary rollback" :lanes="['php','rust','go']" mod="pb-canary" docs="/docs/features/canary" docs-label="Canary rollouts" next="/demo/canary" next-label="Canary rollout"
  :terms="['canary' => 'A new version shown to a small slice of visitors first, like a canary in a coal mine: if it falls ill, you find out early.', 'stable / canary lane' => 'Stable is the version everyone gets today (<span class=\'badge php\'>php</span>). Canary is the new one on trial (<span class=\'badge go\'>go</span>).', '5xx' => 'Server error answers, status codes 500 to 599. Too many of them from the canary means it is unhealthy.', 'rollback' => 'Sending everyone back to the stable version. The proxy does this by itself when the error rate is too high.', 'Redis' => 'A shared notebook both PHP and the proxy can read. The slice size is written there, so changing it here changes it live.']">
<x-slot:promise><code>{{ $path }}</code> is normally answered by PHP (stable). The proxy sends a slice of visitors to the canary lane you pick (Go or Rust) instead. If the canary starts failing, the proxy sets the slice back to 0 by itself, and you can watch it happen.</x-slot:promise>
@unless ($canary)<p class="err">No canary route in <code>config/laneshift.php</code>.</p>@endunless

<x-steps>
<li><b>Choose the slice</b>Drag the slider and press Apply. Your lane writes the number to Redis; the proxy sees it within 2 seconds.</li>
<li><b>Send 40 visitors</b>Each request is one dot that lands in the lane that answered it.</li>
<li><b>Break the canary</b>Make the canary lane answer 500, send again, and watch the slice slide back to 0.</li>
</x-steps>

<h2>Choose the canary lane</h2>
<p class="sec-sub">PHP is always stable. Each canary lane has its own route and its own slice in Redis.</p>
<div class="row"><label for="cl">Canary lane</label><select id="cl" aria-label="Canary lane"><option value="go">go</option><option value="rust">rust</option>@if(config('laneshift.lanes.node'))<option value="node">node</option>@endif</select><span class="mut" id="clpath"></span></div>

<h2>Choose the slice</h2>
<p class="sec-sub">The bar shows what share of visitors goes to each lane right now.</p>
<div id="pb-split" data-pct="{{ $canary['percent'] ?? 20 }}"></div>
<div class="row"><input id="pct" type="range" min="0" max="100" value="{{ $canary['percent'] ?? 20 }}" style="flex:1;min-width:160px" aria-label="Canary percent"><span id="pctv" class="badge">{{ $canary['percent'] ?? 20 }}%</span><button id="apply">Apply (your lane writes Redis)</button></div>
<div class="mut" id="state">…</div>

<h2>Send 40 visitors</h2>
<p class="sec-sub">The lane is read from the <code>X-Laneshift-Canary</code> header of each answer.</p>
<div class="row"><button id="send">Send 40 requests</button><span id="msg" class="mut"></span></div>
<div class="lanecols">
  <div class="card"><span class="badge php">php (stable)</span><div id="nrust" style="font:600 28px var(--font-mono)">0</div><div class="bar"><i id="brust" style="background:var(--php)"></i></div></div>
  <div class="card"><span class="badge go" id="ccl">go (canary)</span><div id="ngo" style="font:600 28px var(--font-mono)">0</div><div class="bar"><i id="bgo" style="background:var(--go)"></i></div></div>
  <div class="card"><span class="badge bad">errors (5xx)</span><div id="nerr" style="font:600 28px var(--font-mono)">0</div></div>
</div>

<h2>Break the canary and watch the rollback</h2>
<p class="sec-sub">Once more than <b>{{ round(100 * ($canary['rollback']['max_error_rate'] ?? 0.3)) }}%</b> of at least <b>{{ $canary['rollback']['min_requests'] ?? 10 }}</b> canary requests fail within {{ $canary['rollback']['window_seconds'] ?? 60 }} s, the slice slides back to 0.</p>
<div class="row"><button id="fail" class="alt">Make the canary fail</button></div>
<div id="toast" class="card" hidden><span class="badge bad">rolled back</span> <span id="toasttext"></span></div>
<p class="pb-hint">Rule in <code>config/laneshift.php</code>: <code>max_error_rate {{ $canary['rollback']['max_error_rate'] ?? '0.3' }}</code>, <code>min_requests {{ $canary['rollback']['min_requests'] ?? 10 }}</code>.</p>

<h2>The proxy's own console</h2>
<p class="sec-sub">The same numbers, live, from the proxy itself.</p>
<iframe src="/__laneshift/console?token=demo" title="Laneshift live console" style="width:100%;height:700px;border:1px solid var(--border);border-radius:var(--radius);background:#08090a"></iframe>
<p class="mut">Full page: <a href="/__laneshift/console?token=demo" target="_blank" rel="noopener">/__laneshift/console</a>.</p>

<x-what>
<p>The proxy flips a coin for each visitor, weighted by the slice, and remembers the answer for them (sticky). The header <code>X-Laneshift-Canary</code> tells you which side you landed on.</p>
<p>Behind the scenes the proxy counts canary errors. Past the threshold it writes <code>percent = 0</code> to Redis and records the reason, which is what the red banner shows.</p>
</x-what>
</x-pb.page>
<style>.bar{height:6px;background:var(--secondary);border-radius:3px;margin-top:8px;overflow:hidden}.bar i{display:block;height:100%;width:0;transition:width .3s}</style>
@endsection
@push('scripts')<script>
const $=id=>document.getElementById(id), csrf=document.querySelector('meta[name=csrf-token]')?.content||'';
const H={'X-CSRF-TOKEN':csrf,'Content-Type':'application/json','X-Laneshift-Demo':'1'};
const PATHS=@json($paths), PCT=@json(array_map(fn($x)=>$x['percent'] ?? 20, array_filter($canaries)));
let CL=['rust','node'].includes(new URLSearchParams(location.search).get('lane'))?new URLSearchParams(location.search).get('lane'):'go';
let c={php:0,can:0,err:0}, failing=false;
const PATH=()=>PATHS[CL];
function pickLane(){$('cl').value=CL;$('clpath').innerHTML='route <code>'+PATH()+'</code>';
  $('ccl').className='badge '+CL;$('ccl').textContent=CL+' (canary)';$('fail').textContent='Make the '+CL+' canary fail';
  $('pct').value=PCT[CL]??20;$('pctv').textContent=$('pct').value+'%';$('pb-split')&&($('pb-split').dataset.pct=$('pct').value);
  c={php:0,can:0,err:0};failing=false;paint();state();}
$('cl').onchange=()=>{CL=$('cl').value;history.replaceState(null,'','?lane='+CL);pickLane();};
const paint=()=>{const t=(c.php+c.can)||1;$('nrust').textContent=c.php;$('ngo').textContent=c.can;$('nerr').textContent=c.err;
  $('brust').style.width=100*c.php/t+'%';$('bgo').style.width=100*c.can/t+'%';};
$('pct').oninput=()=>$('pctv').textContent=$('pct').value+'%';
const HERE=$('sb-lane').textContent.trim();
async function state(){const j=await (await fetch(`/lane/${HERE}/canary/state?path=${encodeURIComponent(PATH())}`,{cache:'no-store'})).json();
  const s=j.live&&j.live.percent!==null?j.live:null;
  $('state').innerHTML=s?`Redis <code>${j.key.slice(-40)}</code>: percent <b>${s.percent}</b>${s.rolled_back_at?` · <span style="color:var(--bad)">rolled back ${new Date(s.rolled_back_at*1000).toLocaleTimeString()}: ${s.reason||''}</span>`:''}`:'No Redis state yet: the proxy uses the config value.';
  if(s&&s.rolled_back_at){$('toast').hidden=false;$('toasttext').textContent=s.reason||'';$('pct').value=s.percent;$('pctv').textContent=s.percent+'%';}else $('toast').hidden=true;}
$('apply').onclick=async()=>{await fetch(`/lane/${HERE}/canary/set`,{method:'POST',headers:H,body:JSON.stringify({path:PATH(),percent:+$('pct').value})});
  $('msg').textContent='percent written; the proxy reads it within 2 s';state();};
$('send').onclick=async()=>{$('send').disabled=true;
  for(let i=0;i<40;i++){const r=await fetch(PATH()+'?i='+i,{cache:'no-store'});
    const l=r.headers.get('x-laneshift-lane');if(l===CL)c.can++;else if(l==='php')c.php++;if(r.status>=500)c.err++;paint();
    if(i%8===7)state();await new Promise(r=>setTimeout(r,60));}
  $('send').disabled=false;setTimeout(state,2500);};
$('fail').onclick=async()=>{failing=!failing;
  await fetch('/lane/'+CL+'/canary/failing?on='+(failing?1:0),{method:'POST',headers:H});
  $('fail').textContent=failing?CL+' canary is failing (click to heal)':'Make the '+CL+' canary fail';
  $('msg').textContent=failing?'now send requests: '+CL+' answers 500, the proxy rolls back':'';};
pickLane();setInterval(state,3000);
</script>@endpush
