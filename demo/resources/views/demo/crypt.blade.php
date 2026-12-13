@extends('layout')
@section('title','Crypt and Hash')
@section('content')
<x-pb.page docs="/docs/reference/laravel-features#crypt-and-hash" docs-label="Crypt and Hash" next="/demo/validation" next-label="Validation" title="Crypt and Hash" :lanes="['php','rust','go']" mod="pb-crypto" eyebrow="Security"
  :terms="['encrypt / decrypt' => 'Scramble text with a secret key, and unscramble it again. Without the key the bytes are noise.', 'payload' => 'The scrambled package: the data, a one-time value, and a tamper check, packed together.', 'encrypted cookie' => 'A cookie the browser stores but cannot read. Only the lanes with the key can.', 'hash' => 'A one-way scramble for passwords (bcrypt, argon2id): checkable, never reversible.']">
  <x-slot:promise>Laravel's <code>Encrypter</code> and <code>Hash</code>, in PHP, Rust and Go. Whatever one lane produces, the other reads: payloads, encrypted cookies and password hashes.</x-slot:promise>

<x-steps>
<li><b>Encrypt in one lane, decrypt in the other</b>Watch the left panel settle into ciphertext, then the right one settle back into your words.</li>
<li><b>An encrypted cookie</b>The cookie is lane_note.</li>
<li><b>Password hashes</b>Right password should verify, wrong one should not.</li>
</x-steps>


  <h2>Encrypt in one lane, decrypt in the other</h2>
<p class="sec-sub">Watch the left panel settle into ciphertext, then the right one settle back into your words.</p>
    <div class="row"><input id="text" value="meet me at the loading dock" size="30" aria-label="Text"> encrypt in <select id="encl"><option>rust</option><option>go</option><option>php</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select>
     decrypt in <select id="decl"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select> <button id="enc">Encrypt, then decrypt</button></div>
    <div class="lanecols"><div id="eout" class="card out"></div><div id="dout" class="card out"></div></div>
  
  <h2>An encrypted cookie</h2>
<p class="sec-sub">The cookie is <code>lane_note</code>. PHP's <code>EncryptCookies</code> middleware encrypts what PHP sets; Rust and Go do the same by hand. The browser only ever holds ciphertext. Then corrupt it and see it refused.</p>
    <div class="row"><input id="note" value="set by the browser's favourite lane" size="30" aria-label="Cookie value"> set it with <select id="cset"><option>rust</option><option>go</option><option>php</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select>
     read it with <select id="cget"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select> <button id="ck">Set, then read</button> <button id="ckx" class="alt">Corrupt the cookie, then read</button></div>
    <div class="lanecols"><div id="cs" class="card out"></div><div id="cg" class="card out"></div></div>
    <div class="card"><strong>What the browser stores</strong> <span class="mut">(HttpOnly, so this is the Set-Cookie value the lane reported)</span><pre id="craw">-</pre></div>
  
  <h2>Password hashes</h2>
<p class="sec-sub">Right password should verify, wrong one should not. bcrypt takes a moment on purpose.</p>
    <div class="row"><input id="pw" value="correct horse battery staple" size="28" aria-label="Password"> hash in <select id="hl"><option>rust</option><option>go</option><option>php</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select>
     check in <select id="hc"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select> <button id="hs">Hash, then check</button></div>
    <div class="lanecols"><div id="hout" class="card out"></div><div id="cout" class="card out"></div></div>
  
<x-what>
<p>Panels settle from noise into text to show what was scrambled and what was recovered. A forged cookie fails the tamper check, so the lane reports nothing instead of guessing.</p>
</x-what>
</x-pb.page>
@endsection
@push('scripts')<script>
const v = (id) => document.getElementById(id).value;
const here = document.getElementById('sb-lane').textContent.trim(), other = here === 'php' ? 'rust' : 'php'; // the lane that rendered this page
for (const id of ['encl', 'cset', 'hl']) document.getElementById(id).value = here;
for (const id of ['decl', 'cget', 'hc']) document.getElementById(id).value = other;
document.getElementById('enc').onclick = async () => {
  const e = await lane(`/lane/${v('encl')}/crypt/encrypt`, {method: 'POST', json: {text: v('text')}});
  show('#eout', e);
  if (!e.data) return;
  const d = await lane(`/lane/${v('decl')}/crypt/decrypt`, {method: 'POST', json: {payload: e.data.payload}});
  show('#dout', d, `<span class="badge ${d.ok ? 'ok' : 'bad'}">${d.ok ? 'decrypted' : 'rejected'}</span>`);
};
let cookieValue = null;
document.getElementById('ck').onclick = async () => {
  const s = await lane(`/lane/${v('cset')}/crypt/cookie`, {method: 'POST', json: {value: v('note')}});
  show('#cs', s); cookieValue = s.data && s.data.cookie_value;
  document.getElementById('craw').textContent = cookieValue || '(PHP encrypts at the edge of the response: the browser has the ciphertext, this page does not see it)';
  const g = await lane(`/lane/${v('cget')}/crypt/cookie`);
  show('#cg', g, `<span class="badge ${g.data && g.data.value ? 'ok' : 'bad'}">${g.data && g.data.value ? 'read OK' : 'rejected'}</span>`);
};
document.getElementById('ckx').onclick = async () => {
  // the lane's cookie is HttpOnly (script cannot overwrite it), so add a forged one with a longer path, which is sent first
  const forged = 'lane_note=' + encodeURIComponent('eyJpdiI6IkFBQUEiLCJ2YWx1ZSI6IkJCQkIiLCJtYWMiOiJub3BlIiwidGFnIjoiIn0=') + `; path=/lane/${v('cget')}/crypt`;
  document.cookie = forged;
  const g = await lane(`/lane/${v('cget')}/crypt/cookie`);
  document.cookie = forged + '; max-age=0';
  show('#cg', g, `<span class="badge ${g.data && g.data.value ? 'ok' : 'bad'}">${g.data && g.data.value ? 'read OK' : 'forged cookie rejected'}</span>`);
};
document.getElementById('hs').onclick = async () => {
  document.getElementById('hout').innerHTML = document.getElementById('cout').innerHTML = '<span class="mut">hashing (bcrypt is slow on purpose)…</span>';
  const h = await lane(`/lane/${v('hl')}/hash/make`, {method: 'POST', json: {plain: v('pw')}});
  show('#hout', h);
  if (!h.data) return;
  const c = await lane(`/lane/${v('hc')}/hash/check`, {method: 'POST', json: {plain: v('pw'), hashed: h.data.hash}});
  const w = await lane(`/lane/${v('hc')}/hash/check`, {method: 'POST', json: {plain: v('pw') + '!', hashed: h.data.hash}});
  show('#cout', c, `<span class="badge ${c.data && c.data.check ? 'ok' : 'bad'}">right password: ${c.data && c.data.check}</span> <span class="badge ${w.data && !w.data.check ? 'ok' : 'bad'}">wrong password: ${w.data && w.data.check}</span>`);
};
</script>@endpush
