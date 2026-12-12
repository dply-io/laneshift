@extends('layout')
@section('title','Sanctum tokens')
@section('content')
<x-pb.page docs="/docs/features/sanctum" docs-label="Sanctum tokens" next="/demo/signed" next-label="Signed URLs" title="Sanctum tokens" :lanes="['php','rust','go']" eyebrow="Security"
  :terms="['token' => 'A long secret string a program sends instead of a password. Only its hash is stored.', 'ability' => 'A permission written on the token (like <code>read</code>). A route can demand one.', '401 / 403' => '401: no valid token at all. 403: a valid token that is not allowed to do this.']">
<x-slot:promise>Mint a personal access token in one lane, then call a protected route in any lane: no token is refused (401), a token without the ability is refused (403), the right token gets in (200). The tokens live in the same <code>personal_access_tokens</code> table in every lane.</x-slot:promise>

<x-steps>
<li><b>Pick a lane to mint in</b>Log in to the shop first (<code>demo@example.com</code> / <code>password</code>): tokens belong to the logged-in user.</li>
<li><b>Mint a <code>read</code> token</b>The token is shown once.</li>
<li><b>Call the protected route</b>In the same lane or another one. Try an ability the token lacks.</li>
</x-steps>

<h2>Mint a token</h2>
<p class="sec-sub">The lane you pick writes the token row. PHP has no Sanctum package installed here, so it writes the row the way <code>createToken()</code> does by hand.</p>
<div class="row"><label for="ml">Mint in</label><select id="ml" aria-label="Mint lane"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select>
 <input id="ab" value="read" size="18" aria-label="Abilities (comma separated)"> <button id="mint">Mint token</button></div>
<x-panel id="mint-out" title="POST /lane/&lt;lane&gt;/tokens" hint="not minted yet" />

<h2>Call the protected route</h2>
<p class="sec-sub"><code>GET /lane/&lt;lane&gt;/protected?ability=…</code> is answered by the lane you pick; the proxy's header says who really did.</p>
<div class="row"><label for="cl">Call</label><select id="cl" aria-label="Call lane"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select>
 <input id="need" value="read" size="12" aria-label="Ability required"> <button id="call">With the token</button> <button id="nocall" class="alt">Without a token (401)</button> <button id="wrong" class="alt">Ask for ability "admin" (403)</button></div>
<x-panel id="call-out" title="GET /lane/&lt;lane&gt;/protected" hint="not called yet" />

<x-what>
<p>A token looks like <code>12|abc…</code>: the number is the row id and the rest is the secret. Only <code>sha256(secret)</code> is stored, so every lane checks the same row the same way, whichever lane minted it.</p>
<p>The old lab pages still work: <a href="/lane/rust/lab">Rust lab</a> and <a href="/lane/go/round2">Go round 2</a>.</p>
</x-what>
</x-pb.page>
@endsection
@push('scripts')<script>
let tok=null;
const H={'X-Laneshift-Demo':'1'};
mint.onclick=async()=>{const l=ml.value;const r=await lane('/lane/'+l+'/tokens',{method:'POST',json:{name:'sanctum-page',abilities:ab.value.split(',').map(s=>s.trim()).filter(Boolean),minutes:60},headers:H});
 tok=r.status===200&&r.data?r.data.token:null;show('#mint-out',r,tok?'<span class="badge ok">token minted, kept in this page</span>':'');};
const callIt=async(withTok,ability)=>{const l=cl.value;const r=await lane('/lane/'+l+'/protected?ability='+encodeURIComponent(ability),{headers:withTok&&tok?{Authorization:'Bearer '+tok}:{},credentials:'omit'});
 show('#call-out',r,`<span class="badge ${r.status===200?'ok':'bad'}">${r.status}</span>`);};
call.onclick=()=>callIt(true,need.value);
nocall.onclick=()=>callIt(false,need.value);
wrong.onclick=()=>callIt(true,'admin');
</script>@endpush
