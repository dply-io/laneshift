#!/usr/bin/env node
// Request every endpoint the demo pages call and FAIL unless the lane that answered (the proxy's X-Laneshift-Lane
// response header, never the body) is the expected one. Real stack only: nothing is mocked.
//   ./run.sh &                                  # or PORT=18180 PHP_PORT=18101 RUST_PORT=17101 GO_PORT=17102 REDIS_PORT=16391 ./run.sh &
//   BASE=http://127.0.0.1:8080 node scripts/verify-lanes.mjs
//   node scripts/verify-lanes.mjs --write-lanes   also rewrite demo/config/demo-lanes.json (the lane badges of the Demo menu)
// Every check belongs to a demo page (`pk('<page-key>')`). A page shows a lane badge only when ALL of that lane's checks
// for the page passed with X-Laneshift-Lane == that lane; the script fails when demo/config/demo-lanes.json does not match.
// Env: BASE, EMAIL, PASSWORD. Exit 1 on any FAIL. Needs node 22+ and php.
// node:http, not fetch: it sends only what we ask, follows nothing and can ask for a WebSocket upgrade.
import { execFileSync } from 'node:child_process';
import { existsSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const BASE = (process.env.BASE || 'http://127.0.0.1:8080').replace(/\/$/, '');
const EMAIL = process.env.EMAIL || 'demo@example.com';
const PASSWORD = process.env.PASSWORD || 'password';
const HERE = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const WRITE = process.argv[2] === '--write-lanes';
const LANES = ['php', 'rust', 'go'];
const mod = BASE.startsWith('https:') ? https : http;

// ---- results ----
let pass = 0, fail = 0, PK = '', PL = '';
const results = [];
const pk = key => { PK = key; PL = ''; };                      // the demo page the next checks prove
const rec = ok => { if (PK && PL) results.push([PK, PL, ok]); };
const ok = what => { pass++; console.log(`PASS  ${what}`); rec(true); };
const bad = what => { fail++; console.log(`FAIL  ${what}`); rec(false); };
const verdict = (good, yes, no) => (good ? ok(yes) : bad(no));

// ---- HTTP ----
const jar = new Map();
let last = { status: '000', body: Buffer.alloc(0), headers: {} };
const hdr = name => last.headers[name]?.at(-1) ?? '';
const text = () => last.body.toString();
const head100 = () => text().slice(0, 100).replaceAll('\n', ' ');

function store(cookies = []) {
    for (const line of cookies) {
        const [pair, ...attrs] = line.split(';');
        const name = pair.slice(0, pair.indexOf('=')).trim();
        const a = Object.fromEntries(attrs.map(x => { const [k, ...v] = x.trim().split('='); return [k.toLowerCase(), v.join('=')]; }));
        const gone = 'max-age' in a ? Number(a['max-age']) <= 0 : a.expires && Date.parse(a.expires) < Date.now();
        if (gone) jar.delete(name); else jar.set(name, pair.slice(pair.indexOf('=') + 1));
    }
}

/** One request, no redirects. On a timeout it keeps what had arrived (the SSE checks rely on that). */
function once(method, path, { headers = {}, body, cookies = true, save = cookies, timeout = 20 } = {}) {
    return new Promise(done => {
        const u = new URL(BASE);
        const h = { accept: '*/*', 'user-agent': 'verify-lanes' };
        for (const [k, v] of Object.entries(headers)) h[k.toLowerCase()] = v;
        if (cookies && jar.size) h.cookie = [...jar].map(([k, v]) => `${k}=${v}`).join('; ');
        if (body !== undefined) h['content-length'] = Buffer.byteLength(body);
        const out = { status: '000', headers: {}, chunks: [] };
        let timer, req;
        const finish = () => {
            clearTimeout(timer);
            done({ status: out.status, headers: out.headers, body: Buffer.concat(out.chunks) });
        };
        const begin = res => {
            out.status = String(res.statusCode);
            out.headers = res.headersDistinct;
            if (save) store(res.headers['set-cookie']);
        };
        try {
            req = mod.request({ hostname: u.hostname, port: u.port, method, path: u.pathname.replace(/\/$/, '') + path, headers: h, agent: false });
        } catch (e) {
            out.chunks.push(Buffer.from(e.message));
            return finish();
        }
        timer = setTimeout(() => { req.destroy(); finish(); }, timeout * 1000);
        req.on('response', res => {
            begin(res);
            res.on('data', c => out.chunks.push(c)).on('end', finish).on('error', finish).on('aborted', finish);
        });
        req.on('upgrade', (res, socket) => { begin(res); socket.destroy(); finish(); });
        req.on('error', finish);
        req.end(body);
    });
}
/** `once` into `last`; follow: like curl -L. */
async function get(method, path, opts = {}) {
    last = await once(method, path, opts);
    for (let hops = 0; opts.follow && /^30[12378]$/.test(last.status) && hops < 10; hops++) {
        const next = new URL(hdr('location'), BASE + path);
        path = next.pathname + next.search;
        last = await once('GET', path, opts);
    }
    return last.status;
}

/** `want` is exact ("php"); "a|b" is allowed for the one route that is split on purpose (canary). re null = any body. */
async function check(method, path, want, status, re, opts = {}) {
    PL = '';
    if (LANES.includes(want)) PL = want;                     // a plain lane name is what the page's badge is judged on
    const code = await get(method, path, opts);
    const got = hdr('x-laneshift-lane');
    if (code !== String(status)) bad(`${method} ${path} -> ${code}, want ${status} (${head100()})`);
    else if (!new RegExp(`^(${want})$`).test(got)) bad(`${method} ${path} answered by '${got || 'none'}', want '${want}'`);
    else if (re && !re.test(text())) bad(`${method} ${path} (${got}) body lacks ${re}`);
    else ok(`${method} ${path} -> ${got}`);
}

function json() { try { return JSON.parse(text()); } catch { return null; } }
function jqs(...keys) {
    const v = keys.reduce((d, k) => d?.[k], json());
    return v ?? '';
}
/** The body re-encoded without spacing or escaping differences; numbers stay as the lane wrote them (1.0 is not 1). */
function canon(edit = d => d) {
    try {
        return JSON.stringify(edit(JSON.parse(text(), (k, v, ctx) => (typeof v === 'number' ? JSON.rawJSON(ctx.source) : v))));
    } catch {
        return `not JSON: ${Math.random()}`;                 // never equal to another lane's
    }
}
const same = list => list.every(x => x !== undefined && x === list[0]);

let csrf = '';
const jsonBody = (data, headers = {}) => ({
    headers: { 'Content-Type': 'application/json', 'X-CSRF-TOKEN': csrf, ...headers },
    body: typeof data === 'string' ? data : JSON.stringify(data),
});
const formBody = (fields, headers = {}) => ({
    headers: { 'Content-Type': 'application/x-www-form-urlencoded', ...headers },
    body: new URLSearchParams(fields).toString(),
});
async function fileBody(bytes, name) {
    const form = new FormData();
    form.append('file', new Blob([bytes], { type: 'image/png' }), name);
    const r = new Request('http://x', { method: 'POST', body: form });
    return { headers: { 'Content-Type': r.headers.get('content-type'), 'X-CSRF-TOKEN': csrf }, body: Buffer.from(await r.arrayBuffer()) };
}
const WS = {
    Connection: 'Upgrade', Upgrade: 'websocket', 'Sec-WebSocket-Version': '13', 'Sec-WebSocket-Key': 'dGhlIHNhbXBsZSBub25jZQ==',
};
async function ws(path, lane) {
    const r = await once('GET', path, { headers: WS, cookies: false, timeout: 3 });
    PL = lane;
    verdict(r.status === '101', `WS ${path} -> 101`, `WS ${path} -> ${r.status}`);
}
const relative = url => `/${url.replace(/^[^:]*:\/\/[^/]*\//, '')}`;

// ---- login (the CSRF form, like the browser) ----
await get('GET', '/login');
const token = text().match(/name="_token" value="([^"]*)"/)?.[1] ?? '';
await get('POST', '/login', formBody({ _token: token, email: EMAIL, password: PASSWORD }));
await get('GET', '/demo/home');
verdict(text().includes(EMAIL), `login as ${EMAIL}`, `login as ${EMAIL}`);
await get('GET', '/demo/session');
csrf = text().match(/name="csrf-token" content="([^"]*)"/)?.[1] ?? '';

