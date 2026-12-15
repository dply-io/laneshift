@use('App\Support\ShopFlow')
@php $now = ShopFlow::find($id); @endphp
{{-- This view is the PHP lane's: it always says php (a catalog or cart that PHP renders when the proxy is bypassed or failed over). The same markup the Go and Rust lanes write for their pages (demo/lanes/*/shopstrip). --}}
<aside class="shop-strip" data-lane="php" aria-label="Which lane answered this page">
<p class="strip-now">This page: <span class="badge php">php</span> · <code>{{ ShopFlow::label($now) }}</code> · <a href="/shop/routes">all routes</a></p>
<ol class="strip-flow">
@foreach (ShopFlow::all() as $s)@if (isset($s['chip']))
<li class="chip {{ $s['lane'] }}"@if ($s['id'] === $id) aria-current="step"@endif><span>{{ $s['chip'] }}</span> <code>{{ ShopFlow::label($s) }}</code> → <b>{{ $s['lane'] }}</b></li>
@endif @endforeach
</ol>
</aside>
