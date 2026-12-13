@extends('layout')
@section('title','Response cache')
@section('content')
<x-pb.page eyebrow="Caching" title="Response cache" :lanes="['php','rust','go']" mod="pb-cache" docs="/docs/reference/laravel-features#response-cache" docs-label="Response cache" next="/demo/canary-live" next-label="Live canary rollback"
  :terms="['cache' => 'A saved copy of an answer, so the same question is not worked out twice.', 'HIT / MISS' => 'HIT: the proxy answered from its saved copy. MISS: it had none, so PHP did the work.', 'TTL' => 'Time to live: how long a saved copy is kept. Here, 60 seconds.', 'tag' => 'A label on saved copies (here <code>products</code>) so you can throw away a whole group at once.']">
<x-slot:promise>The proxy remembers the product catalog for 60 seconds, so PHP is only asked once. Change a price and the memory is wiped on purpose: the next request is fresh again.</x-slot:promise>

<x-steps>
<li><b>Ask for the catalog</b>The first request is a <code>MISS</code>: PHP builds the answer.</li>
<li><b>Ask again</b>Now it is a <code>HIT</code>: the proxy answers alone and <code>generated_at</code> does not change.</li>
<li><b>Change a price</b>PHP forgets the <code>products</code> tag, so the next ask is a <code>MISS</code> again.</li>
</x-steps>

<h2>Pick the lane that answers</h2>
<p class="sec-sub">PHP, Rust and Go each tag their own cacheable answer; the proxy caches all three the same way, and each lane forgets its own tag with its own library.</p>
<div class="row"><label for="rl">Lane</label><select id="rl" aria-label="Lane"><option value="php">php</option><option value="rust">rust</option><option value="go">go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option value="{{ $l }}">{{ $l }}</option>@endforeach</select></div>

<h2>Ask for the catalog</h2>
<p class="sec-sub">The card below flips with every answer, and the bar counts down the 60 seconds a saved copy lives.</p>
<div class="row"><button id="get">GET catalog</button><button class="alt" onclick="get.click()">GET catalog again</button></div>
<div class="pb-cachecard" aria-live="polite"><div id="pb-flip" class="pb-flipcard" data-s="none"><b>—</b><span>not asked yet</span></div>
  <div class="pb-ttl" title="time left on the saved copy"><i id="pb-ttl"></i><span id="pb-ttl-t">no saved copy</span></div></div>
<x-panel id="cat" title="GET /demo/rcache/catalog" hint="not fetched yet" />

<h2>Change a price, and the cache forgets</h2>
<p class="sec-sub">PHP changes one price, then calls <code>Laneshift\Cache::forgetTag('products')</code>. Rust and Go call their own <code>ForgetTag</code> on <code>demo-tagged-*</code>. Every saved copy with that tag is thrown away.</p>
<div class="row"><button id="upd" class="alt">Forget the tag</button></div>
<x-panel id="upd-out" title="POST /demo/rcache/product" hint="not called yet" />
<p class="pb-hint">Terminal version: <code>php artisan laneshift:cache:forget --tag=products</code> or <code>--all</code>.</p>

<x-what>
<p>The proxy keeps its own saved copy of the catalog answer. While the copy is fresh it never bothers PHP, which is why a HIT is so quick. The header <code>X-Laneshift-Cache</code> says which of the two happened.</p>
<p>If the card says <code>BYPASS</code>, the proxy chose not to save the answer (PHP marked it <code>Cache-Control: private</code>), so every request goes to PHP.</p>
</x-what>
</x-pb.page>
@endsection
@push('scripts')<script>
const LN={php:{get:'/demo/rcache/catalog',forget:'/demo/rcache/product',tag:'products'},rust:{get:'/lane/rust/tagged',forget:'/lane/rust/tagged/forget',tag:'demo-tagged-rust'},go:{get:'/lane/go/tagged',forget:'/lane/go/tagged/forget',tag:'demo-tagged'},node:{get:'/lane/node/tagged',forget:'/lane/node/tagged/forget',tag:'demo-tagged'},rails:{get:'/lane/rails/tagged',forget:'/lane/rails/tagged/forget',tag:'demo-tagged'}};
const cur=()=>LN[rl.value];
const q=new URLSearchParams(location.search).get('lane');if(LN[q])rl.value=q;
rl.onchange=()=>{history.replaceState(null,'','?lane='+rl.value);cat.innerHTML='<span class="mut">GET '+cur().get+': not fetched yet</span>';upd.textContent=rl.value==='php'?'Update a product price (PHP calls forgetTag)':'Forget tag '+cur().tag;};
rl.onchange();
get.onclick=async()=>{const t=performance.now();const res=await fetch(cur().get,{headers:{Accept:'application/json'}});const body=await res.text();const ms=performance.now()-t;
 const c=res.headers.get('X-Laneshift-Cache')||'(none: proxy cache not active)';
 cat.innerHTML=`<div class="who"><span class="badge ${c==='HIT'?'ok':'bad'}">${esc(c)}</span> ${c==='HIT'?'<span class="badge">served from the proxy cache</span> ':''}${badge(res.headers.get('X-Laneshift-Lane')||'?')} <span class="ms">${ms.toFixed(1)} ms</span></div><pre data-hl="json"></pre>`;
 cat.querySelector('pre').textContent=JSON.stringify(JSON.parse(body),null,2);};
upd.onclick=async()=>{const l=cur();show('#upd-out',await lane(l.forget,{method:'POST',json:{},headers:{'X-Laneshift-Demo':'1'}}),`<span class="mut">tag ${esc(l.tag)} forgotten</span>`);};
</script>@endpush