// ---- every /demo page is rendered by PHP (not counted towards a lane badge: the badge is about the feature) ----
const views = join(HERE, 'demo/resources/views/demo');
for (const file of readdirSync(views).sort()) {
    if (!file.endsWith('.blade.php') || file === 'shadow-data.blade.php') continue;   // fragments / POST-only, not pages
    await check('GET', `/demo/${file.slice(0, -'.blade.php'.length)}`, 'php', 200, /<h1/);
}
await check('GET', '/demo/home', 'php', 200, /[Ll]aneshift/);
// the pages' live badge reads the proxy's header; no page may trust a lane name the lane wrote about itself
const sources = [...readdirSync(views, { recursive: true }).map(f => join(views, f)), join(HERE, 'demo/public/demo/demo.js')];
const reads = sources.filter(f => f.endsWith('.php') || f.endsWith('.js')).flatMap(f =>
    readFileSync(f, 'utf8').split('\n').filter(l => /x-served-by|data\.lane/i.test(l)).map(l => `${f}:${l.trim()}`.slice(0, 120)));
verdict(!reads.length, 'demo pages read only X-Laneshift-Lane',
    `a demo page still reads X-Served-By / data.lane: ${reads.slice(0, 3).join(' ')}`);
// the status-bar badge asks the page's own URL with HEAD: the proxy must route HEAD to the same lane that renders it
pk('shop');
for (const [path, lane] of [['/shop', 'go'], ['/cart', 'rust'], ['/shop/routes', 'php'], ['/checkout', 'php']]) {
    const got = (await once('HEAD', path, { save: false, timeout: 10 })).headers['x-laneshift-lane']?.at(-1) ?? '';
    PL = lane;
    verdict(got === lane, `HEAD ${path} -> ${lane}`, `HEAD ${path} answered by '${got || 'none'}', want ${lane}`);
    await check('GET', path, lane, 200, /laneshift/);
}

