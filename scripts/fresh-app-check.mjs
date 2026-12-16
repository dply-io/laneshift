#!/usr/bin/env node
// A new user's first five minutes: a throwaway Laravel app requires this checkout, runs laneshift:install and
// laneshift:make:lane (rust and go), then laneshift:dev, and every lane must answer through the proxy.
//   node scripts/fresh-app-check.mjs [--keep]     Needs php, composer, go, cargo, redis-server. Exit 1 on any failure.
// Everything runs on free ports with a private Redis; nothing on the default ports is touched.
import { spawn, spawnSync } from 'node:child_process';
import { appendFileSync, existsSync, mkdtempSync, rmSync } from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const tmp = mkdtempSync('/private/tmp/laneshift-fresh-');
const app = join(tmp, 'app');
const env = { ...process.env, PATH: `${tmp}/bin:${process.env.PATH}` };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const children = [];
let failed = 0;

const report = (ok, what) => { console.log(`${ok ? 'PASS' : 'FAIL'}  ${what}`); if (!ok) failed++; return ok; };
function run(cmd, args, cwd = app) {
    const r = spawnSync(cmd, args, { cwd, env, encoding: 'utf8' });
    const out = `${r.stdout ?? ''}${r.stderr ?? ''}${r.error?.message ?? ''}`;
    if (!report(r.status === 0, `${cmd} ${args.join(' ')}`)) throw new Error(out.slice(-4000));
    return out;
}
const freePort = () => new Promise(done => {
    const s = net.createServer().listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => done(port)); });
});
const listening = port => new Promise(done => {
    const s = net.connect(port, '127.0.0.1', () => { s.destroy(); done(true); }).on('error', () => done(false));
});
const get = url => new Promise(done => {
    http.get(url, { timeout: 5000 }, res => { res.resume(); done({ status: res.statusCode, lane: res.headers['x-laneshift-lane'] }); })
        .on('timeout', function () { this.destroy(); }).on('error', e => done({ status: e.code ?? e.message }));
});
function start(cmd, args, cwd) {
    // its own process group, so the backstop below can take everything with it
    const p = spawn(cmd, args, { cwd, env, detached: true, stdio: ['ignore', 'pipe', 'pipe'] });
    p.log = '';
    for (const s of [p.stdout, p.stderr]) s.on('data', d => { p.log += d; });
    children.push(p);
    return p;
}
function killAll() {
    for (const p of children) { try { process.kill(-p.pid, 'SIGKILL'); } catch { /* already gone */ } }
}
for (const sig of ['SIGINT', 'SIGTERM']) process.on(sig, () => { killAll(); process.exit(130); });

try {
    const [redis, php, rust, go, proxy] = await Promise.all(Array.from({ length: 5 }, freePort));
    Object.assign(env, {
        REDIS_HOST: '127.0.0.1', REDIS_PORT: String(redis), REDIS_URL: `redis://127.0.0.1:${redis}`,
        LANESHIFT_PHP_URL: `http://127.0.0.1:${php}`, LANESHIFT_RUST_URL: `http://127.0.0.1:${rust}`,
        LANESHIFT_GO_URL: `http://127.0.0.1:${go}`, LANESHIFT_LISTEN: `127.0.0.1:${proxy}`,
    });
    if (!existsSync('/Users/Shared/DBngin/redis/7.0.0/bin/redis-server') && spawnSync('redis-server', ['-v'], { env }).error) {
        throw new Error('redis-server is not on PATH');
    }
    env.PATH += ':/Users/Shared/DBngin/redis/7.0.0/bin';
    start('redis-server', ['--port', String(redis), '--bind', '127.0.0.1', '--dir', tmp, '--save', '', '--appendonly', 'no'], tmp);

    run('composer', ['create-project', '--no-interaction', '--quiet', 'laravel/laravel', 'app'], tmp);
    // `artisan serve` gives its workers the values in .env, not ours, so ours have to be in there too
    appendFileSync(join(app, '.env'), `\nREDIS_PORT=${redis}\nREDIS_URL=redis://127.0.0.1:${redis}\n`);
    run('composer', ['config', 'repositories.laneshift', 'path', root]);
    run('composer', ['require', '--no-interaction', '--quiet', 'dply-io/laneshift:@dev']);
    run('go', ['build', '-o', `${tmp}/bin/laneshift-proxy`, '.'], join(root, 'proxy'));
    run('php', ['artisan', 'laneshift:install', '--no-interaction']);
    for (const [kind, name] of [['rust', 'reports'], ['go', 'exports']]) {
        const out = run('php', ['artisan', 'laneshift:make:lane', kind, name, '--no-interaction']);
        report(out.includes('wired config/laneshift.php'), `make:lane ${kind} ${name} wired the config`);
    }
    // built up front so a compile error is its own failure and does not look like a lane that never answered
    run('cargo', ['build', '--quiet'], join(app, 'lanes/reports'));
    run('go', ['build', './...'], join(app, 'lanes/exports'));

    const dev = start('php', ['artisan', 'laneshift:dev'], app);
    const want = [['/', 'php'], ['/reports/x', 'rust'], ['/exports/x', 'go']];
    let got = [];
    for (const end = Date.now() + 120_000; Date.now() < end && dev.exitCode === null; await sleep(500)) {
        got = await Promise.all(want.map(([path]) => get(`http://127.0.0.1:${proxy}${path}`)));
        if (got.every((r, i) => r.status === 200 && r.lane === want[i][1])) break;
    }
    want.forEach(([path, lane], i) => report(got[i]?.status === 200 && got[i].lane === lane,
        `GET ${path} -> ${got[i]?.status} by ${got[i]?.lane ?? 'none'}, want 200 by ${lane}`));

    process.kill(dev.pid, 'SIGINT'); // Ctrl-C: laneshift:dev itself has to stop what it started
    let open = [];
    for (const end = Date.now() + 15_000; Date.now() < end; await sleep(300)) {
        const up = await Promise.all([php, rust, go, proxy].map(listening));
        open = ['php', 'rust', 'go', 'proxy'].filter((_, i) => up[i]);
        if (!open.length && dev.exitCode !== null) break;
    }
    report(!open.length && dev.exitCode !== null, `laneshift:dev stopped everything (still up: ${open.join(', ') || 'nothing'}, exit ${dev.exitCode})`);
    if (failed) console.log(dev.log.slice(-4000));
} catch (e) {
    failed++;
    console.log(e.message);
} finally {
    killAll();
    if (process.argv.includes('--keep')) console.log(`kept ${tmp}`); else rmSync(tmp, { recursive: true, force: true });
}
console.log(failed ? `${failed} failed` : 'fresh app: all passed');
process.exit(failed ? 1 : 0);
