@extends('layout')
@section('title','Storage: uploads, signed URLs, S3')
@section('content')
<x-pb.page eyebrow="Files" title="Storage" :lanes="['php','rust','go']" mod="pb-files" docs="/docs/features/storage-broadcasting" docs-label="Storage and broadcasting" next="/demo/broadcast" next-label="Broadcasting"
  :terms="['disk' => 'A place files are kept. <code>public</code> files can be opened by anyone; <code>private</code> ones need a signed link.', 'signed URL' => 'A link with an expiry and a signature, so only people you gave it to can open it, and only until it expires.', 'presign' => 'Building that signed link on your own server, without asking S3 to do it.']">
<x-slot:promise>Pick a lane, upload through it, and the other two lanes list and serve the very same file. Make a signed link, then change it and watch it refused.</x-slot:promise>

<x-steps>
<li><b>Log in, pick a lane, upload</b>Use <code>demo@example.com</code> / <code>password</code>, then pick an image.</li>
<li><b>See three lists</b>PHP, Rust and Go list the same disk.</li>
<li><b>Tamper</b>Open the signed link, then open it with a changed signature.</li>
</x-steps>

<div class="row"><label>Lane <select id="lane" aria-label="Lane that handles the actions below"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select></label> <span class="mut">upload, delete, signed links and presign go through this lane; the proxy's <code>X-Laneshift-Lane</code> header says who really answered.</span></div>

<h2>1. Upload an image</h2>
<div class="row"><input id="file" type="file" accept="image/png,image/jpeg,image/gif,image/webp" aria-label="Image"> <button id="up">Upload</button></div>
<div id="upout" class="card out"><span class="mut">Pick a png, jpeg, gif or webp. Anything else is refused by content sniffing, whichever lane you pick.</span></div>

<h2>2. The same disk, seen by all three lanes</h2>
<div class="row"><button id="refresh" class="alt">Refresh the lists</button></div>
<div class="lanecols">
  @foreach (['php' => "Storage::disk('public')->files('uploads')", 'rust' => "Disk::list(\"uploads\")", 'go' => "disk.List(\"uploads\")"] + (config('laneshift.lanes.node') ? ['node' => "readdirSync('storage/app/public/uploads')"] : []) + (config('laneshift.lanes.rails') ? ['rails' => 'Dir.glob("uploads/*")'] : []) as $l => $code)
  <div class="card"><span class="badge {{ $l }}">listed by {{ $l }}</span> <code>{{ $code }}</code><div id="list-{{ $l }}" class="out"><span class="mut">loading…</span></div></div>
  @endforeach
</div>

<h2>3. Signed local URLs</h2>
<p class="mut">A local disk's temporary URL is <code>hmac_sha256(url, APP_KEY)</code> over the URL including <code>expires</code>, like Laravel's <code>temporarySignedRoute</code>. The lane you picked makes the link, serves it and checks it: a changed signature is 403, an expired one 410.</p>
<div class="row"><select id="ttl" aria-label="Link lifetime"><option value="60">valid 60 s</option><option value="3">valid 3 s (then wait)</option></select> <button id="mk" class="alt">Make a link for the newest upload</button> <button id="openok">Open it</button> <button id="opentamper" class="alt">Open it with a changed signature</button> <button id="openlate" class="alt">Open it again in 4 s</button></div>
<div id="signout" class="card out"><span class="mut">no link yet</span></div>

