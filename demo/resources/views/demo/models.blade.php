@extends('layout')
@section('title','Model import')
@section('content')
<x-demo-page eyebrow="State" title="Your models, in Rust and Go" lanes="php,rust,go" terms="lane,models" docs="/docs/features/models" docs-label="Model import" next="/demo/shadow" next-label="Shadow requests">
<x-slot:promise>One command reads your Eloquent models and database tables and writes typed Rust and Go structs, so every lane reads the same data the same way.</x-slot:promise>

<x-steps>
<li><b>See the live reads</b>Three panels ask the same question (first 3 products) of PHP, Rust and Go.</li>
<li><b>Compare the shapes</b>Names and prices should match in every panel.</li>
<li><b>Read the generated code</b>Scroll to the files below: that is what <code>laneshift:models</code> wrote.</li>
</x-steps>

<h2>Same query, three lanes</h2>
<div class="lanecols">
@foreach (['php'=>'Eloquent (PHP)','rust'=>'Rust, generated sqlx structs','go'=>'Go, generated structs', ...(config('laneshift.lanes.rails') ? ['rails'=>'Active Record (Rails)'] : [])] as $l=>$t)
<x-panel id="p-{{ $l }}" title="{{ $t }}" data-lane="{{ $l }}" hint="loading…" />
@endforeach
</div>

<h2>The generated files</h2>
<p class="sec-sub">Written by <code>php artisan laneshift:models</code>. You never edit these by hand.</p>
@foreach ($generated as $name=>$code)
<h3>{{ $name }}</h3>
@if ($code)<details class="raw" open><summary>source</summary><pre data-hl>{{ $code }}</pre></details>@else<p class="err">Not generated yet: run <code>php artisan laneshift:models</code> (run.sh does this).</p>@endif
@endforeach

<x-what>
<p>The structs are built from your real schema, so a column type change in a migration changes the Rust and Go types the next time you run the command. A mismatch becomes a compile error, not a runtime surprise.</p>
</x-what>
</x-demo-page>
@endsection
@push('scripts')<script>for(const l of @json(\App\Support\Lane::all())) if(document.getElementById('p-'+l)) lane(`/lane/${l}/products?limit=3`).then(r=>show('#p-'+l,r));</script>@endpush
