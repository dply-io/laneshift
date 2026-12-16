#!/usr/bin/env node
// Checks the four servers from scripts/servers.mjs: (1) every route reaches the lane the route map names, through the
// running containers; (2) client-sent identity headers never reach a lane, seen by throwaway copies of each server in
// front of an echo backend. Exits 1 on any failure.
import { execFileSync } from 'node:child_process';
import http from 'node:http';
import { DEMO, LANES, SERVERS, laneEnv, ready, remove, start } from './servers.mjs';

let failures = 0, passes = 0;
const check = (ok, what) => { if (ok) passes++; else { failures++; console.log('FAIL ' + what); } };

// one sample per route and method; the expected lane is RouteMap::laneFor, with auth paths on PHP
const PHP = `
require 'vendor/autoload.php';
(require 'bootstrap/app.php')->make(Illuminate\\Contracts\\Console\\Kernel::class)->bootstrap();
$map = app(Laneshift\\RouteMap::class);
$auth = '#^'.str_replace('#', '\\\\#', Laneshift\\AuthPins::regex()).'$#i';
$out = [['GET', '/__nothing'], ['GET', '/login'], ['POST', '/logout'], ['GET', '/lane/php/ping'], ['GET', '/lane/rust/ping'], ['GET', '/lane/go/ping']];
foreach ($map->routes() as $r) foreach ($r['methods'] ?? ['GET'] as $m) $out[] = [strtoupper($m), str_replace('*', 'zz', $r['path'])];
echo json_encode(array_map(fn ($s) => [...$s, preg_match($auth, $s[1]) ? 'php' : $map->laneFor($s[1], $s[0])], $out));`;
const samples = JSON.parse(execFileSync('php', ['-r', PHP], { cwd: DEMO, env: laneEnv(LANES), encoding: 'utf8' }));

const request = (port, path, { method = 'GET', headers = {} } = {}) => new Promise((resolve, reject) => {
  const req = http.request({ host: '127.0.0.1', port, path, method, headers, agent: false }, (res) => {
    let body = '';
    const done = () => { res.destroy(); resolve({ status: res.statusCode, headers: res.headers, body }); };
    if (res.headers['content-type']?.startsWith('text/event-stream')) return res.once('data', (d) => { body += d; done(); });
    res.on('data', (d) => (body += d)).on('end', done);
  });
  req.on('upgrade', (res, socket) => { socket.destroy(); resolve({ status: res.statusCode, headers: res.headers, body: '' }); });
  req.on('error', reject).setTimeout(8000, () => req.destroy(new Error(`timeout ${method} ${path}`)));
  req.end();
});

for (const [name, { port }] of Object.entries(SERVERS)) {
  const before = failures;
  try {
    for (const [method, path, lane] of samples) {
      const r = await request(port, path, { method });
      check(r.headers['x-laneshift-lane'] === lane, `${name} ${method} ${path}: lane ${r.headers['x-laneshift-lane']}, expected ${lane} (${r.status})`);
      check(r.status < 502 || r.status > 504, `${name} ${method} ${path}: gateway error ${r.status}`);
    }
    for (const lane of ['php', 'rust', 'go']) { // the lane's own answer, not only the header the server added
      const r = await request(port, `/lane/${lane}/ping`);
      check(r.status === 200 && JSON.parse(r.body).lane === lane, `${name} /lane/${lane}/ping answered by ${r.body.slice(0, 80)}`);
    }
    for (const lane of ['rust', 'go']) {
      const sse = await request(port, `/lane/${lane}/sse`);
      check(sse.status === 200 && sse.body.includes('data:'), `${name} SSE ${lane}: ${sse.status}`);
      const ws = await request(port, `/lane/${lane}/ws`, { headers: { Connection: 'Upgrade', Upgrade: 'websocket',
        'Sec-WebSocket-Version': '13', 'Sec-WebSocket-Key': 'dGhlIHNhbXBsZSBub25jZQ==', Origin: `http://127.0.0.1:${port}`, Host: `127.0.0.1:${port}` } });
      check(ws.status === 101, `${name} websocket ${lane}: ${ws.status}`);
    }
  } catch (e) {
    check(false, `${name}: ${e.message}`);
  }
  console.log(`${name.padEnd(8)} routing: ${failures - before ? failures - before + ' failed' : 'ok'}`);
}

