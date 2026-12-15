@extends('layout')
@section('title','Order')
@section('content')
<h1>Order #{{ $id }} <span class="badge php">php</span></h1>
<p class="lead">Rendered by Laravel.</p>
<div id="order" data-id="{{ $id }}"><p class="mut">Loading what happened…</p></div>
<script src="/demo/checkout.js"></script>
@endsection
