@extends('layout')
@section('title','Broadcasting: Pusher / Reverb')
@section('content')
<x-pb.page eyebrow="Real time" title="Broadcasting" :lanes="['php','rust','go']" mod="pb-files" docs="/docs/features/broadcasting" docs-label="Broadcasting" next="/demo/storage" next-label="Storage"
  :terms="['WebSocket' => 'A connection that stays open so the server can push messages to your browser.', 'channel' => 'A named room. <code>private-</code> and <code>presence-</code> rooms need you to be logged in.', 'event' => 'One named message sent into a channel.']">
<x-slot:promise>Pick a sender lane and a receiver lane, send a message, and watch it arrive in this browser a moment later, with a ripple for every frame.</x-slot:promise>

<x-steps>
<li><b>Pick lanes, connect</b>Choose who sends and who receives, open the WebSocket and subscribe.</li>
<li><b>Broadcast</b>Press Broadcast and see the signed request.</li>
<li><b>Watch it arrive</b>The frame appears below with a ripple.</li>
</x-steps>

<div class="row"><label>Sender <select id="sender" aria-label="Lane that signs and sends the event"><option>php</option><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select></label>
 <label>Receiver <select id="receiver" aria-label="Lane whose Pusher-protocol server receives it and holds the WebSocket"><option>rust</option><option>go</option>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<option>{{ $l }}</option>@endforeach</select></label>
 <span class="mut" id="lanenote"></span></div>
<p class="mut">PHP has no WebSocket server, so it can only <em>send</em>: it signs a genuine <code>POST /apps/{id}/events</code> and the Rust or Go lane receives it and fans it out. Rust and Go send to their own receiver. All three share one demo secret derived from <code>APP_KEY</code> by HMAC (never the key itself).</p>
<p class="mut" id="mode">Receiver: this demo has no Reverb configured, so the receiving lane runs a small Pusher-protocol receiver (HTTP API + WebSocket). Set <code>REVERB_APP_ID/KEY/SECRET/HOST/PORT</code> and start <code>php artisan reverb:start</code> to send to the real thing; the request below does not change.</p>

<h2>1. Connect and subscribe</h2>
<div class="row"><button id="conn">Connect WebSocket</button> <span id="sock" class="badge">not connected</span></div>
<div class="row">
  <button data-sub="demo.public" class="alt">Subscribe public</button>
  <button data-sub="private-demo.orders" class="alt">Subscribe private (needs auth)</button>
  <button data-sub="presence-demo.room" class="alt">Join presence</button>
</div>
<div id="subs" class="card out"><span class="mut">no subscriptions</span></div>

<h2>2. Broadcast</h2>
<div class="row"><select id="chan" aria-label="Channel"><option>demo.public</option><option>private-demo.orders</option><option>presence-demo.room</option></select>
 <input id="evt" value="OrderShipped" aria-label="Event name" size="14"> <input id="msg" value="order #42 shipped" aria-label="Message" size="22">
 <label><input id="excl" type="checkbox"> exclude my socket (<code>socket_id</code>)</label> <button id="send">Broadcast</button></div>
<div class="lanecols">
  <div class="card"><strong>Signed request</strong><div id="req" class="out"><span class="mut">nothing sent yet</span></div></div>
  <div class="card"><strong>Delivery</strong><div id="del" class="out"><span class="mut">nothing sent yet</span></div></div>
