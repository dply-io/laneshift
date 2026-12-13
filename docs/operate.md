# Operate

Check that everything is up, find a failed request, and run it in production.

## Health

Every lane answers `GET /__laneshift/health`. The proxy asks all of them.

<div data-for-lane="rust">

```rust
.route("/__laneshift/health", get(|| async { r#"{"ok":true,"lane":"rust"}"# }))
```

</div>

<div data-for-lane="go">

```go
mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
    fmt.Fprint(w, `{"ok":true,"lane":"go"}`)
})
```

</div>

<div data-for-lane="php">

```php
if ($_SERVER['REQUEST_URI'] === '/__laneshift/health') exit('{"ok":true,"lane":"php"}');
```

</div>

<div data-for-lane="node">

```js
if (req.url === '/__laneshift/health') return res.end('{"ok":true,"lane":"node"}')
```

</div>

**Check:** `curl -i http://127.0.0.1:8080/__laneshift/health` is `503` if any lane is down.

<div data-for-app="laravel">

## Doctor

One command checks the config, `APP_KEY`, the session driver, the tables, every lane and any generated proxy rules. It exits non-zero on a problem, so put it in your deploy script.

```bash
php artisan laneshift:doctor
```

</div>

## Logs and tracing

The proxy writes one JSON line per request and gives it an id, sent on as `X-Laneshift-Request-Id` and `traceparent`.

<div data-for-app="laravel">

<div data-for-lane="rust">

