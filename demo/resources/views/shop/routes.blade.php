@extends('layout')
@section('title','Shop routes')
@section('content')
@include('shop.strip', ['id' => 'routes'])
<h1>Shop routes <span class="badge php">php</span></h1>
<p class="lead">One shop, three lanes. The proxy picks the lane by path (first match wins, no cookie, nothing per visitor). The cart is one Laravel session that PHP writes and Rust reads.</p>
<table>
<thead><tr><th>Path</th><th>Methods</th><th>Lane</th><th>Why</th></tr></thead>
<tbody>
@foreach (\App\Support\ShopFlow::all() as $s)
<tr><td><code>{{ $s['rule'] }}</code></td><td>{{ implode(', ', $s['methods']) }}</td><td><span class="badge {{ $s['lane'] }}">{{ $s['lane'] }}</span></td><td>{{ $s['why'] }}</td></tr>
@endforeach
</tbody>
</table>
<h2>The order pipeline</h2>
<p class="mut">After <code>POST /checkout</code> the order goes PHP, Rust, Go, PHP over the shared Redis queues. Each worker adds its own step to the order page.</p>
<table>
<thead><tr><th>Step</th><th>Lane</th><th>Why (what it proves)</th></tr></thead>
<tbody>
@foreach ($pipeline as $p)
<tr><td>{{ $p['step'] }}</td><td><span class="badge {{ $p['lane'] }}">{{ $p['lane'] }}</span></td><td>{{ $p['why'] }}</td></tr>
@endforeach
</tbody>
</table>
<h2>The config</h2>
<p class="mut">These are the entries the proxy reads from <code>config/laneshift.php</code> (built from <code>config/shop-flow.json</code>, the same list as the table).</p>
<pre><code>{{ $snippet }}</code></pre>
<p><a href="/shop">‹ back to the shop</a> · <a href="/docs/move-a-route">Move a route</a></p>
<x-code-used page="shop" />
@endsection
