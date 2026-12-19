# Doctor, health and troubleshooting

<ArtHero section />

Run one command to catch setup mistakes before your users do, and give each lane one health URL so you can see when it is down.

::: info At a glance
- **Does:** checks your setup for mistakes, and gives each lane one health URL.
- **Need it when:** something seems off, or you want to know a lane is down before users do.
- **Start with:** `php artisan laneshift:doctor`, see [Doctor](#doctor).
:::

## Set it up in 5 minutes

It is one command, so `laneshift:add` generates nothing. It prints the step and changes no file.

1. Preview: `php artisan laneshift:add doctor --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.` and `php artisan laneshift:doctor`.
2. Run `php artisan laneshift:doctor`.
3. Check it: it prints one line per check, such as `config valid`, `APP_KEY present`, `session driver 'database' supported`, `lane rust health (http://127.0.0.1:7001)`. A line that starts with `!` is a warning and one that starts with a cross failed; the last line says how many failed.
4. Undo: there is nothing to undo; it reads and changes nothing.

## Do this

### Doctor

```bash
# in your terminal
php artisan laneshift:doctor
```

::::: details Other options

### Health route

<ArtHero icon="health" />

Every lane answers it:

::: code-group
```php [PHP]
// nothing to add: the package registers the route for PHP
```
```rust [Rust]
let app: Router = Router::new()
    .route("/__laneshift/health", get(|| async { Json(json!({"ok": true, "lane": "rust"})) }));
```
```go [Go]
mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
    json.NewEncoder(w).Encode(map[string]any{"ok": true, "lane": "go"})
})
```
:::

:::::

## Check it works

Doctor: a healthy setup ends with `All good`. Stop a lane and run it again: that lane gets a `✘` and the command exits non-zero.

Start `laneshift:dev` first: doctor asks each lane for its health, and does not start them. On a new Laravel app (session driver `database`) you should see:

```text
✔ config valid
✔ APP_KEY present
✔ session driver 'database' supported
✔ table failed_jobs
✔ table migrations
✔ table jobs
✔ table sessions
✔ lane rust health (http://127.0.0.1:7001)
✔ lane go health (http://127.0.0.1:7002)
✔ exported config.json in sync
All good
```

With the `redis` driver the session line names it and the `jobs` and `sessions` tables are not checked. An app with contracts or Livewire prints one more line for each. If you wrote proxy rules with `laneshift:proxy --write`, a `nginx rules in sync` (or `caddy`, `traefik`, `apache`) line is added.

A failing run, with the Rust lane stopped, a route edited after the last export, and an old nginx file:

```text
✘ lane rust health (http://127.0.0.1:7001) — unreachable: cURL error 7: Failed to connect to 127.0.0.1:7001 after 0 ms: Could not connect to server (see https://curl.se/libcurl/c/libcurl-errors.html) for http://127.0.0.1:7001/__laneshift/health
✘ exported config.json in sync — stale or missing; run `php artisan laneshift:export-config`
✘ nginx rules in sync — /path/to/app/storage/laneshift/proxy/laneshift.nginx.conf is stale; run `php artisan laneshift:proxy nginx --write`
3 check(s) failed
```

A bad route map fails the first line, with the reason:

```text
✘ config valid — routes.2.path: {id} is Laravel route syntax and matches literally here; use * instead; routes.2.lane: 'node' is not a configured lane
```

Health:

```bash
curl -i http://127.0.0.1:8080/__laneshift/health
```

The proxy asks every lane. You get `503` if any lane is down.

::: warning Common mistakes
- **`502` from the proxy** — the lane is not running, or its URL or port differs from `lanes.*.url`. [Troubleshooting](#troubleshooting)
- **Health returns `503`** — at least one lane's `/__laneshift/health` failed. Start that lane, then run doctor again.
- **A config change is ignored** — invalid config is rejected and the old one kept. Check the proxy log, then send `SIGHUP`.
:::

## Try it

Break a setup on purpose and watch `laneshift:doctor` catch it.

<TryIt>

<DoctorLab/>

</TryIt>

## Troubleshooting

Start with `php artisan laneshift:doctor`.

| Symptom | Likely cause and fix |
|---|---|
| Route still answered by PHP | The JSON export is stale. Run `laneshift:export-config`. Check rule order: an earlier rule may match first. |
| `502` from the proxy | The lane is not running or its URL/port differs from `lanes.*.url`. |
| Lane sees no user | `APP_KEY` mismatch, wrong session store, or a config exported before you changed session settings. See [Compatibility](/compatibility). |
| `419` on POST | CSRF token not sent in `X-CSRF-TOKEN` / `X-XSRF-TOKEN` / `_token`, or session not found. |
| Cache misses between PHP and lane | Different key prefix (`CACHE_PREFIX` must not contain the Redis prefix) or Redis database. |
| Lane jobs never run | No lane worker consuming that queue, or the queue name differs. |
| Doctor: `failed_jobs` columns | Add the missing `uuid` column. |
| Shadow report is empty | Route lacks `shadow: true`, request is not GET/HEAD, sample is too low, or `report` path is not writable. |
| Config change ignored by proxy | Invalid config is rejected and the previous one kept; check the proxy log. Send `SIGHUP` to force reload. |
| Proxy health returns 503 | At least one lane's `/__laneshift/health` failed. |
| `401` from a lane with a valid token | `tokenable_type` differs from the configured provider model (check `Relation::morphMap()`), the token expired, or the timezone is not UTC. See [Sanctum](/features/sanctum). |
| `429` from `X-Served-By: proxy` | The edge `rate_limit` in the route map tripped. Raise it, or `redis-cli DEL` the `<prefix><hash>` key. |
| Edge and PHP limits do not share a counter | The proxy joins the Redis prefix and the cache prefix: `--cache-prefix` must be Laravel's `cache.prefix` alone, and a `REDIS_PREFIX` override must match Laravel's. See [rate limiting](/features/rate-limit). |
| A lane flag never turns on | The prefix differs, or `export-config` has not run since the Redis connections changed. See [flags](/features/flags-maintenance). |
| Lane answers while `php artisan down` | The lane has no maintenance middleware, or its down-file path is wrong (`LANESHIFT_DOWN_FILE`). |
| `503` on health during `down` (Go) | Add `/__laneshift/*` to `Maintenance.Except`. |
| SSE arrives in one burst | Something in front of the proxy buffers it, or PHP is not flushing (`ob_flush(); flush();`). See [streaming](/features/streaming). |
| SSE or WebSocket drops after 5 minutes of silence | `--stream-idle-timeout`. Send keep-alives or raise the flag. |
| No `trace_id` in lane logs | The lane has no tracing middleware; [`make:lane`](/features/make-lane) scaffolds do not include it. See [tracing](/features/tracing). |

:::: details How it matches Laravel

### Doctor checks

1. `config/laneshift.php` is valid
2. `APP_KEY` is present
3. the session driver is supported (`redis`, `database`, `file` or `cookie`); for `file` the directory is writable and you are reminded that lanes must share it
4. columns of `failed_jobs`, `jobs`, `sessions`, `migrations`
5. every lane URL answers `GET /__laneshift/health` with `{"ok":true,"lane":"…"}`
6. generated proxy rules match the route map

It also prints a warning (not a failure) `cache store is not Redis` when `CACHE_STORE` is not `redis`: flags, canary, the live fallback and the response cache cannot reach the lanes then.

The exit code is non-zero if any check fails, so it works in CI and deploy scripts:

```bash
php artisan laneshift:doctor || exit 1
```

See [Troubleshooting](#troubleshooting) for what each failure means.

### Health check

Every lane, in any language, serves:

```
GET /__laneshift/health  →  200 {"ok":true,"lane":"rust"}
```

`laneshift:doctor` calls it for each lane in the route map, and the proxy aggregates them at its own `/__laneshift/health` (503 if any is down).

On the PHP side the package registers this route and answers `{"ok":true,"lane":"php","maintenance":false}`, also during `artisan down`. To replace it, define the same route in your app, or set `'health_route' => false` in `config/laneshift.php`.

::::
