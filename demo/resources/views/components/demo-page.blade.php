{{-- Page template for every demo page: hero (eyebrow, title, one-sentence promise, lane badges, isometric diorama),
     plain-words glossary, then the slot, then docs / next links.
     <x-demo-page eyebrow="State" title="..." lanes="rust,go" terms="lane,shadow" docs="/docs/features/cache" next="/demo/queue" next-label="Queues">
       <x-slot:promise>One sentence.</x-slot:promise> ...body... </x-demo-page> --}}
@props(['eyebrow' => 'Demo', 'title', 'lanes' => 'php', 'terms' => '', 'docs' => null, 'docsLabel' => 'Read the docs', 'next' => null, 'nextLabel' => null, 'promise' => null])
@php
  $G = [
    'lane' => 'A small separate server that answers some of your URLs. There are three: Rust, Go and PHP (your normal Laravel app). Each lane has its own colour on this site.',
    'proxy' => 'The front door. Every request arrives here first; it looks at the route map and hands the request to the right lane.',
    'route map' => 'A list in config/laneshift.php that says which URL paths go to which lane. First match wins; anything unmatched goes to PHP.',
    'shadow' => 'A safe way to test a new lane: the proxy answers with the old lane, then quietly replays the same request on the other and compares the two answers. Visitors never see the copy.',
    'canary' => 'Sending only a small share of real traffic (say 10%) to the new lane first, so a bug hurts few people. If it looks good, raise the share.',
    'session' => 'What the app remembers about you between page loads (who you are, what is in your cart). All three lanes read the same one.',
    'csrf' => 'A secret token that proves a form post came from this site and not from another page. A request without a valid token is rejected with HTTP 419.',
    'cache' => 'A fast shared store (Redis) for answers that are slow to compute. Keep a value there once; every lane can read it.',
    'lock' => 'A flag in Redis that lets only one lane run a piece of work at a time. Others see “busy” and wait or skip.',
    'queue' => 'A to-do list for slow work. One lane drops a job on it, any lane’s worker picks it up later.',
    'sse' => 'Server-Sent Events: one long-lived response where the server pushes small messages as they happen. The proxy must pass each one on immediately.',
    'trace' => 'A request id that follows one request through the proxy and the lane, so you can find its log lines.',
    'rate limit' => 'A cap on how many requests one client may make in a time window. Extra requests get HTTP 429.',
    'flag' => 'A named on/off switch (optionally for a percentage of users) that turns a feature on without a deploy.',
    'models' => 'Typed Rust and Go versions of your Eloquent models, generated from your database, so the lanes read the same tables safely.',
    'maintenance' => 'Laravel’s “down” mode. Every lane then answers HTTP 503 with a Retry-After header until you bring the app back up.',
  ];
  $ts = array_filter(array_map('trim', explode(',', $terms)));
  $ls = array_filter(array_map('trim', explode(',', $lanes)));
  $ls = \App\Support\DemoMenu::lanesFor('/'.request()->path()) ?? $ls; // the badges are what scripts/verify-lanes.mjs proved
@endphp
<link rel="stylesheet" href="/demo/ui/iso.css"><link rel="stylesheet" href="/demo/ui/ui.css"><link rel="stylesheet" href="/shared/demo-iso.css">
@push('scripts')<script src="/demo/ui/ui.js"></script>@endpush
<div class="ui-page">
  <header class="ph">
    <div class="ph-copy">
      <p class="ph-eyebrow"><span>{{ $eyebrow }}</span>@foreach ($ls as $l)<span class="badge {{ $l }}">{{ $l }} lane</span>@endforeach</p>
      <h1>{{ $title }}</h1>
      <p class="ph-promise">{{ $promise ?? '' }}</p>
      @if ($ts)<dl class="gloss" aria-label="Words used on this page"><div class="gk">In plain words</div>@foreach ($ts as $t)<div><dt>{{ $t }}</dt><dd>{{ $G[strtolower($t)] ?? '' }}</dd></div>@endforeach</dl>@endif
    </div>
    <figure class="ph-dio" data-diorama="{{ implode(',', $ls) }}" data-n="{{ count($ls) }}"><noscript><p class="mut" style="padding:16px">browser → proxy → {{ implode(' / ', $ls) }} lane</p></noscript></figure>
  </header>
  {{ $slot }}
  <x-code-used />
  <nav class="pnav" aria-label="More">
    @if ($docs)<a href="{{ $docs }}"><x-nav-ico :href="$docs"/><span><small>Docs</small><b>{{ $docsLabel }} →</b></span></a>@endif
    @if ($next)<a class="nx" href="{{ $next }}"><span><small>Next demo</small><b>{{ $nextLabel }} →</b></span><x-nav-ico :href="$next"/></a>@endif
  </nav>
</div>