<h2>4. S3 presigned URL (SigV4)</h2>
<div class="row"><input id="s3path" value="photos/summer holiday+1.jpg" aria-label="Object key" size="32"> <button id="s3">Presign GET</button></div>
<div id="s3out" class="card out"><span class="mut">Uses throwaway example credentials: the URL is a SigV4 query signed by the lane you picked (PHP signs it by hand, Rust and Go with their crates). Nothing is sent to AWS.</span></div>
<x-what>
<p>The upload uses your Laravel session and CSRF token, checked by the lane you picked. The file name is chosen from the content, never from what the browser called it. Every lane keeps one file per upload under <code>uploads/</code> and refuses the 41st.</p>
</x-what>
</x-pb.page>
@endsection
@push('scripts')<script>
let links = [];
const L = () => document.getElementById('lane').value;
document.getElementById('lane').value = document.getElementById('sb-lane').textContent.trim(); // start on the lane that rendered this page
const card = f => `<div>${f.image && f.signed_url ? `<img src="${esc(rel(f.signed_url))}" alt="" width="64" height="64" style="object-fit:cover;vertical-align:middle;border-radius:4px"> ` : ''}<code>${esc(f.path)}</code> <span class="mut">${f.bytes} B</span> <button class="alt del" data-p="${esc(f.path)}">delete</button></div>`;
async function lists() {
  const ttl = document.getElementById('ttl').value;
  for (const l of @json(\App\Support\Lane::all())) {
    const r = await lane(`/lane/${l}/uploads?ttl=${ttl}`); const fs = (r.data && r.data.files) || [];
    if (l === L()) links = fs;
    if (!document.getElementById('list-' + l)) continue;
    document.getElementById('list-' + l).innerHTML = fs.length ? fs.map(card).join('') + `<div class="mut">${r.ms.toFixed(1)} ms, answered by <span class="badge ${esc(r.lane)}">${esc(r.lane)}</span></div>` : `<span class="mut">no files yet</span> <span class="mut">(answered by ${esc(r.lane)})</span>`;
  }
  document.querySelectorAll('.del').forEach(b => b.onclick = async () => { show('#upout', await lane(`/lane/${L()}/uploads/delete?path=` + encodeURIComponent(b.dataset.p), { method: 'POST', json: {} })); await lists(); });
}
document.getElementById('refresh').onclick = lists;
document.getElementById('lane').onchange = lists;
document.getElementById('up').onclick = async () => {
  const f = document.getElementById('file').files[0]; if (!f) { document.getElementById('upout').textContent = 'Choose an image first.'; return; }
  const fd = new FormData(); fd.append('file', f);
  const r = await lane(`/lane/${L()}/upload`, { method: 'POST', body: fd });
  show('#upout', r, r.data && r.data.stored_as ? `<span class="badge ok">stored as ${esc(r.data.stored_as)} by ${esc(r.lane)}</span>` : ''); await lists();
};
let cur = null;
const rel = u => { const x = new URL(u, location.href); return x.pathname + x.search; }; // same origin, so the proxy picks the lane
document.getElementById('mk').onclick = async () => { await lists(); const f = links.filter(x => x.signed_url).pop(); cur = f ? rel(f.signed_url) : null;
  document.getElementById('signout').innerHTML = cur ? `<code style="word-break:break-all">${esc(cur)}</code>` : '<span class="mut">upload something first</span>'; };
const open_ = async (u, label) => { if (!u) return; const r = await fetch(u); const ct = r.headers.get('content-type') || ''; const by = r.headers.get('x-laneshift-lane') || 'unknown';
  document.getElementById('signout').insertAdjacentHTML('beforeend', `<div><span class="badge ${r.ok ? 'ok' : 'bad'}">${label}: HTTP ${r.status}</span> <span class="badge ${esc(by)}">answered by ${esc(by)}</span> <span class="mut">${esc(ct)}</span></div>`); };
document.getElementById('openok').onclick = () => open_(cur, 'valid');
document.getElementById('opentamper').onclick = () => open_(cur && cur.replace(/signature=./, 'signature=0'), 'tampered');
document.getElementById('openlate').onclick = () => setTimeout(() => open_(cur, 'after 4 s'), 4000);
document.getElementById('s3').onclick = async () => { const r = await lane(`/lane/${L()}/s3/presign?path=` + encodeURIComponent(document.getElementById('s3path').value)); show('#s3out', r); };
lists();
</script>@endpush
