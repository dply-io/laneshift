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
Content-Type: application/json
X-Laneshift-Lane: rust
X-Laneshift-Request-Id: 387f03a02a3836a3c975178435d0bed9
```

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
php artisan laneshift:proxy caddy   # or nginx, traefik, apache
```

Apache (httpd 2.4.47+) is also supported: include the file at server level, with `mod_proxy`, `mod_proxy_http`, `mod_headers`, `mod_rewrite` and `mod_unique_id` loaded.

All four overwrite or remove the `X-Forwarded-*` and laneshift headers a client sends. If a TLS front (a load balancer, say) sits before them, name its hosts in `LANESHIFT_HTTPS_HOSTS=shop.example` (comma-separated) so the lanes are told `https`. Behind a front, the lanes see the front's address as the client IP.

Request headers with `_` in the name are not forwarded to any lane, as nginx does by default.

`laneshift-proxy` trusts the last `X-Forwarded-For` entry from a front on the same machine. That front must append the visitor's address to the header, or replace the header with it. A front that passes a visitor's header through unchanged lets the visitor choose their own IP, and so dodge rate limits and canary stickiness.

To try all four in Docker against the running demo: `node scripts/servers.mjs up` (ports 9101 to 9104), `node scripts/servers-check.mjs`, then `node scripts/servers.mjs down`.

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

Generated snippets cannot do shadow requests, canaries, rate limits, response caching, the live fallback switch, failover to PHP, non-auth pins or hot reload. `laneshift:doctor` reports when the generated rules are out of sync with the route map.

::::