// ---- headers: what a lane receives ----
const echoes = {}, ports = {};
for (const lane of ['php', 'rust', 'go']) {
  echoes[lane] = http.createServer((req, res) => {
    res.writeHead(200, { 'Content-Type': 'application/json', 'X-Laneshift-Lane': 'liar', 'X-Laneshift-Cache-Tags': 'secret' });
    res.end(JSON.stringify({ upstream: lane, url: req.url, headers: req.headers }));
  });
  await new Promise((r) => echoes[lane].listen(0, '127.0.0.1', r));
  ports[lane] = echoes[lane].address().port;
}
const SPOOF = {
  'X-Laneshift-Lane': 'evil', 'X-Laneshift-Request-Id': 'evil-id', 'X-Laneshift-Force-Lane': 'go', 'X-Laneshift-Trace-Id': 'evil-trace',
  'X-Forwarded-For': '9.9.9.9', 'X-Forwarded-Host': 'evil.example', 'X-Forwarded-Proto': 'gopher', 'X-Forwarded-Port': '6666',
  'X-Forwarded-Prefix': '/evil', 'X-Real-Ip': '9.9.9.9', Forwarded: 'for=9.9.9.9;host=evil.example',
};
for (const target of Object.keys(SERVERS)) {
  const name = `laneshift-echo-${target}`, before = failures;
  try {
    const port = start(target, { name, port: 0, lanes: ports, restart: 'no' });
    await ready(port, name);
    const tlsHost = `${target}-laneshift.test`;
    for (const [path, lane] of [['/lane/rust/ping', 'rust'], ['/lane/go/ping', 'go'], ['/__nothing', 'php'], ['/login', 'php']]) {
      for (const [host, proto] of [[`127.0.0.1:${port}`, 'http'], [tlsHost, 'https']]) {
        const r = await request(port, path, { headers: { ...SPOOF, Host: host } });
        const at = `${target} ${path} Host ${host}`;
        const got = JSON.parse(r.body), h = got.headers;
        check(got.upstream === lane && h['x-laneshift-lane'] === lane, `${at}: upstream ${got.upstream}, lane header ${h['x-laneshift-lane']}`);
        check(h['x-laneshift-request-id'] !== 'evil-id', `${at}: client request id passed`);
        check(h['x-forwarded-for'] && !/9\.9\.9\.9|,/.test(h['x-forwarded-for']), `${at}: X-Forwarded-For ${h['x-forwarded-for']}`);
        check(h['x-forwarded-host'] === host, `${at}: X-Forwarded-Host ${h['x-forwarded-host']}`);
        check(h['x-forwarded-proto'] === proto, `${at}: X-Forwarded-Proto ${h['x-forwarded-proto']}`);
        for (const k of ['forwarded', 'x-forwarded-port', 'x-forwarded-prefix', 'x-real-ip', 'x-laneshift-force-lane', 'x-laneshift-trace-id']) {
          check(h[k] === undefined, `${at}: ${k} reached the lane as ${h[k]}`);
        }
        check(r.headers['x-laneshift-lane'] === lane && !('x-laneshift-cache-tags' in r.headers),
          `${at}: response lane ${r.headers['x-laneshift-lane']}, cache tags ${r.headers['x-laneshift-cache-tags']}`);
      }
    }
    // the lane must get the bytes the client sent: a decoded and re-encoded path is a different request
    for (const path of ['/search%20x?q=a%26b&r=%2F', '/search/a%3Fb', '/search/a%23b', '/search/%2541', '/search/a%252Fb', '/__nothing%3F', '/search/a+b;c=1']) {
      const r = await request(port, path);
      const url = r.status === 200 ? JSON.parse(r.body).url : `status ${r.status}`;
      check(url === path, `${target} encoded URL changed: ${path} -> ${url}`);
    }
    // PHP reads X_Forwarded_Host and X-Forwarded-Host as one variable
    for (const path of ['/lane/rust/ping', '/__nothing']) {
      const spoof = Object.fromEntries(Object.entries(SPOOF).flatMap(([k, v]) =>
        [[k.replaceAll('-', '_'), v], [k.replace(/-(?=[^-]*$)/, '_'), v]]).filter(([k]) => k.includes('_')));
      const r = await request(port, path, { headers: spoof });
      const bad = r.status === 200 ? Object.keys(JSON.parse(r.body).headers).filter((k) => k.includes('_')) : [];
      check(bad.length === 0, `${target} ${path}: underscore headers reached the lane: ${bad.join(' ')}`);
    }
  } catch (e) {
    check(false, `${target} echo: ${e.message}`);
  } finally {
    remove(name);
  }
  console.log(`${target.padEnd(8)} headers: ${failures - before ? failures - before + ' failed' : 'ok'}`);
}
Object.values(echoes).forEach((s) => s.close().closeAllConnections());
console.log(`${passes} passed, ${failures} failed`);
process.exit(failures ? 1 : 0);