// ---- route-map routes (the proxy decides; the page shows the lane that answered) ----
pk('search'); await check('GET', '/search?q=lamp', 'rust', 200, /"count"/);
pk('rcache'); await check('GET', '/lane/go/tagged', 'go', 200, /./); await check('GET', '/demo/rcache/catalog', 'php', 200, /./);
pk('canary-live'); await check('GET', '/demo/canary-live/hit', 'php|go', 200, /"ok"|"lane"/);
pk('canary'); await check('GET', '/lane/go/ping', 'go|php', 200, /pong|lane/);   // canary: 30% of these go to php on purpose
pk('shadow'); await check('GET', '/api/v2/products?q=mug', 'rust', 200, /"data"/);

// ---- shared lane contract, one row per lane ----
for (const l of LANES) {
    pk('session');
    await check('GET', `/lane/${l}/session`, l, 200, new RegExp(`${EMAIL}|user`));
    await check('POST', `/lane/${l}/csrf`, l, 200, /"csrf":"valid"/, jsonBody('{}'));
    await check('POST', `/lane/${l}/csrf`, l, 419, /invalid|mismatch/, jsonBody('{}', { 'X-CSRF-TOKEN': 'wrong' }));
    pk('models'); await check('GET', `/lane/${l}/products?limit=3`, l, 200, /"products"/);
    pk('search'); await check('GET', `/lane/${l}/search?q=lamp`, l, 200, /"results"/);
    pk('cache');
    await check('GET', `/lane/${l}/cache?key=greeting`, l, 200, /key/);
    await check('GET', `/lane/${l}/cache/remember?key=verify&ttl=30`, l, 200, /computed_by/);
    const value = `v-${l}-${process.pid}`;
    await check('POST', `/lane/${l}/cache`, l, 200, /stored|ok/, jsonBody({ key: `verify-${l}`, value }));
    await check('GET', `/lane/${l}/cache?key=verify-${l}`, l, 200, new RegExp(value));
    pk('queue'); await check('POST', `/lane/${l}/queue`, l, 200, /queued|lane|pushed/, jsonBody({ target: 'php', note: 'verify-lanes' }));
    // go's /ping is canaried 70/30 to php on purpose: retry until go answers (FAIL if it never does in 12 tries)
    pk('bench'); PL = l;
    let got = '', code = '';
    for (let i = 0; i < 12; i++) {
        code = await get('GET', `/lane/${l}/ping`);
        got = hdr('x-laneshift-lane');
        if (got === l && code === '200') break;
    }
    verdict(got === l && code === '200', `GET /lane/${l}/ping -> ${got}`,
        `GET /lane/${l}/ping answered by '${got || 'none'}' (${code}), want '${l}'`);
    pk('edge'); await check('GET', `/lane/${l}/sse?count=2&interval=50`, l, 200, /data:/, { timeout: 5 });
    pk('edge'); await check('GET', `/lane/${l}/trace`, l, 200, /trace/);
}
for (const l of ['rust', 'go']) { pk('edge'); await ws(`/lane/${l}/ws`, l); }

