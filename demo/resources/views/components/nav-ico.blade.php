{{-- The isometric logo of the demo a next/docs card points at, inlined from the sprite (CSS cannot reach inside <use>). --}}
@props(['href'])
@php
  $path = ltrim((string) parse_url($href, PHP_URL_PATH), '/').rtrim('#'.parse_url($href, PHP_URL_FRAGMENT), '#'); // the section too: merged docs pages serve several demos
  $p = collect(config('demo-pages.pages'))->first(fn ($p) => ltrim($p['href'], '/') === $path || 'docs/'.($p['docs'] ?? '') === $path);
  $sprite = @file_get_contents(base_path('../site/public/art/demo-iso.svg')) ?: '';
  $sym = $p && preg_match('#<symbol id="dmi-'.preg_quote($p['key'], '#').'"[^>]*>(.*?)</symbol>#s', $sprite, $m) ? $m[1] : '';
@endphp
@if ($sym)<svg class="dm-ico iso" viewBox="0 0 64 54" width="56" height="47" aria-hidden="true"><g class="ic">{!! $sym !!}</g></svg>@endif
