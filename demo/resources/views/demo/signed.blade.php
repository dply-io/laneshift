@extends('layout')
@section('title','Signed URLs')
@section('content')
<x-pb.page docs="/docs/reference/laravel-features#signed-urls" docs-label="Signed URLs" next="/demo/crypt" next-label="Crypt and Hash" title="Signed URLs" :lanes="['php','rust','go']" mod="pb-crypto" eyebrow="Security"
  :terms="['signed URL' => 'A link with a stamp (the <code>signature</code>) built from the link and a secret. Change the link and the stamp no longer fits.', 'HMAC-SHA256' => 'The recipe for the stamp: <code>hmac_sha256(url, APP_KEY)</code> over the URL with its query sorted.', 'APP_PREVIOUS_KEYS' => 'Older secrets still accepted, so rotating the key does not break links already handed out.', 'verifier' => 'The lane that checks the stamp. Any lane can, because they share the secret.']">
  <x-slot:promise>PHP, Rust and Go stamp links the same way, so either can check the other's work. Sign a download link, verify it in a lane of your choice, then change the file name and see it refused.</x-slot:promise>

<x-steps>
<li><b>Sign a download link</b>PHP signs with URL::temporarySignedRoute; Rust with Signed::make; Go with Signed.Make.</li>
<li><b>Verify it, then tamper</b>Every lane follows the same rules (hasValidSignature).</li>
<li><b>Every signer against every verifier</b>Nine combinations, each with an untouched and a tampered link.</li>
</x-steps>


  <h2>Sign a download link</h2>
<p class="sec-sub">PHP signs with <code>URL::temporarySignedRoute</code>; Rust with <code>Signed::make</code>; Go with <code>Signed.Make</code>. The result is the same kind of link.</p>
    <div class="row">signer: <select id="signer"><option>rust</option><option>go</option><option>php</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select>
     file: <input id="fname" value="report.txt" size="14" aria-label="File name"> valid for <input id="ttl" type="number" value="20" min="1" max="3600" style="width:5em" aria-label="Seconds"> s
     <button id="sign">Sign</button></div>
    <div id="signed" class="card out"><span class="mut">nothing signed yet</span></div>
  
  <h2>Verify it, then tamper</h2>
<p class="sec-sub">All three lanes follow the same rules (<code>hasValidSignature</code>). Changing the file name breaks the stamp, so the second button should shake red.</p>
    <div class="row">verifier: <select id="verifier"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select>
     <button id="verify">Verify the link</button> <button id="tamper" class="alt">Change the file name, then verify</button> <button id="dl" class="alt">Open the real download route</button></div>
    <div id="vout" class="card out"><span class="mut">sign a link first</span></div>
  
  <h2>Every signer against every verifier</h2>
<p class="sec-sub">Nine combinations, each with an untouched and a tampered link. The grid should read valid, then rejected, on every row.</p>
    <div class="row"><button id="matrix">Run all nine (and a tampered link each)</button></div>
    <div class="card"><table id="mtable"><tr><th>Signed by</th><th>Verified by</th><th>Untouched</th><th>Tampered</th></tr></table></div>
    <p class="pb-hint">Expired links fail too: sign one for 3 seconds, wait, verify. <code>/lane/php/signed/download/{id}</code> uses Laravel's <code>signed</code> middleware; the Rust and Go routes check the same thing. All answer 403.</p>
  
<x-what>
<p>PHP, Rust and Go build the stamp with the same recipe, so the grid is all green for untouched links and all red for tampered ones, whoever signed and whoever checked.</p>
</x-what>
</x-pb.page>
@endsection
@push('scripts')<script>
let link = null;
const q = (id) => document.getElementById(id).value;
const here = document.getElementById('sb-lane').textContent.trim(), other = here === 'php' ? 'rust' : 'php'; // the lane that rendered this page
document.getElementById('signer').value = here; document.getElementById('verifier').value = other;
const sign = (l) => lane(`/lane/${l}/signed/link?name=${encodeURIComponent(q('fname'))}&ttl=${encodeURIComponent(q('ttl'))}`);
const verify = (l, url) => lane(`/lane/${l}/signed/verify`, {method: 'POST', json: {url}});
const tamper = (url) => url.replace(/name=[^&]*/, 'name=stolen.txt');
document.getElementById('sign').onclick = async () => {
  const r = await sign(q('signer')); link = r.data && r.data.url;
  show('#signed', r, link ? `<a href="${esc(link)}" target="_blank" rel="noopener">open link</a>` : '');
};
document.getElementById('verify').onclick = async () => {
  if (!link) return show('#vout', {lane: 'none', ok: false, status: 0, ms: 0, body: 'sign a link first'});
  const r = await verify(q('verifier'), link);
  show('#vout', r, `<span class="badge ${r.data && r.data.valid ? 'ok' : 'bad'}">${r.data && r.data.valid ? 'valid' : esc(r.data ? r.data.reason : 'error')}</span>`);
};
document.getElementById('tamper').onclick = async () => {
  if (!link) return;
  const r = await verify(q('verifier'), tamper(link));
  show('#vout', r, `<span class="badge ${r.data && r.data.valid ? 'ok' : 'bad'}">${r.data && r.data.valid ? 'valid' : esc(r.data ? r.data.reason : 'error')}</span>`);
};
document.getElementById('dl').onclick = async () => {
  if (!link) return;
  const r = await lane(link);
  show('#vout', r, `<span class="mut">GET on the signed URL itself, answered by ${esc(r.lane)}</span>`);
};
document.getElementById('matrix').onclick = async () => {
  const t = document.getElementById('mtable'); t.innerHTML = t.rows[0].outerHTML;
  const cell = (r) => `<span class="badge ${r.data && r.data.valid ? 'ok' : 'bad'}">${r.data && r.data.valid ? 'valid' : esc(r.data ? r.data.reason : 'error')}</span>`;
  for (const s of @json(\App\Support\Lane::all())) {
    const url = (await sign(s)).data.url;
    for (const v of @json(\App\Support\Lane::all())) {
      const [a, b] = [await verify(v, url), await verify(v, tamper(url))];
      t.insertAdjacentHTML('beforeend', `<tr><td><span class="badge ${s}">${s}</span></td><td><span class="badge ${v}">${v}</span></td><td>${cell(a)}</td><td>${cell(b)}</td></tr>`);
    }
  }
};
</script>@endpush
