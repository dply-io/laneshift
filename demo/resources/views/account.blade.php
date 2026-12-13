@use('App\Support\Lane')
@php $cartN = Lane::cartCount(); @endphp
@auth <span class="who-am-i">{{ auth()->user()->email }}</span>
<form method="post" action="/logout">@csrf <button class="lsh-btn logout" type="submit">log out</button></form>
@else <a class="lsh-btn logout" href="/login">log in</a> @endauth
<a class="lsh-btn logout" href="{{ Lane::url('/shop') }}">Shop</a>
<a class="lsh-btn logout" href="{{ Lane::url('/cart') }}">Cart{{ $cartN ? " ($cartN)" : '' }}</a>