// ---- /lane/<l>/info: what each lane itself says about the stack (route map, console, doctor, ops pages) ----
for (const l of LANES) {
    for (const k of ['routes', 'console', 'doctor', 'ops']) { pk(k); await check('GET', `/lane/${l}/info?path=/search`, l, 200, /"route_for"/); }
    pk('routes');
    for (const [path, lane] of [['/search', 'rust'], ['/export/products.csv', 'go'], ['/shop', 'go'], ['/cart', 'rust'],
        ['/lane/go/session', 'go'], ['/lane/rust/session', 'rust']]) {
        await get('GET', `/lane/${l}/info?path=${path}`);
        PL = l;
        verdict(jqs('route_for', 'lane') === lane, `routes: ${l}'s own matcher sends ${path} to ${lane}`,
            `routes: ${l}'s own matcher sends ${path} to ${jqs('route_for', 'lane')}, want ${lane}`);
    }
    pk('doctor'); await get('GET', `/lane/${l}/info`); PL = l;
    const c = jqs('checks');
    verdict(c.redis && c.database, `doctor: ${l} reaches redis and the database`, `doctor: ${l} checks failed: ${JSON.stringify(c)}`);
    pk('ops'); await get('GET', `/lane/${l}/info`); PL = l;
    verdict(jqs('maintenance') === false, `ops: ${l} reports maintenance off`, `ops: ${l} maintenance = ${jqs('maintenance')}`);
    pk('console'); await get('GET', `/lane/${l}/info`); PL = l;
    const runtime = jqs('runtime');
    verdict(runtime !== '', `console: ${l} reports its runtime and pid (${JSON.stringify(runtime)})`, `console: ${l} reported no runtime`);
}

