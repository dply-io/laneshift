@extends('layout')
@section('title','Shared session')
@section('content')
<x-demo-page eyebrow="State" title="One login, three lanes" lanes="php,rust,go" terms="lane,session,csrf" docs="/docs/features/sessions" docs-label="Sessions and CSRF" next="/demo/cache" next-label="Shared cache and lock">
<x-slot:promise>Log in once. PHP, Rust and Go all read the same encrypted cookie and the same session in Redis, so each lane knows who you are and what is in your cart.</x-slot:promise>

<x-steps>
<li><b>@guest Log in @else You are in @endguest</b>@guest <a href="/login">Log in</a> first, then come back. @else Logged in in PHP as <strong>{{ auth()->user()->email }}</strong>. @endguest</li>
<li><b>Ask each lane</b>The three panels below already asked “who am I?”. Every lane should name the same user.</li>
<li><b>Try the CSRF check</b>Press “POST with valid CSRF” (accepted), then “wrong token” (rejected with HTTP 419).</li>
</x-steps>

<h2>Who does each lane think you are?</h2>
<div class="lanecols">
@foreach (\App\Support\Lane::all() as $l)
<section class="panel" data-lane="{{ $l }}"><div class="panel-h"><span class="badge {{ $l }}">{{ $l }}</span><span class="t">GET /lane/{{ $l }}/session</span></div>
<div class="panel-b"><div id="s-{{ $l }}" class="out"><div class="skel"><i></i><i></i><i></i></div></div>
<h3>Protected write</h3><p class="mut" style="font-size:14px">A POST must carry the session's secret token.</p>
<div class="row"><button class="alt" data-csrf="{{ $l }}" data-ok="1">POST with valid CSRF</button><button class="alt" data-csrf="{{ $l }}" data-ok="0">POST with wrong token</button></div><div id="c-{{ $l }}" class="out"></div></div></section>
@endforeach
</div>

<h2>Put something in the cart</h2>
<p class="sec-sub">The cart lives in the shared session too. Add a product here, then reload and ask the lanes again.</p>
<div class="row"><form method="post" action="/cart/add">@csrf <input type="hidden" name="product_id" value="1"><button>Add product #1 to cart</button></form></div>

<x-what>
<p>The cookie is encrypted with your Laravel <code>APP_KEY</code>. Rust and Go decrypt it with the same key and read the same Redis entry, so they never need a login of their own.</p>
<p>A POST without the right token comes back <b>419</b> from every lane. That is the same protection Laravel gives forms, enforced in all three.</p>
</x-what>
</x-demo-page>
@endsection
@push('scripts')<script>
for(const l of @json(\App\Support\Lane::all())) lane(`/lane/${l}/session`).then(r=>show('#s-'+l,r));
document.querySelectorAll('[data-csrf]').forEach(b=>b.onclick=async()=>{const l=b.dataset.csrf;
 show('#c-'+l,await lane(`/lane/${l}/csrf`,{method:'POST',json:{},csrf:b.dataset.ok==='1'}));});
</script>@endpush
