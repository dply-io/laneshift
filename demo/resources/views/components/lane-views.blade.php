{{-- "Ask every lane": each lane answers /lane/<lane>/info itself (its own runtime, uptime, redis + database checks, maintenance state,
     and which lane ITS route matcher picks for a path). Nothing here is read from the proxy: three real requests, three real answers.
     Props: title, path (the path to route-match; '' hides the input), id (unique per page). --}}
@props(['title' => 'Ask every lane', 'path' => '/search', 'id' => 'lv'])
<h2>{{ $title }}</h2>
<p class="sec-sub">Each lane answers <code>/lane/&lt;lane&gt;/info</code> in its own process: its runtime, uptime, whether it can reach Redis and the database, and which lane <em>its own</em> copy of the route matcher picks.</p>
<div class="row">@if ($path !== '')<label>path <input id="{{ $id }}-path" value="{{ $path }}" size="26" spellcheck="false"></label> @endif<button id="{{ $id }}-ask">Ask the three lanes</button> <span id="{{ $id }}-same" class="badge"></span></div>
<div class="lanecols">@foreach (\App\Support\Lane::all() as $l)<x-panel :id="$id.'-'.$l" :title="'GET /lane/'.$l.'/info'" />@endforeach</div>
@push('scripts')<script>
(() => {
  const id = @json($id), q = () => { const p = document.getElementById(id + '-path'); return p ? '?path=' + encodeURIComponent(p.value) : ''; };
  async function ask() {
    const rs = await Promise.all(@json(\App\Support\Lane::all()).map((l) => lane('/lane/' + l + '/info' + q())));
    @json(\App\Support\Lane::all()).forEach((l, i) => {
      const d = rs[i].data || {}, ok = d.checks && Object.values(d.checks).every(Boolean);
      show('#' + id + '-' + l, rs[i], (d.route_for ? `<span class="badge ${esc(d.route_for.lane)}">its matcher: ${esc(d.route_for.lane)}</span> ` : '') + (ok ? '<span class="badge ok">redis + db ok</span>' : '<span class="badge bad">check failed</span>'));
    });
    const lanes = rs.map((r) => r.data && r.data.route_for && r.data.route_for.lane), el = document.getElementById(id + '-same');
    const same = lanes.every((x) => x && x === lanes[0]) && rs.every((r, i) => r.lane === @json(\App\Support\Lane::all())[i]);
    el.className = 'badge ' + (same ? 'ok' : 'bad'); el.textContent = same ? 'all three matchers agree: ' + lanes[0] : 'matchers disagree: ' + lanes.join(' / ');
  }
  document.getElementById(id + '-ask').onclick = ask; ask();
})();
</script>@endpush
