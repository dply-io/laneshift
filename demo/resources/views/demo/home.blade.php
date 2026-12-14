@extends('layout')
@section('title','Demo hub')
@section('content')
@php
  $routes = config('laneshift.routes'); $m = \App\Support\DemoMenu::data();
  $byKey = collect($m['pages'])->keyBy('key'); $groups = collect($m['groups']);
  $ico = fn ($k) => \App\Support\DemoMenu::icon($k);
@endphp
<link rel="stylesheet" href="/shared/demo-iso.css"><link rel="stylesheet" href="/shared/demo-menu.css"><link rel="stylesheet" href="/demo/hub.css">
<section class="hub-hero">
  <div class="hub-copy">
    <p class="prompt"><b>$</b> php artisan laneshift:proxy</p>
    <h1>Pick a demo.<br><em>Watch a lane answer.</em></h1>
    <p class="lead">One ordinary Laravel shop, three languages behind one domain. A small proxy sends <code>/search</code> to <span class="badge rust">rust</span>, <code>/export</code> to <span class="badge go">go</span> and everything else to <span class="badge php">php</span>. Every page below calls the real services on this domain and shows which lane replied, and how fast.</p>
    <div class="row"><a class="btn" href="{{ $byKey['routes']['href'] }}">Start with the route map</a><a class="btn alt" href="#all">Browse all {{ count($m['pages']) }} demos</a><a class="btn alt" href="/docs/">Read the docs</a></div>
    <p class="mut">Demo login: <code>demo@example.com</code> / <code>password</code></p>
  </div>
  <div class="hub-art" aria-hidden="true"><svg class="iso lh" viewBox="120 14 700 290">{!! \App\Support\DemoMenu::hero() !!}</svg></div>
</section>

<h2 id="start">Start here</h2>
<p class="hub-sub">Five stops, about ten minutes. Each one builds on the last.</p>
<ol class="hub-path">
@foreach ($m['start'] as $n => $k) @continue(! isset($byKey[$k])) @php $p = $byKey[$k]; @endphp
  <li class="rv" style="--c:var(--lane-{{ $p['lanes'][0] }});--n:{{ $n }}"><a href="{{ $p['href'] }}"><span class="hub-step">{{ $n + 1 }}</span>{!! $ico($k) !!}<b>{{ $p['title'] }}</b><small>{{ $p['see'] }}</small></a></li>
@endforeach
</ol>

<h2 id="all">All demos</h2>
<div class="hub-bar">
  <label class="hub-search"><span class="sr-only">Filter demos</span><input id="hub-q" type="search" autocomplete="off" spellcheck="false" placeholder="Filter: cache, rust, upload, 422…" aria-controls="hub-list"><kbd title="Press / to search">/</kbd></label>
  <div class="hub-lanes" role="group" aria-label="Filter by lane"><button type="button" class="alt" data-lane="" aria-pressed="true">all</button>@foreach (['php','rust','go'] as $l)<button type="button" class="alt {{ $l }}" data-lane="{{ $l }}" aria-pressed="false">{{ $l }}</button>@endforeach</div>
  <span class="hub-count mut" id="hub-count" role="status" aria-live="polite">{{ count($m['pages']) }} demos</span>
</div>
<div id="hub-list">
@foreach ($groups as $g) @php $ps = collect($m['pages'])->where('group', $g['key']); @endphp @continue($ps->isEmpty())
<section class="hub-group" id="g-{{ $g['key'] }}" data-group>
  <h3 class="hub-gh">{{ $g['label'] }} <small>{{ $g['blurb'] }}</small></h3>
  <div class="hub-grid">
  @foreach ($ps as $p)
    <article class="hub-card rv" style="--c:var(--lane-{{ $p['lanes'][0] }})" data-lanes="{{ implode(' ', $p['lanes']) }}" data-text="{{ strtolower($p['title'].' '.$p['desc'].' '.$p['see'].' '.implode(' ', $p['lanes']).' '.$g['label']) }}">
      <a class="hub-main" href="{{ $p['href'] }}">{!! $ico($p['key']) !!}<span><b>{{ $p['title'] }}</b><small>{{ $p['see'] }}</small></span></a>
      <div class="hub-meta">
        @foreach ($p['lanes'] as $l)@if (isset($p['variants'][$l]))<a class="badge {{ $l }}" href="{{ $p['variants'][$l] }}" title="Open the {{ $l }} version">{{ $l }}</a>@else<span class="badge {{ $l }}">{{ $l }}</span>@endif @endforeach
        @isset ($p['docs'])<a class="hub-docs" href="/docs/{{ $p['docs'] }}">Docs <i aria-hidden="true">→</i></a>@endisset
      </div>
    </article>
  @endforeach
  </div>
</section>
@endforeach
<p class="hub-none mut" id="hub-none" hidden>No demo matches. Try a lane name (rust, go, php) or a feature (cache, session, upload).</p>
</div>

<h2>Route a request</h2>
<p class="hub-sub">The table is the app's real <code>config/laneshift.php</code>. Type a path: it predicts the lane, then a real request confirms it.</p>
<div class="wire-box" id="hero" aria-label="Live route table: type a path to see which lane it goes to">
  <div class="wire-head"><span class="dots" aria-hidden="true"><i></i><i></i><i></i></span><span>config/laneshift.php</span><span class="t"><span class="badge live">live</span></span></div>
  <div class="wire-body">
    <table class="rt" id="rt"><tbody>
    @foreach ($routes as $i => $r)
      <tr class="{{ $r['lane'] }}" data-i="{{ $i }}"><td class="n">{{ $i + 1 }}</td><td><code>{{ $r['path'] }}</code></td><td class="mut">{{ implode(',', $r['methods'] ?? ['*']) }}{{ ($r['shadow'] ?? false) ? ' · shadow' : '' }}</td><td><span class="badge {{ $r['lane'] }}">{{ $r['lane'] }}</span></td></tr>
    @endforeach
      <tr class="php" data-i="fallback"><td class="n">∗</td><td><code>everything else</code></td><td class="mut">*</td><td><span class="badge php">php</span></td></tr>
    </tbody></table>
    <div class="pipe" id="pipe" aria-hidden="true"><svg preserveAspectRatio="none"></svg></div>
  </div>
  <div class="dests" id="dests" aria-hidden="true">
    <div class="dest php" data-lane="php"><b>php</b>laravel</div>
    <div class="dest rust" data-lane="rust"><b>rust</b>:7001</div>
    <div class="dest go" data-lane="go"><b>go</b>:7002</div>
  </div>
  <form class="pg" id="pg" autocomplete="off">
    <label for="pg-path">GET</label><input id="pg-path" value="/search?q=lamp" spellcheck="false" aria-describedby="pg-res">
    <button type="submit">send</button>
    <div class="res" id="pg-res" role="status" aria-live="polite">Type a path. The table predicts the lane; then a real request confirms it.</div>
  </form>
</div>
@endsection
@push('scripts')
<script>window.LANESHIFT_ROUTES = @json($routes);</script>
<script src="/demo/hero.js"></script>
<script src="/demo/hub.js" defer></script>
@endpush
