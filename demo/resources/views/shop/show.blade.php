@extends('layout')
@section('title',$product->name)
@section('content')
@include('shop.strip', ['id' => 'product'])
<h1>{{ $product->name }}</h1><p class="lead">{{ $product->description }}</p>
<p>${{ $product->price }} · released {{ $product->released_at->toFormattedDateString() }}</p>
<form method="post" action="/cart/add">@csrf<input type="hidden" name="product_id" value="{{ $product->id }}"><button>Add to cart</button></form>
<p><a href="/shop">‹ back to the shop</a></p>
@endsection