Log it in the lane (the crate's `axum` feature):

```rust
let app = app.layer(axum::middleware::from_fn(laneshift::axum_support::trace_layer));
```

</div>

<div data-for-lane="go">

```go
tr, shutdown, err := laneshift.NewTracingFromConfig(cfg, "go", os.Stdout)
if err != nil {
	return err
}
defer shutdown(context.Background())
return http.ListenAndServe("127.0.0.1:7002", tr.Middleware(mux))
```

</div>

Set `OTEL_EXPORTER_OTLP_ENDPOINT` to export traces.

<div data-for-lane="rust">

The Rust crate exports to `http://` only.

</div>

</div>

**Check:** the response has `X-Laneshift-Request-Id`. The same value is in the proxy log.

## Console

A live page with requests, speed and errors per lane: `http://127.0.0.1:8080/__laneshift/console`. It answers only to the same machine unless you set a token (`--console-token`).

<div data-for-app="laravel">

`php artisan laneshift:top` shows the same in the terminal.

</div>

## Rate limit

The proxy can limit a route before it reaches any server. Start the proxy with `REDIS_URL` set.

<div data-for-app="laravel">

<div data-for-lane="rust">

```php
// config/laneshift.php, in 'routes'; then: php artisan laneshift:export-config
['path' => '/api/*', 'lane' => 'rust', 'rate_limit' => ['max' => 60, 'window' => 60]],
```

</div>

<div data-for-lane="go">

```php
// config/laneshift.php, in 'routes'; then: php artisan laneshift:export-config
['path' => '/api/*', 'lane' => 'go', 'rate_limit' => ['max' => 60, 'window' => 60]],
```

</div>

</div>

<div data-for-app="rails">

<div data-for-lane="rust">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/api/*", :rust, rate_limit: { max: 60, window: 60 }
```

</div>

<div data-for-lane="go">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/api/*", :go, rate_limit: { max: 60, window: 60 }
```

</div>

<div data-for-lane="php">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/api/*", :php, rate_limit: { max: 60, window: 60 }
```

</div>

<div data-for-lane="node">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/api/*", :node, rate_limit: { max: 60, window: 60 }
```

</div>

</div>

<div data-for-app="adonis">

<div data-for-lane="rust">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/api/*', lane: 'rust', rate_limit: { max: 60, window: 60 } },
```

</div>

<div data-for-lane="go">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/api/*', lane: 'go', rate_limit: { max: 60, window: 60 } },
```

</div>

<div data-for-lane="php">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/api/*', lane: 'php', rate_limit: { max: 60, window: 60 } },
```

</div>

</div>

**Check:** request 61 within a minute gets `429`.

<div data-for-app="laravel">

## Maintenance

`php artisan down` takes lane routes down too, in lanes built with `make:lane` or with the maintenance middleware of the lane library. Set `LANESHIFT_DOWN_FILE` if a lane does not run under `laneshift:dev` or Docker.

<div data-for-lane="go">

The Go middleware also takes health down: add `/__laneshift/*` to `Maintenance.Except`.

</div>

**Check:** run `php artisan down`, call a lane route (`503`), then `php artisan up`.

</div>

## Use your own proxy

<div data-for-app="laravel">

Instead of `laneshift-proxy`, generate rules for your web server. They cannot do shadow, canary or rate limits.

```bash
php artisan laneshift:proxy caddy    # or nginx, traefik; add --write to save
```

Tell Laravel to trust the proxy, so URLs use the public host.

</div>

<div data-for-app="rails adonis">

Run `laneshift-proxy` in front of your app and lane. Only the proxy should be able to reach them. Flags are in [Commands](/reference/commands#laneshift-proxy).

</div>

<div data-for-app="laravel">

## Docker compose

A development stack with PHP, your lanes, Redis and the proxy. It is not a production image.

```bash
php artisan laneshift:compose
docker compose -f docker-compose.laneshift.yml up --build
```

**Check:** `curl -i http://localhost:8080/__laneshift/health` returns `200`.

</div>

## Benchmarks

`laneshift-bench` measures the same endpoint in each lane. Run it from a checkout, in `proxy/`. Its flags are in [Commands](/reference/commands#laneshift-bench).

## Troubleshooting

| Symptom | Likely cause and fix |
|---|---|
| The route is still answered by your app | The route map was not exported again, or an earlier rule matches first. |
| The lane sees no user | The lane has another `APP_KEY` or `secret_key_base` export, or reads another session store. |
| `502` from the proxy | The lane is not running or its URL/port differs from the one in the route map. |
| Config change ignored by proxy | Invalid config is rejected and the previous one kept; check the proxy log. Send `SIGHUP` to force reload. |
| Proxy health returns 503 | At least one lane's `/__laneshift/health` failed. |
| SSE arrives in one burst | Something in front of the proxy buffers it, or the server is not flushing.  |
| SSE or WebSocket drops after 5 minutes of silence | `--stream-idle-timeout`. Send keep-alives or raise the flag. |

<div data-for-app="laravel">

Start with `php artisan laneshift:doctor`.

| Symptom | Likely cause and fix |
|---|---|
| `419` on POST | CSRF token not sent in `X-CSRF-TOKEN` / `X-XSRF-TOKEN` / `_token`, or session not found. |
| Cache misses between PHP and lane | Different key prefix (`CACHE_PREFIX` must not contain the Redis prefix) or Redis database. |
| Lane jobs never run | No lane worker consuming that queue, or the queue name differs. |
| Doctor: `failed_jobs` columns | Add the missing `uuid` column. |
| Shadow report is empty | Route lacks `shadow: true`, request is not GET/HEAD, sample is too low, or `report` path is not writable. |
| `401` from a lane with a valid token | `tokenable_type` differs from the configured provider model (check `Relation::morphMap()`), the token expired, or the timezone is not UTC.  |
| `429` from the proxy | The edge `rate_limit` in the route map tripped. Raise it, or `redis-cli DEL` the `<prefix><hash>` key. |
| A lane flag never turns on | The flag store is not Redis, the prefix differs, or `export-config` has not run since the Redis connections changed.  |
| Lane answers while `php artisan down` | The lane has no maintenance middleware, or its down-file path is wrong (`LANESHIFT_DOWN_FILE`). |

</div>