// ---- 24 signed URLs: sign in one lane, verify in every lane (the nine-cell matrix the page shows) ----
pk('signed');
for (const s of LANES) {
    await check('GET', `/lane/${s}/signed/link?name=a.txt&ttl=30`, s, 200, /"url"/);
    const url = String(jqs('url'));
    for (const v of LANES) {
        await check('POST', `/lane/${v}/signed/verify`, v, 200, /"valid":\s*true/, jsonBody({ url }));
        await check('POST', `/lane/${v}/signed/verify`, v, 200, /"valid":\s*false/, jsonBody({ url: url.replace('a.txt', 'stolen.txt') }));
    }
    const path = relative(url);
    await check('GET', path, s, 200, /Report #42/);
    await check('GET', path.replace('a.txt', 'stolen.txt'), s, 403, /ignature/);
}

// ---- 25 Crypt + Hash: encrypt in A, decrypt in B ----
pk('crypt');
for (const a of LANES) for (const b of LANES) {
    await check('POST', `/lane/${a}/crypt/encrypt`, a, 200, /payload/, jsonBody({ text: 'verify me' }));
    const payload = jqs('payload');
    await check('POST', `/lane/${b}/crypt/decrypt`, b, 200, /verify me/, jsonBody({ payload }));
}
for (const a of LANES) for (const b of LANES) {   // a cookie set by A is read by B (the jar keeps the Set-Cookie)
    await check('POST', `/lane/${a}/crypt/cookie`, a, 200, /cookie_value|set/, jsonBody({ value: `from-${a}` }));
    await check('GET', `/lane/${b}/crypt/cookie`, b, 200, new RegExp(`from-${a}`));
}
for (const a of LANES) {
    await check('POST', `/lane/${a}/hash/make`, a, 200, /"hash"/, jsonBody({ plain: 's3cret' }));
    const hashed = jqs('hash');
    for (const b of LANES) {
        await check('POST', `/lane/${b}/hash/check`, b, 200, /"check":\s*true/, jsonBody({ plain: 's3cret', hashed }));
        await check('POST', `/lane/${b}/hash/check`, b, 200, /"check":\s*false/, jsonBody({ plain: 'wrong', hashed }));
    }
}

// ---- 26 validation: the same input gives the same status and the same Laravel body in every lane ----
pk('validation');
const badIn = '{"name":"Al","email":"demo@example.com","age":12,"password":"short","password_confirmation":"different","role":"admin","tos":null,"tags":["ok","not ok!"]}';
const goodIn = '{"name":"Alice","email":"alice-verify@new.test","age":31,"password":"a long password","password_confirmation":"a long password","role":"seller","tos":"on","tags":["red","blue"]}';
const v422 = [];
for (const l of LANES) {
    await check('POST', `/lane/${l}/validate`, l, 422, /"errors"/, jsonBody(badIn));
    v422.push(canon(({ lane, ...d }) => d));
    await check('POST', `/lane/${l}/validate`, l, 200, /"valid":\s*true/, jsonBody(goodIn));
}
PL = '';
verdict(same(v422), 'validation: the 422 body is identical in php, rust and go', 'validation: 422 bodies differ between lanes');

// ---- 27 resources + pagination ----
pk('resources');
for (const k of ['length', 'simple', 'cursor']) {
    const pages = [];
    for (const l of LANES) {
        await check('GET', `/lane/${l}/products/page?kind=${k}&per_page=4`, l, 200, /"data"/);
        pages.push(canon().replaceAll(`/lane/${l}/`, '/lane/X/'));
    }
    PL = '';
    verdict(same(pages), `pagination (${k}): php, rust and go bodies are identical`, `pagination (${k}): lane bodies differ`);
}

// ---- 28 storage + broadcasting ----
const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==', 'base64');
const csrfHeader = () => ({ 'X-CSRF-TOKEN': csrf });
/** Upload, list, fetch through the signed URL, and refuse a tampered one. Returns the stored path. */
async function storageRoundTrip(l) {
    await check('POST', `/lane/${l}/upload`, l, 200, /stored_as/, await fileBody(png, 'v.png'));
    const stored = String(jqs('stored_as'));
    await check('GET', `/lane/${l}/uploads?ttl=30`, l, 200, new RegExp(stored));
    const signed = relative(json()?.files?.find(f => f.path === stored)?.signed_url ?? '');
    if (signed !== '/') await check('GET', signed, l, 200, null);
    else { PL = l; bad(`/lane/${l}/uploads gave no signed url`); }
    await check('GET', `${signed}x`, l, 403, null);
    return stored;
}
const remove = (l, stored) => check('POST', `/lane/${l}/uploads/delete?path=${stored}`, l, 200, /deleted/, { headers: csrfHeader() });
const presign = l => check('GET', `/lane/${l}/s3/presign?path=a.txt`, l, 200, /X-Amz-Signature/);
const channel = { channel_name: 'private-demo.x', socket_id: '1.2' };
for (const l of ['rust', 'go']) {
    pk('storage');
    await remove(l, await storageRoundTrip(l));
    await presign(l);
    pk('broadcast');
    await check('POST', `/lane/${l}/broadcast`, l, 200, /body_md5/, jsonBody({ channel: 'demo.verify', event: 'Ping', message: 'hi' }));
    await check('POST', `/lane/${l}/broadcast`, l, 403, /demo/, jsonBody({ channel: 'orders', event: 'Ping', message: 'hi' }));
    await check('POST', `/lane/${l}/broadcast/auth`, l, 200, /"auth"/, formBody(channel, csrfHeader()));
    await check('GET', `/lane/${l}/broadcast/log`, l, 200, /requests/);
    await ws(`/lane/${l}/broadcast/ws`, l);
}
pk('storage'); await check('GET', '/lane/php/storage/list', 'php', 200, /./);

// ---- canary + live canary ----
// php is stable, go or rust is on trial. The split routes are random on purpose, so each canary lane is proven twice:
// its own failing-switch endpoint (exact lane), and the split route forced to 100% through Redis (the real path).
async function canaryLane(l, path) {
    await check('GET', `/lane/${l}/canary/failing`, l, 200, /"failing"/);
    await check('POST', '/demo/canary-live/percent', 'php', 200, /"percent"/, jsonBody({ percent: 100, lane: l }));
    // the proxy re-reads the Redis hash every ~2 s; one canary answer can be a lucky 20% pick, so wait for 5 in a row
    for (let i = 0, n = 0; i < 20; i++) {
        const r = await once('GET', path, { cookies: false, timeout: 5 });
        if (r.headers['x-laneshift-lane']?.at(-1) === l) { if (++n >= 5) break; } else { n = 0; await new Promise(f => setTimeout(f, 1000)); }
    }
    await check('GET', path, l, 200, /"ok"/);
    await check('POST', '/demo/canary-live/percent', 'php', 200, /"percent"/, jsonBody({ percent: 20, lane: l }));
}
for (const k of ['canary-live', 'canary']) {
    pk(k);
    await check('GET', '/demo/canary-live/state', 'php', 200, /key/);
    await canaryLane('go', '/demo/canary-live/hit');
    await canaryLane('rust', '/demo/canary-live/hit-rust');
    await check('GET', '/demo/canary-live/hit', 'php|go', 200, /"ok"/);
    await check('GET', '/demo/canary-live/hit-rust', 'php|rust', 200, /"ok"/);
}
pk('canary');
await check('GET', '/lane/go/ping', 'go|php', 200, /pong|lane/);

// ---- export: the same CSV/JSON in every lane. /export/* keeps going through the route map ----
pk('export');
const csvs = [];
for (const l of LANES) {
    await check('GET', `/lane/${l}/export/products.csv`, l, 200, /^id,name,slug,price,stock,featured,tags,released/m);
    csvs.push(last.body);
    await check('GET', `/lane/${l}/export/products.json`, l, 200, /"products"/);
}
await check('GET', '/export/products.csv', 'go', 200, /^id,name,slug/m);
PL = '';
verdict(csvs.every(c => c.equals(csvs[0])), 'export: the three CSVs are byte-identical',
    `export: the three CSVs differ (php/rust/go: ${csvs.map(c => c.length).join(' ')} bytes)`);

// ---- response cache: MISS then HIT through the proxy, and the lane's own ForgetTag makes it a MISS again ----
// the proxy never caches a request that carries a session cookie, so the cached GETs go out anonymously (no cookie jar)
async function rcGet(l, path, want) {
    const code = await get('GET', path, { cookies: false });
    PL = l;
    verdict(code === '200' && hdr('x-laneshift-lane') === l && hdr('x-laneshift-cache') === want && text().includes('generated_at'),
        `rcache: GET ${path} -> ${l} ${want}`,
        `rcache: GET ${path} -> ${code} by '${hdr('x-laneshift-lane')}' cache='${hdr('x-laneshift-cache')}', want ${l} ${want}`);
}
async function rcLane(l, path, forgetPath) {
    const forget = () => check('POST', forgetPath, l, 200, /"forgot_entries"|"cached_responses_removed"/, jsonBody('{}', { 'X-Laneshift-Demo': '1' }));
    await forget();
    await rcGet(l, path, 'MISS');
    await rcGet(l, path, 'HIT');
    await forget();
    await rcGet(l, path, 'MISS');
}
pk('rcache');
await rcLane('php', '/demo/rcache/catalog', '/demo/rcache/product');
await rcLane('rust', '/lane/rust/tagged', '/lane/rust/tagged/forget');
await rcLane('go', '/lane/go/tagged', '/lane/go/tagged/forget');

// ---- Sanctum: mint in one lane, call the protected route in every lane with only the bearer token ----
// (no cookie, so the session guard cannot answer for the token): 200 with the ability, 403 without it, 401 with no token.
pk('sanctum');
async function tc(c, ability, bearer, status, re) {
    const url = `/lane/${c}/protected?ability=${ability}`;
    const code = await get('GET', url, { cookies: false, headers: bearer ? { Authorization: `Bearer ${bearer}` } : {} });
    const got = hdr('x-laneshift-lane');
    PL = c;
    verdict(code === String(status) && got === c && re.test(text()), `sanctum: GET ${url} -> ${code} (${got})`,
        `sanctum: GET ${url} -> ${code} by '${got || 'none'}', want ${status} by ${c} (${head100()})`);
}
for (const m of LANES) {
    await check('POST', `/lane/${m}/tokens`, m, 200, /"token"/,
        jsonBody({ name: 'verify-lanes', abilities: ['read'] }, { 'X-Laneshift-Demo': '1' }));
    const minted = String(jqs('token'));
    for (const c of LANES) {
        await tc(c, 'read', minted, 200, /"ok"/);
        await tc(c, 'admin', minted, 403, /lacks ability/);
    }
}
for (const c of LANES) await tc(c, 'read', '', 401, /Unauthenticated/);

// ---- shadow: two shadowed primaries (rust /api/v2, go /api/v3, replayed to php by the proxy) and the php control ----
pk('shadow');
await check('GET', '/api/v2/products?q=mug', 'rust', 200, /"data"/);
await check('GET', '/api/v3/products?q=mug', 'go', 200, /"data"/);
await check('GET', '/lane/php/api/products?q=mug', 'php', 200, /"data"/);

// ---- php is a Pusher *sender* only: a genuine signed POST /apps/{id}/events to the rust and go receivers ----
pk('broadcast');
const signedPing = { channel: 'demo.verify', event: 'Ping', message: 'from php' };
for (const r of ['rust', 'go']) {
    await check('POST', '/lane/php/broadcast/signed', 'php', 200, /"signature_ok":true/, jsonBody({ receiver: r, ...signedPing }));
    await check('POST', '/lane/php/broadcast/signed', 'php', 200, /body_md5/, jsonBody({ receiver: r, ...signedPing }));
    await check('GET', `/lane/php/broadcast/signed/log?receiver=${r}`, 'php', 200, /signature_ok/);
    await check('POST', '/lane/php/broadcast/signed/auth', 'php', 200, /"auth"/, formBody({ receiver: r, ...channel }, csrfHeader()));
}
await check('POST', '/lane/php/broadcast/signed', 'php', 403, /demo/, jsonBody({ channel: 'orders', event: 'Ping', message: 'hi' }));
await check('POST', '/lane/php/broadcast/signed/auth', 'php', 200, /channel_data/,
    formBody({ socket_id: '1.2', channel_name: 'presence-demo.room' }, csrfHeader()));
await check('POST', '/lane/php/broadcast/signed/auth', 'php', 403, /private-demo/,
    formBody({ socket_id: '1.2', channel_name: 'private-orders.1' }, csrfHeader()));

// ---- php's half of the storage contract (rust and go are above) ----
pk('storage');
{
    const stored = await storageRoundTrip('php');
    // a not-image is refused by content, whatever its name says
    await check('POST', '/lane/php/upload', 'php', 422, /not a png/, await fileBody('not an image', 'fake.png'));
    await check('POST', '/lane/php/uploads/delete?path=uploads/../x', 'php', 422, /directly in uploads/, { headers: csrfHeader() });
    await remove('php', stored);
    await presign('php');
}

// ---- inertia (same page from every lane), livewire (PHP by design), contracts, fallback ----
// PHP renders the page; a lane answers Inertia visits only (a full page load of /lane/<l>/inertia is sent to PHP).
pk('inertia');
await check('GET', '/demo/inertia', 'php', 200, /data-page/, { follow: true });
const version = text().replaceAll('&quot;', '"').match(/"version":"([^"]*)"/)?.[1] ?? '';
for (const l of ['rust', 'go']) {
    await check('GET', `/lane/${l}/inertia`, l, 200, /"component":\s*"Demo\\?\/Items"/,
        { follow: true, headers: { 'X-Inertia': 'true', 'X-Inertia-Version': version } });
}

