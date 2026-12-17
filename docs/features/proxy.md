# Proxy rules

Put PHP, Rust and Go behind one address, so visitors never see which one answered.

::: info At a glance
- **Does:** sends each request to PHP, Rust or Go from one address, using your route map.
- **Need it when:** more than one lane serves your app and visitors should see a single site.
- **Start with:** `laneshift-proxy --listen 127.0.0.1:8080 --config storage/laneshift/config.json --php http://127.0.0.1:8000`
:::

## Do this

First: [Before you start](/quick-start#before-you-start).

::: code-group
```bash [PHP]
# start the proxy next to PHP
laneshift-proxy --listen 127.0.0.1:8080 \
  --config storage/laneshift/config.json \
  --php http://127.0.0.1:8000
```
```rust [Rust]
// nothing to add: listen on the URL the route map gives this lane (scaffold: port 7001)
```
```go [Go]
// nothing to add: listen on the URL the route map gives this lane (scaffold: port 7002)
```
:::

## Check it works

Call a route you gave to a lane:

```bash
curl -s -D - -o /dev/null "http://127.0.0.1:8080/search"
```

`X-Laneshift-Lane` names the server that answered. You should see something like this:

```text
HTTP/1.1 200 OK
Content-Length: 30
Content-Type: text/plain
Server-Timing: lane;desc="rust"
X-Laneshift-Lane: rust
X-Laneshift-Request-Id: 84d84bec8c5260c02da4ba3b99180a6f
X-Laneshift-Trace-Id: 562fe550f0d4cbfbfef7d839bfc47fb1
```

(`Content-Type` is what your lane sends.) With the lane stopped, the proxy answers `502` with the body `laneshift: lane rust unavailable` and logs `lane rust: dial tcp 127.0.0.1:7001: connect: connection refused`. `laneshift-proxy` has to be started with the flags above; `laneshift:dev` does that for you.

::: warning Common mistakes
- **`/api*` also catches `/apiary`** — glob `*` crosses `/`. Use `/api/*`. [Compatibility](/compatibility#other)
- **Shadow does nothing behind Caddy, Nginx, Traefik or Apache** — their snippets cannot shadow requests. Use `laneshift-proxy`. [Caddy, Nginx, Traefik](#caddy-nginx-traefik)
- **URLs use the wrong host** — configure Laravel's trusted proxies for `X-Forwarded-*`. [Compatibility](/compatibility#other)
:::

## Try it

Edit a route map and get the proxy, Caddy, Nginx, Traefik and Apache config.

<TryIt>

<ProxyRulesGenerator/>

</TryIt>

:::: details How it matches Laravel

Two ways to route traffic. Both read the same route map.

### laneshift-proxy (recommended)

It hot-reloads on config change, never drops to an invalid config, falls back to PHP, and supports [shadow requests](/features/shadow#shadow-requests). Flags are in the [command reference](/reference/commands#laneshift-proxy).

### Caddy, Nginx, Traefik

```bash
php artisan laneshift:proxy caddy   # or nginx, traefik, apache: prints the rules
php artisan laneshift:proxy nginx --write
```

`--write` saves the file under `storage/laneshift/proxy/` and prints `Wrote …/storage/laneshift/proxy/laneshift.nginx.conf`. The files are `Caddyfile`, `nginx.conf`, `traefik.yml` and `apache.conf` in that folder, each with a `laneshift.` prefix except the Caddyfile (as the `Wrote` line shows). An unknown target prints `Unknown target 'bogus' (caddy|nginx|traefik|apache)`, and an invalid route map prints `Invalid config; run laneshift:doctor`; both exit 1.

The rules listen on `proxy.listen` (`LANESHIFT_LISTEN`, default `127.0.0.1:8080`) and send to the URLs in `lanes` and `php.url`, so set those to your real addresses first. Wire the file in:

| Server | How |
|---|---|
| Caddy | Use the file as your `Caddyfile`, or `import` it: `caddy run --config storage/laneshift/proxy/Caddyfile` |
| Nginx | `include /path/to/app/storage/laneshift/proxy/laneshift.nginx.conf;` inside `http { }`, then `nginx -t && nginx -s reload` |
| Traefik | Point the file provider at it: `--providers.file.filename=…/laneshift.traefik.yml` |
| Apache | `Include /path/to/app/storage/laneshift/proxy/laneshift.apache.conf` at server level, then `apachectl configtest` |

Apache (httpd 2.4.47+) needs `mod_proxy`, `mod_proxy_http`, `mod_headers`, `mod_rewrite` and `mod_unique_id` loaded (`mod_proxy_wstunnel` for WebSocket).

Real run of the nginx and Apache files against the lanes of a new app (nginx 1.31.2, Apache 2.4.68), asking for two lane routes, `/` and `/login` (the app has no login page, hence the 404):

```text
/search?q=a  200  X-Laneshift-Lane: rust
/export/x    200  X-Laneshift-Lane: go
/            200  X-Laneshift-Lane: php
/login       404  X-Laneshift-Lane: php
```

Login, logout, register and password paths are pinned to PHP (see [Sessions](/features/sessions)), so the generated rules carry an extra regular expression that keeps them off the lanes. `/__laneshift/health` through these servers reaches PHP only; the combined answer for all lanes is `laneshift-proxy`'s own.

All four overwrite or remove the `X-Forwarded-*` and laneshift headers a client sends. If a TLS front (a load balancer, say) sits before them, name its hosts in `LANESHIFT_HTTPS_HOSTS=shop.example` (comma-separated) so the lanes are told `https`. Behind a front, the lanes see the front's address as the client IP.

Request headers with `_` in the name are not forwarded to any lane, as nginx does by default.

`laneshift-proxy` trusts the last `X-Forwarded-For` entry from a front on the same machine. That front must append the visitor's address to the header, or replace the header with it. A front that passes a visitor's header through unchanged lets the visitor choose their own IP, and so dodge rate limits and canary stickiness.

To try all four in Docker against the running demo: `node scripts/servers.mjs up` (ports 9101 to 9104), `node scripts/servers-check.mjs`, then `node scripts/servers.mjs down`.

The idea in each server's own words (a sketch: the generated files also strip the headers a client must not set, add `X-Laneshift-Lane` and a request id, and keep the auth paths on PHP):

::: code-group
```caddy [Caddy]
@search path_regexp ^/search
reverse_proxy @search 127.0.0.1:7001
reverse_proxy 127.0.0.1:8000
```
```nginx [Nginx]
location ~ ^/search { proxy_pass http://127.0.0.1:7001; }
location /          { proxy_pass http://127.0.0.1:8000; }
```
```yaml [Traefik]
http:
  routers:
    search: { rule: "PathPrefix(`/search`)", service: rust }
  services:
    rust: { loadBalancer: { servers: [{ url: "http://127.0.0.1:7001" }] } }
```
:::

Apache has no short form: its file is `RewriteRule … [P,L,E=LANESHIFT_LANE:rust]` lines, one per route, plus the header rules. Generate it and read it.

What the generator really writes for the first lane (nginx, abridged):

```nginx
upstream laneshift_rust { server 127.0.0.1:7001; }
upstream laneshift_php { server 127.0.0.1:8000; }
map "$request_method:$uri" $laneshift_lane {
default php;
"~(?s)^[A-Z]+:/search.*$" rust;
}
server {
listen 127.0.0.1:8080;
location / {
proxy_set_header X-Laneshift-Lane $laneshift_lane;
add_header X-Laneshift-Lane $laneshift_lane always;
proxy_pass http://laneshift_$laneshift_lane;
}
}
```

If a lane is down these servers answer with their own error page (often `502`); only `laneshift-proxy` can fail a GET over to PHP.

Generated snippets cannot do shadow requests, canaries, rate limits, response caching, the live fallback switch, failover to PHP, non-auth pins or hot reload. `laneshift:doctor` reports when the generated rules are out of sync with the route map.

::::
