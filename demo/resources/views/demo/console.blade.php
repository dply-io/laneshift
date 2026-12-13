@extends('layout')
@section('title','Live console')
@section('content')
<x-pb.page eyebrow="Operations" title="Live console" :lanes="['php','rust','go']" mod="pb-console" docs="/docs/operate#console" docs-label="The live console" next="/demo/bench" next-label="Benchmarks"
  :terms="['console' => 'A page the proxy serves about itself: traffic, lane health and routes, updating live.', 'loopback only' => 'It answers only to requests from this same machine (or with a secret token), so strangers cannot read it.', 'stats' => 'The JSON numbers behind the console: counts, speeds and errors per lane.']">
<x-slot:promise>The proxy has a window onto itself. Print the same numbers it shows in the browser, in a terminal-style table, or fetch the raw JSON behind them.</x-slot:promise>
<x-steps>
<li><b>Make some traffic</b>Visit a few other demo pages first so there is something to count.</li>
<li><b>Run the terminal view</b>This is <code>laneshift:top --once</code>, the same numbers as a table.</li>
<li><b>Read the raw JSON</b>The console page is just a picture of this.</li>
</x-steps>
<h2>Terminal view</h2>
<p class="sec-sub">The proxy serves its console at <a href="/__laneshift/console?token=demo">/__laneshift/console</a> and the JSON behind it at <code>/__laneshift/stats</code>. <code>php artisan laneshift:top</code> prints the same numbers.</p>
<div class="row"><button id="topbtn">Run <code>laneshift:top --once</code></button></div>
<div id="top-out" class="card out"><span class="mut">not run yet</span></div>
<h2>Raw JSON</h2>
<div class="row"><button id="jsonbtn" class="alt">GET /__laneshift/stats</button></div>
<div id="json-out" class="card out"></div>
<x-what>
<p>The proxy counts every request as it passes through and keeps the totals in memory. Asking for <code>/__laneshift/stats</code> reads those totals; the table and the console page are two ways of drawing the same answer.</p>
</x-what>
<x-lane-views id="lv" path="" title="Ask every lane" />
</x-pb.page>
@endsection
@push('scripts')<script>
topbtn.onclick=async()=>{const r=await lane('/demo/console/top');show('#top-out',r,'');document.querySelector('#top-out pre').textContent=r.data.output;};
jsonbtn.onclick=async()=>show('#json-out',{...await lane('/__laneshift/stats',{headers:{Authorization:'Bearer demo'}}),lane:'proxy'});
</script>@endpush
