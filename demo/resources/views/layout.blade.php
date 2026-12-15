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
    <span title="The lane that rendered this page"><span class="badge php" id="sb-lane">php</span> <span class="hide-s">built this page</span></span>
    <span title="Time until the first byte of this page arrived: proxy hop plus the lane building the page">first byte <b class="ms" id="sb-ttfb">…</b></span>
    <span class="hide-s" title="Time until the page and all its files finished loading">fully loaded <b class="ms" id="sb-load">…</b></span>
    <button type="button" class="alt cmp-btn" id="sb-help" aria-expanded="false" aria-controls="sb-explain" title="What do these numbers mean?">?</button>
    <span id="sb-last" class="push" aria-live="polite"><span class="mut">no lane calls yet</span></span>
    <span class="hide-s"><kbd>t</kbd> theme</span>
  </div>
  <div class="sb-explain" id="sb-explain" hidden>
    <b>Reading the bar</b>
    <dl>
      <dt><span class="badge php">lane</span> built this page</dt><dd>Which lane rendered the HTML you are looking at. The proxy picks it by path; the shop pages list the whole path to lane table at the top.</dd>
      <dt>first byte</dt><dd>Milliseconds from your browser asking for this page until the first byte came back (proxy hop + the lane building the page).</dd>
      <dt>fully loaded</dt><dd>Milliseconds until the page and its CSS, JS and images had all finished.</dd>
      <dt>last call</dt><dd>The most recent API request this page made: which lane answered it and how long it took.</dd>
    </dl>
  </div>
</footer>
<script src="/demo/demo.js"></script>
<script src="/shared/header.js" defer></script>
<script src="/shared/highlight.js" defer></script>
@stack('scripts')
</body></html>
