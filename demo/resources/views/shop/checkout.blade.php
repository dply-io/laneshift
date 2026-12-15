@extends('layout')
@section('title','Checkout')
@section('content')
@include('shop.strip', ['id' => 'checkout'])
@php $total = 0; $money = fn (int $c) => number_format($c / 100, 2, '.', ''); @endphp
<h1>Checkout <span class="badge php">php</span></h1>
<p class="lead">Rendered by Laravel. Check the order, then place it. The next page shows what happened, step by step.</p>
@if (count($lines))
<table><thead><tr><th>Item</th><th>Qty</th><th>Price</th><th>Line total</th></tr></thead><tbody>
@foreach ($lines as [$p,$qty])
@php $line = $qty * (int) round($p->price * 100); $total += $line; @endphp
<tr><td>{{ $p->name }}</td><td>{{ $qty }}</td><td>${{ $p->price }}</td><td>${{ $money($line) }}</td></tr>
@endforeach
</tbody><tfoot><tr><th colspan="3">Total</th><th>${{ $money($total) }}</th></tr></tfoot></table>
<div class="row"><form method="post" action="/checkout">@csrf<button>Place order</button></form> <a href="/cart">Back to cart</a></div>
@else <p class="mut">Empty. <a href="/shop">Go shopping.</a></p>
@endif
@endsection