</div>
<h2>3. Received by this browser</h2>
<div id="frames" class="card out"><span class="mut">frames appear here</span></div>
<x-what>
<p>The sender lane signs the request like Laravel&rsquo;s <code>PusherBroadcaster</code> (<code>body_md5</code> and HMAC-SHA256). The receiving lane verifies the signature, logs it, and delivers it to this page over the WebSocket. Private and presence subscriptions are authorised by the sender lane's <code>/broadcast/auth</code> with your Laravel session.</p>
</x-what>
</x-pb.page>
@endsection
@push('scripts')<script>
const base = () => snd() === 'php' ? '/lane/php/broadcast/signed' : `/lane/${snd()}/broadcast`; // php's real signed sender
const recv = () => document.getElementById('receiver').value, snd = () => document.getElementById('sender').value;
function lanes() { // rust and go send to their own receiver; php picks
  const r = document.getElementById('receiver'); if (snd() !== 'php') r.value = snd(); r.disabled = snd() !== 'php';
  document.getElementById('lanenote').textContent = snd() === 'php' ? 'php sends over HTTP to the receiver lane' : snd() + ' sends to its own receiver';
  if (ws && ws.url.indexOf(`/lane/${recv()}/`) < 0) ws.close(); // the socket must live on the receiving lane
}
let ws = null, sid = null; const subs = new Set(); const csrf = document.querySelector('meta[name=csrf-token]').content;
const log = (cls, t) => { const f = document.getElementById('frames'); if (f.querySelector('.mut')) f.innerHTML = ''; f.insertAdjacentHTML('afterbegin', `<div><span class="badge ${cls}">${new Date().toLocaleTimeString()}</span> <code>${esc(t)}</code></div>`); };
const renderSubs = () => document.getElementById('subs').innerHTML = subs.size ? [...subs].map(s => `<span class="badge ok">${esc(s)}</span>`).join(' ') : '<span class="mut">no subscriptions</span>';
document.getElementById('conn').onclick = () => {
  if (ws) ws.close(); ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + `/lane/${recv()}/broadcast/ws`);
  ws.onmessage = (e) => { const m = JSON.parse(e.data);
    if (m.event === 'pusher:connection_established') { sid = JSON.parse(m.data).socket_id; const s = document.getElementById('sock'); s.className = 'badge ok'; s.textContent = 'connected, socket_id ' + sid; }
    else if (m.event === 'pusher_internal:subscription_succeeded') { subs.add(m.channel); renderSubs(); log('ok', 'subscribed ' + m.channel + (m.channel.startsWith('presence-') ? ' members ' + m.data : '')); }
    else log(m.event === 'pusher:error' ? 'bad' : recv(), m.event + ' ' + (m.channel || '') + ' ' + (m.data || '')); };
  ws.onclose = () => { const s = document.getElementById('sock'); s.className = 'badge'; s.textContent = 'closed'; subs.clear(); renderSubs(); sid = null; };
};
document.querySelectorAll('[data-sub]').forEach(b => b.onclick = async () => {
  if (!sid) { log('bad', 'connect first'); return; }
  const channel = b.dataset.sub; const data = { channel };
  if (/^(private|presence)-/.test(channel)) {
    const r = await fetch(`${base()}/auth`, { method: 'POST', credentials: 'same-origin', headers: { 'X-CSRF-TOKEN': csrf, 'Content-Type': 'application/x-www-form-urlencoded', Accept: 'application/json' }, body: new URLSearchParams({ socket_id: sid, channel_name: channel, receiver: recv() }) });
    const j = await r.json(); log(r.ok ? 'ok' : 'bad', 'auth by ' + (r.headers.get('x-laneshift-lane') || '?') + ' ' + r.status + ' ' + JSON.stringify(j));
    if (!r.ok) return; Object.assign(data, j);
  }
  ws.send(JSON.stringify({ event: 'pusher:subscribe', data }));
});
document.getElementById('send').onclick = async () => {
  const r = await lane(base(), { method: 'POST', json: { receiver: recv(), channel: chan.value, event: evt.value, message: msg.value, socket_id: excl.checked ? sid : null } });
  const d = r.data || {}, q = d.request;
  document.getElementById('mode').innerHTML = 'Receiver: ' + esc(d.receiver || 'unknown');
  document.getElementById('req').innerHTML = q ? `${badge(r.lane)} <pre data-hl="http" style="white-space:pre-wrap;word-break:break-all">${esc(q.method + ' ' + q.url + '\n\nbody: ' + q.body + '\nbody_md5: ' + q.body_md5 + '\n\nstring to sign:\n' + q.string_to_sign + '\n\nauth_signature: ' + q.auth_signature)}</pre>` : `<pre>${esc(r.body)}</pre>`;
  document.getElementById('del').innerHTML = `<span class="badge ${r.ok ? 'ok' : 'bad'}">HTTP ${r.status}</span> <span class="ms">${d.ms ? d.ms.toFixed(1) : '?'} ms</span><pre data-hl="json">${esc(JSON.stringify(d.delivery || d.response || d.error || r.body, null, 2))}</pre>`;
};
const here = document.getElementById('sb-lane').textContent.trim(); // send from the lane that rendered this page
document.getElementById('sender').value = here; if (here !== 'php') document.getElementById('receiver').value = here;
document.getElementById('sender').onchange = lanes; document.getElementById('receiver').onchange = lanes; lanes();
</script>@endpush
