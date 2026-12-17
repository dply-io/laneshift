@props(['title', 'lanes' => ['php'], 'terms' => [], 'mod' => null, 'eyebrow' => 'Demo', 'docs' => null, 'docsLabel' => 'Read the docs', 'next' => null, 'nextLabel' => null, 'promise' => null])
{{-- Polish B page frame. Same markup and classes as <x-demo-page> (hero, plain-words glossary, slot, docs/next), but the glossary
     takes its own definitions: terms = ['word' => 'plain-language meaning, HTML allowed'].
     Optional: mod = a /demo/pb/<mod>.js motion module for this page. --}}
@php $ls = is_array($lanes) ? $lanes : array_filter(array_map('trim', explode(',', $lanes))); $ls = \App\Support\DemoMenu::lanesFor('/'.request()->path()) ?? $ls; @endphp
<link rel="stylesheet" href="/demo/ui/iso.css"><link rel="stylesheet" href="/demo/ui/ui.css"><link rel="stylesheet" href="/demo/pb/pb.css"><link rel="stylesheet" href="/shared/demo-iso.css">
@push('scripts')<script src="/demo/ui/ui.js"></script><script src="/demo/pb/pb.js"></script>@if ($mod)<script src="/demo/pb/{{ $mod }}.js"></script>@endif @endpush
<div class="ui-page">
  <header class="ph">
    <div class="ph-copy">
      <p class="ph-eyebrow"><span>{{ $eyebrow }}</span>@foreach ($ls as $l)<span class="badge {{ $l }}">{{ $l }} lane</span>@endforeach</p>
      <h1>{{ $title }}</h1>
      <p class="ph-promise">{{ $promise }}</p>
      @if ($terms)<dl class="gloss" aria-label="Words used on this page"><div class="gk">In plain words</div>@foreach ($terms as $t => $d)<div><dt>{{ $t }}</dt><dd>{!! $d !!}</dd></div>@endforeach</dl>@endif
    </div>
    <figure class="ph-dio" data-diorama="{{ implode(',', $ls) }}" data-n="{{ count($ls) }}"><noscript><p class="mut" style="padding:16px">browser → proxy → {{ implode(' / ', $ls) }} lane</p></noscript></figure>
  </header>
  {{ $slot }}
  <x-code-used />
  @if ($docs || $next)<nav class="pnav" aria-label="More">
    @if ($docs)<a href="{{ $docs }}"><x-nav-ico :href="$docs"/><span><small>Docs</small><b>{{ $docsLabel }} →</b></span></a>@endif
    @if ($next)<a class="nx" href="{{ $next }}"><span><small>Next demo</small><b>{{ $nextLabel }} →</b></span><x-nav-ico :href="$next"/></a>@endif
  </nav>@endif
</div>