pk('livewire'); await check('GET', '/demo/livewire', 'php', 200, /livewire/);

// contracts: POST the real matrix (every case over HTTP through the proxy, once per lane with X-Laneshift-Force-Lane);
// a lane counts when none of its cells failed. The proxy must run with allow_force_lane (the demo config does).
pk('contracts');
{
    const code = await get('POST', '/demo/contracts/matrix', { ...jsonBody(undefined, { Accept: 'application/json' }), body: undefined, timeout: 240 });
    const rows = json()?.rows ?? [];
    for (const l of LANES) {
        PL = l;
        if (code !== '200') { bad(`POST /demo/contracts/matrix -> ${code}`); continue; }
        const cells = rows.map(r => r.cells?.[l]);
        const broken = cells.filter(c => !c?.ok).length;
        if (!cells.length) bad(`contracts matrix has no cells for ${l}`);
        else verdict(!broken, `contracts matrix: all ${cells.length} cases pass in ${l}`,
            `contracts matrix: ${broken} of ${cells.length} cases fail in ${l}`);
    }
}

// fallback: the demo keeps fallback_lane = php, so an unmatched page is answered by php.
pk('fallback');
{
    PL = 'php';
    const code = await get('GET', '/demo/home', { headers: { Accept: 'text/html' } });
    const got = hdr('x-laneshift-lane');
    verdict(code === '200' && got === 'php', `fallback=php: GET /demo/home -> ${got}`,
        `fallback=php: GET /demo/home -> ${code} answered by '${got || 'none'}'`);
}
pk('none');

