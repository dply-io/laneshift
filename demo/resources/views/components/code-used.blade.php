{{-- "Code used": the real handlers (PHP, Rust, Go tabs, like the docs' code groups), the route rule that sent the request there, file and line range.
     Cut from the real files by App\Support\DemoCode from config/demo-code.php. Default page = /demo/<key>; <x-code-used page="shop"/> for the others. --}}
@props(['page' => null])
@php
  $page ??= request()->segment(1) === 'demo' ? request()->segment(2) : request()->segment(1);
  $examples = \App\Support\DemoCode::page((string) $page);
@endphp
@if ($examples)
<link rel="stylesheet" href="/demo/code.css">
<section class="code-used" aria-labelledby="cu-h-{{ $page }}">
  <h2 id="cu-h-{{ $page }}">Code used</h2>
  <p class="sec-sub">The real handlers behind this page, cut from the files in this repository as the page loads, with the route-map rule that sends the request to that lane.</p>
  @foreach ($examples as $n => $ex)
  @php $first = array_key_first($ex['lanes']); $g = 'cu-'.$page.'-'.$n; @endphp
  <h3>{{ $ex['title'] }}</h3>
  <div class="vp-code-group cu" data-lane="{{ $first }}">
    @foreach ($ex['lanes'] as $lane => $d)<input type="radio" class="cu-in cu-{{ $lane }}" name="{{ $g }}" id="{{ $g }}-{{ $lane }}" @checked($lane === $first)>@endforeach
    <div class="tabs">@foreach ($ex['lanes'] as $lane => $d)<label for="{{ $g }}-{{ $lane }}" data-lane="{{ $lane }}">{{ $lane === 'php' ? 'PHP' : ucfirst($lane) }}</label>@endforeach</div>
    <div class="blocks">
      @foreach ($ex['lanes'] as $lane => $d)
      <div class="cu-pane cu-pane-{{ $lane }}">
        @if ($d['error'])
          <p class="err">Snippet missing: {{ $d['error'] }}</p>
        @else
          <p class="cu-h">Route rule <span class="mut">{{ $ex['method'] }} {{ $d['path'] }} &middot; {{ $d['rule']['at'] }}</span></p>
          <pre data-hl="php"><code>{{ $d['rule']['text'] }}</code></pre>
          <p class="cu-h">Handler <span class="mut">{{ $d['code']['file'] }}:{{ $d['code']['start'] }}-{{ $d['code']['end'] }}</span></p>
          <pre data-hl="{{ $lane }}"><code>{{ $d['code']['code'] }}</code></pre>
        @endif
      </div>
      @endforeach
    </div>
  </div>
  @endforeach
</section>
@endif
