#!/usr/bin/env node
// Caddy, nginx, Traefik and Apache in Docker, each in front of the running demo lanes with the config that
// `laneshift:proxy` generates. Usage: node scripts/servers.mjs up|down   (check: node scripts/servers-check.mjs)
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

export const ROOT = fileURLToPath(new URL('..', import.meta.url));
export const DEMO = ROOT + 'demo';
export const LANES = { php: +(process.env.PHP_PORT || 8000), rust: +(process.env.RUST_PORT || 7001), go: +(process.env.GO_PORT || 7002) };
export const SERVERS = {
  caddy: { port: 9101, image: 'caddy', dest: '/etc/caddy/Caddyfile' },
  nginx: { port: 9102, image: 'nginx', dest: '/etc/nginx/conf.d/default.conf' },
  traefik: { port: 9103, image: 'traefik', dest: '/etc/laneshift.yml',
    args: ['--entrypoints.web.address=:80', '--providers.file.filename=/etc/laneshift.yml'] },
  apache: { port: 9104, image: 'httpd', dest: '/usr/local/apache2/conf/laneshift.conf' },
};

const HTTPD = ['mpm_event', 'authz_core', 'unixd', 'log_config', 'proxy', 'proxy_http', 'headers', 'rewrite', 'unique_id']
  .map((m) => `LoadModule ${m}_module modules/mod_${m}.so`).join('\n')
  + '\nUser www-data\nGroup www-data\nServerName localhost\nErrorLog /proc/self/fd/2\nInclude conf/laneshift.conf\n';

const docker = (...a) => execFileSync('docker', a, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();
export const remove = (name) => { try { docker('rm', '-f', name); } catch {} };

/** Environment that makes the demo's route map point at the lanes as a container sees them. */
export const laneEnv = (lanes) => ({ ...process.env, LANESHIFT_LISTEN: ':80',
  LANESHIFT_PHP_URL: `http://host.docker.internal:${lanes.php}`,
  LANE_RUST_URL: `http://host.docker.internal:${lanes.rust}`, LANE_GO_URL: `http://host.docker.internal:${lanes.go}` });

/** Creates and starts one server; the config is copied in, so the container outlives this checkout. Returns the host port. */
export function start(target, { name = `laneshift-${target}`, port = SERVERS[target].port, lanes = LANES, restart = 'unless-stopped' } = {}) {
  if (!existsSync(DEMO + '/vendor')) throw new Error('run `composer install` in demo/ first');
  const s = SERVERS[target];
  const out = `${DEMO}/.run/servers/${name}`;
  mkdirSync(out, { recursive: true });
  const conf = execFileSync('php', ['artisan', 'laneshift:proxy', target],
    { cwd: DEMO, env: { ...laneEnv(lanes), LANESHIFT_HTTPS_HOSTS: `${target}-laneshift.test` }, encoding: 'utf8' });
  writeFileSync(`${out}/conf${target === 'traefik' ? '.yml' : ''}`, conf);
  remove(name);
  docker('create', '--name', name, '--restart', restart, '-p', `127.0.0.1:${port}:80`, s.image, ...(s.args || []));
  docker('cp', `${out}/conf${target === 'traefik' ? '.yml' : ''}`, `${name}:${s.dest}`);
  if (target === 'apache') {
    writeFileSync(`${out}/httpd.conf`, HTTPD);
    docker('cp', `${out}/httpd.conf`, `${name}:/usr/local/apache2/conf/httpd.conf`);
  }
  docker('start', name);
  return +docker('port', name, '80/tcp').split('\n')[0].split(':').pop();
}

/** Resolves once the server answers anything but a gateway error. */
export async function ready(port, name) {
  for (let i = 0; i < 50; i++) {
    try { if ((await fetch(`http://127.0.0.1:${port}/lane/rust/ping`)).status < 500) return; } catch {}
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`${name} did not answer on :${port}; see \`docker logs ${name}\``);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const cmd = process.argv[2];
  if (!['up', 'down'].includes(cmd)) { console.error('usage: node scripts/servers.mjs up|down'); process.exit(2); }
  for (const target of Object.keys(SERVERS)) {
    if (cmd === 'down') { remove(`laneshift-${target}`); console.log(`removed laneshift-${target}`); continue; }
    const port = start(target);
    await ready(port, `laneshift-${target}`);
    console.log(`${target.padEnd(8)} http://127.0.0.1:${port}   https://${target}-laneshift.test`);
  }
}
