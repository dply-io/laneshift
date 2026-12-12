<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="csrf-token" content="{{ csrf_token() }}">
<meta name="color-scheme" content="dark light">
<title>@yield('title', 'Laneshift demo shop') · laneshift</title>
<script>document.documentElement.classList.add('js');try{var t=localStorage.getItem('vitepress-theme-appearance');if(t==='light'||t==='dark')document.documentElement.dataset.theme=t}catch(e){}</script>
<link rel="stylesheet" href="/demo/demo.css">
<link rel="stylesheet" href="/shared/header.css">
<link rel="stylesheet" href="/shared/highlight.css">
</head>
<body{!! request()->is('demo/home', 'login') ? ' class="no-crumb"' : '' !!}>
@use('App\Support\Lane')
@php
  $lane = Lane::current(); $sw = Lane::switchPath();
@endphp
<a class="skip" href="#main">Skip to content</a>
@php
  [$head, $rest] = explode('<!--acct-->', file_get_contents(base_path('../site/public/shared/header.html')), 2);
  $tail = explode('<!--/acct-->', $rest, 2)[1];
@endphp
{!! $head !!}@include('account'){!! $tail !!}<main id="main">
@if (session('status'))<div class="flash" role="status">{{ session('status') }}</div>@endif
@yield('content')
</main>
<footer class="statusbar" role="status" aria-label="Lane and timing">
  <div class="statusbar-in">
    <span title="Lane that rendered this page"><span class="badge {{ $lane }}" id="sb-lane">{{ $lane }}</span> <span class="hide-s">built this page</span></span>
    @if ($sw !== null)
    <span class="pills" role="group" aria-label="Render this page with"><span class="hide-s mut">switch to</span>@foreach (['php','rust','go','rails'] as $l)<a class="pill {{ $l }}" data-lane="{{ $l }}" href="/lane/{{ $l }}{{ $sw }}" @if ($l === $lane) aria-current="true" @endif>{{ $l }}</a>@endforeach</span>
    @endif
    <span title="Time until the first byte of this page arrived: proxy hop plus the lane building the page">first byte <b class="ms" id="sb-ttfb">…</b></span>
    <span class="hide-s" title="Time until the page and all its files finished loading">fully loaded <b class="ms" id="sb-load">…</b></span>
    @if ($sw !== null)
    <span class="hide-s" id="sb-hist" title="Your last 5 loads of this page per lane: first byte (server render)"></span>
    <button type="button" class="alt cmp-btn" id="sb-help" aria-expanded="false" aria-controls="sb-explain" title="What do these numbers mean?">?</button>
    <button type="button" class="alt cmp-btn" id="cmp-btn" aria-expanded="false" aria-controls="cmp">Compare</button>
    @endif
    <span id="sb-last" class="push" aria-live="polite"><span class="mut">no lane calls yet</span></span>
    <span class="hide-s"><kbd>t</kbd> theme</span>
  </div>
  @if ($sw !== null)
  <div class="cmp" id="cmp" hidden data-path="{{ $sw }}">
    <div class="cmp-head"><b>Same page, every lane</b> <span class="mut">fetched 3 warm-up + 20 timed times per lane from this browser; dev machine, includes proxy hop; no caching</span></div>
    <div class="cmp-body" id="cmp-body"><span class="mut">press Compare</span></div>
  </div>
  @endif
  <div class="sb-explain" id="sb-explain" hidden>
    <b>Reading the bar</b>
    <dl>
      <dt><span class="badge php">lane</span> built this page</dt><dd>Which lane rendered the HTML you are looking at. Use <i>switch to</i> to render the same page with another lane.</dd>
      <dt>first byte</dt><dd>Milliseconds from your browser asking for this page until the first byte came back (proxy hop + the lane building the page).</dd>
      <dt>fully loaded</dt><dd>Milliseconds until the page and its CSS, JS and images had all finished.</dd>
      <dt>php 17 <i>(14)</i> 33 <i>(22)</i> …</dt><dd>Your last 5 loads of this page with that lane, oldest first. The big number is the first byte; the small one in brackets is how long the lane itself spent rendering (the <code>Server-Timing: render</code> header). The gap between them is the network and the proxy. A dash means that lane has not been tried yet: click its pill.</dd>
      <dt>last call</dt><dd>The most recent API request this page made: which lane answered it and how long it took.</dd>
    </dl>
  </div>
</footer>
<script src="/demo/demo.js"></script>
<script src="/shared/header.js" defer></script>
<script src="/shared/highlight.js" defer></script>
@stack('scripts')
</body></html>
