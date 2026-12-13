@extends('layout')
@section('title','Resources and pagination')
@section('content')
<x-pb.page eyebrow="Lists" title="API resources and pagination" :lanes="['php','rust','go']" mod="pb-forms" docs="/docs/reference/laravel-features#resources-and-pagination" docs-label="Resources" next="/demo/storage" next-label="Storage"
  :terms="['resource' => 'Laravel&rsquo;s standard JSON shape for a list: <code>data</code> (the items), <code>links</code> (where next/previous are) and <code>meta</code> (counts).', 'pagination' => 'Splitting a long list into pages. <code>paginate</code> knows the total; <code>simplePaginate</code> only knows if there is a next page; <code>cursorPaginate</code> remembers a bookmark instead of a page number.', 'cursor' => 'A bookmark string that says &ldquo;continue after this item&rdquo;. It is more stable than page numbers when the list changes.']">
<x-slot:promise>The products API, paginated by PHP, Rust and Go at the same time. Page through and watch all three stay identical.</x-slot:promise>

<x-steps>
<li><b>Load page 1 from all three</b>Choose a paginator and press the button.</li>
<li><b>Turn the page</b>Next and Previous follow the links from the lane you are on.</li>
<li><b>Check the badge</b>It says whether PHP, Rust and Go produced the same body.</li>
</x-steps>

<h2>Try it</h2>
<div class="row">paginator: <select id="kind"><option value="length">paginate (length aware)</option><option value="simple">simplePaginate</option><option value="cursor">cursorPaginate</option></select>
 per page <input id="per" type="number" value="4" min="1" max="50" style="width:4.5em" aria-label="Per page">
 <button id="go">Load page 1 from all three</button> <button id="prev" class="alt" disabled>Previous</button> <button id="next" class="alt" disabled>Next</button>
 <span id="same" class="badge"></span></div>
<div class="lanecols"><div id="rust" class="card out"></div><div id="golane" class="card out"></div><div id="php" class="card out"></div>@foreach (array_slice(\App\Support\Lane::all(), 3) as $l)<div id="{{ $l }}lane" class="card out"></div>@endforeach</div>
<p class="mut">Compared after swapping <code>/lane/rust/</code> and <code>/lane/go/</code> for <code>/lane/php/</code> in the URLs, the only thing that is allowed to differ. Cursors are Laravel's own base64 JSON, so a cursor minted by one lane works in the other.</p>
<x-what>
<p><strong>Rust</strong> and <strong>Go</strong> build Laravel&rsquo;s <code>JsonResource::collection($paginator)</code> body by hand; <strong>PHP</strong> returns the real thing from Eloquent. The comparison swaps <code>/lane/rust/</code> for <code>/lane/php/</code> in the links, the only thing allowed to differ.</p>
</x-what>
</x-pb.page>
@endsection
@push('scripts')<script>
const v = (id) => document.getElementById(id).value;
let links = {};
const url = (l, extra) => `/lane/${l}/products/page?kind=${v('kind')}&per_page=${v('per')}${extra || ''}`;
// Paging follows the links of the lane that rendered this page; the other two get the same page by swapping the lane in the path.
const here = document.getElementById('sb-lane').textContent.trim();
const extra = @json(array_slice(\App\Support\Lane::all(), 3));
const as = (u, l) => u.replace(/\/lane\/(php|rust|go|node|rails)\//, `/lane/${l}/`);
async function load(hereUrl) {
  const [r, g, p, ...more] = await Promise.all(['rust', 'go', 'php', ...extra].map((l) => lane(hereUrl ? as(hereUrl, l) : url(l))));
  const meta = (x) => x.data && x.data.meta ? `<span class="badge ok">${x.data.data.length} rows</span> <span class="mut">${'current_page' in x.data.meta ? 'page ' + x.data.meta.current_page : 'cursor'}${'total' in x.data.meta ? ' of ' + x.data.meta.last_page + ' (' + x.data.meta.total + ' products)' : ''}</span>` : '';
  show('#rust', r, meta(r)); show('#golane', g, meta(g)); show('#php', p, meta(p)); more.forEach((x, i) => show(`#${extra[i]}lane`, x, meta(x)));
  const norm = (x) => JSON.stringify(x.data).replace(/\/lane\/(rust|go|node|rails)\//g, '/lane/php/');
  const same = [r, g, p, ...more].every((x) => x.ok && norm(x) === norm(p));
  const s = document.getElementById('same'); s.className = 'badge ' + (same ? 'ok' : 'bad'); s.textContent = same ? 'identical' : 'different';
  links = ({rust: r, go: g, php: p, ...Object.fromEntries(extra.map((l, i) => [l, more[i]]))}[here].data || {}).links || {};
  document.getElementById('prev').disabled = !links.prev; document.getElementById('next').disabled = !links.next;
}
document.getElementById('go').onclick = () => load();
document.getElementById('next').onclick = () => load(links.next.replace(location.origin, ''));
document.getElementById('prev').onclick = () => load(links.prev.replace(location.origin, ''));
</script>@endpush
