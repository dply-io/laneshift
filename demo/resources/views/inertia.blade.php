{{-- Inertia root view, and (as /demo/inertia/shell, exported) the page shell the Rust and Go lanes put their own Inertia tags into. --}}
@extends('layout')
@section('title', 'Inertia')
@section('content')
<x-demo-page eyebrow="Frameworks" title="Inertia" lanes="php,rust,go" terms="lane,session,csrf" docs="/docs/reference/laravel-features#inertia" docs-label="Inertia on lanes">
  <x-slot:promise>One Vue page, served by PHP, Rust or Go with the same props, validation errors and flash toast.</x-slot:promise>
  @isset($tag)
    {!! $tag !!}
  @else
    @vite(['resources/js/inertia.js'])
    @inertia
  @endisset
</x-demo-page>
@endsection
