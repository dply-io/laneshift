@extends('layout')
@section('title','Search lane')
@section('content')
<x-demo-page eyebrow="Routing" title="Search, in every lane" lanes="php,rust,go" terms="lane,proxy" docs="/docs/features/route-map" docs-label="How a route picks its lane" next="/demo/export" next-label="Export, answered by Go">
<x-slot:promise>Type a word. The same database query runs twice, once in a Rust lane and once in plain Laravel, so you can compare the answers and the speed.</x-slot:promise>

<x-steps>
<li><b>Search</b>Press the button with the word “lamp”, or type your own (try “mug”, “clock”, “wool”).</li>
<li><b>Watch the rail</b>The dot in the diagram above is your request: browser, proxy, then the lane that answered.</li>
<li><b>Compare</b>Both panels should list the same products. The timings show the cost of each lane.</li>
</x-steps>

<h2>Run a search</h2>
<p class="sec-sub"><code>/search</code> is mapped to the Rust lane in the route map. <code>/lane/go/search</code> forces Go and <code>/lane/php/search</code> forces the same query through Eloquent.</p>
<div class="row"><input id="q" value="lamp" aria-label="Query"> <button id="go">Search</button></div>
<div class="lanecols">
  <x-panel id="rust" title="GET /search?q=…  (mapped to Rust)" />
  <x-panel id="golane" title="GET /lane/go/search?q=…  (same query, Go)" />
  <x-panel id="php" title="GET /lane/php/search?q=…  (same query, Eloquent)" />
  @if(config('laneshift.lanes.node'))<x-panel id="nodelane" title="GET /lane/node/search?q=…  (same query, AdonisJS)" />@endif
</div>
<p id="cmp-line" class="mut" aria-live="polite"></p>

<x-what>
<p>Your browser asked one address, <code>/search</code>. The proxy looked it up in the route map, found a Rust entry, and handed the request over. The second panel used a path that forces PHP, so you can see both lanes work on identical data.</p>
<p>Look at <b>lane</b> in the header chips of each panel. That header is set by the proxy from the route it really forwarded to, so it is proof, not a label we typed.</p>
</x-what>
</x-demo-page>
@endsection
@push('scripts')<script>
async function run(){const q=encodeURIComponent(document.getElementById('q').value);
 const [a,g,b]=await Promise.all([lane('/search?q='+q),lane('/lane/go/search?q='+q),lane('/lane/php/search?q='+q)]); show('#rust',a); show('#golane',g); show('#php',b); if(document.getElementById('nodelane')) show('#nodelane',await lane('/lane/node/search?q='+q));
 document.getElementById('cmp-line').innerHTML=`Rust ${a.ms.toFixed(1)} ms · Go ${g.ms.toFixed(1)} ms · PHP ${b.ms.toFixed(1)} ms (round trip from this browser, one request each, not a benchmark)`;}
document.getElementById('go').onclick=run; run();
</script>@endpush
