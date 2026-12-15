{{-- Inertia root view. --}}
@extends('layout')
@section('title', 'Inertia')
@section('content')
<x-demo-page eyebrow="Frameworks" title="Inertia" lanes="php,rust,go" terms="lane,session,csrf" docs="/docs/features/inertia" docs-label="Inertia on lanes">
  <x-slot:promise>One Vue page, with its props answered by PHP, Rust or Go: same props, validation errors and flash toast.</x-slot:promise>
  @vite(['resources/js/inertia.js'])
  @inertia
</x-demo-page>
@endsection
