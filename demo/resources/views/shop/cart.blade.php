@extends('layout')
@section('title','Cart')
@section('content')
<h1>Cart <span class="badge php">php</span></h1>
@forelse ($lines as [$p,$qty])
<div class="card">{{ $qty }} × {{ $p->name }} — ${{ $p->price }}</div>
@empty <p class="mut">Empty. <a href="/shop">Go shopping.</a></p>
@endforelse
@if (count($lines))
<div class="row"><a class="btn" href="/checkout">Check out</a>
<form method="post" action="/cart/clear">@csrf<button class="alt">Clear</button></form></div>
@endif
@endsection
