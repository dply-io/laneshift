@extends('layout')
@section('title','Doctor')
@section('content')
<x-demo-page eyebrow="Ops" title="Doctor: one command checks everything" lanes="php,rust,go" terms="lane,proxy" docs="/docs/operate#doctor" docs-label="The doctor command" next="/demo/bench" next-label="Bench">
<x-slot:promise>Run <code>php artisan laneshift:doctor</code> and it tells you whether config, keys, sessions, each lane and the proxy rules are healthy. This page ran it just now.</x-slot:promise>

@include('demo.partials.pin-note', ['why' => 'the doctor result below is artisan output (/demo/doctor/data). The page itself is served by your lane.'])
<x-steps>
<li><b>Read the badge</b>Green “exit code 0” means every check passed.</li>
<li><b>Scan the lines</b>Each line names one check: config, APP_KEY, session driver, table columns, lane health, proxy rules.</li>
<li><b>Reload</b>Stop a lane in another terminal, reload this page, and the matching line turns red.</li>
</x-steps>

<h2>Result, run just now by <span class="badge php">php</span></h2>
<div id="doctor-data" class="card mut">running <code>laneshift:doctor</code>…</div>

<x-what title="Why it exists">
<p>With three lanes and a proxy, “it does not work” can mean many things. The doctor checks the shared pieces (the app key, the session store) and then asks each lane for its health, so the first failing line points at the cause.</p>
</x-what>
<x-lane-views id="lv" path="" title="Ask every lane" />
</x-demo-page>
@endsection
@push('scripts')<script>
fetch('/demo/doctor/data',{credentials:'same-origin'}).then(async r=>{const el=document.getElementById('doctor-data');el.className='';el.innerHTML=r.ok?await r.text():`<p class="err">HTTP ${r.status}</p>`;});
</script>@endpush