// ---- the Demo menu's lane badges come from these results ----
const pages = execFileSync('php', ['-r', 'foreach (include $argv[1] as $g) foreach ($g as $p) if (is_array($p) && isset($p["key"], $p["lanes"])) echo $p["key"], " ";',
    join(HERE, 'demo/config/demo-pages.php')], { encoding: 'utf8' }).split(/\s+/).filter(Boolean);
const proved = key => LANES.filter(l => {
    const rows = results.filter(r => r[0] === key && r[1] === l);
    return rows.length && rows.every(r => r[2]);
});
const lanes = Object.fromEntries([...new Set(results.map(r => r[0]))].sort().map(k => [k, proved(k)]));
// every demo page must run in all three lanes. The one exception is listed here, with its reason; anything else FAILS.
const PHP_ONLY = { livewire: 'Livewire components only run in PHP; the proxy pins them there' };
const gaps = [];
if (pages.length < 20) gaps.push('could not read the page list from demo-pages.php');
for (const k of pages) {
    const need = k in PHP_ONLY ? ['php'] : LANES;
    if (String(lanes[k] ?? '') !== String(need)) gaps.push(`${k}: proved [${lanes[k] ?? ''}], need [${need}]`);
}
for (const g of gaps) console.log(`FAIL  page missing a lane: ${g}`);
const out = join(HERE, 'demo/config/demo-lanes.json');
const want = `${JSON.stringify(lanes, null, 2)}\n`;
const have = existsSync(out) ? readFileSync(out, 'utf8') : '';
let badges = gaps.length > 0;
if (WRITE) {
    writeFileSync(out, want);
    console.log(`WROTE ${out}`);
} else if (have !== want) {
    badges = true;
    console.log('FAIL  demo/config/demo-lanes.json differs from what this run proved (rerun with --write-lanes):');
    const committed = JSON.parse(have || '{}');
    for (const k of [...new Set([...Object.keys(lanes), ...Object.keys(committed)])].sort()) {
        if (String(lanes[k]) !== String(committed[k])) console.log(`        ${k}: committed [${committed[k] ?? ''}], proved [${lanes[k] ?? ''}]`);
    }
} else if (!gaps.length) {
    console.log(`PASS  demo-lanes.json matches the proven lanes (${Object.keys(lanes).length} pages)`);
}
if (badges) fail++;

console.log(`\n${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
