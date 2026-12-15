@extends('layout')
@section('title','Shop')
@section('content')
@include('shop.strip', ['id' => 'catalog'])
<h1>Shop <span class="badge php">php</span></h1>
<p class="lead">Normally the Go lane renders this page (see the bar above); this is the PHP copy, reached only when PHP is hit directly. Open a product to add it to the cart.</p>
@if ($tag !== '' || $q !== '')<p class="mut">Showing @if ($q !== '')“{{ $q }}”@endif @if ($tag !== '')tagged {{ $tag }}@endif · <a href="/shop">clear</a></p>@endif
<form method="get" action="/shop" class="row" role="search">@if ($tag !== '')<input type="hidden" name="tag" value="{{ $tag }}">@endif<input name="q" value="{{ $q }}" placeholder="Search products" aria-label="Search products"><button class="alt">Search</button></form>
<div class="grid">
@foreach ($products as $p)
<div class="card"><a href="/shop/{{ $p->slug }}"><strong>{{ $p->name }}</strong></a><br>
<span class="mut">${{ $p->price }} · {{ $p->stock }} in stock</span><br>
@foreach ($p->tags as $t)<a class="badge" href="/shop?{{ http_build_query(['tag' => $t]) }}">{{ $t }}</a> @endforeach
<form method="post" action="/cart/add" class="row">@csrf<input type="hidden" name="product_id" value="{{ $p->id }}"><button>Add to cart</button></form></div>
@endforeach
</div>
@if ($products->lastPage() > 1)
<nav class="pager row" aria-label="Pages">@if ($products->currentPage() > 1)<a class="btn alt" href="{{ request()->fullUrlWithQuery(['page' => $products->currentPage() - 1]) }}">‹ prev</a>@endif<span class="mut">page {{ $products->currentPage() }} of {{ $products->lastPage() }}</span>@if ($products->hasMorePages())<a class="btn alt" href="{{ request()->fullUrlWithQuery(['page' => $products->currentPage() + 1]) }}">next ›</a>@endif</nav>
@endif
@endsection
