# Troubleshooting

Start with `php artisan laneshift:doctor`.

| Symptom | Likely cause and fix |
|---|---|
| Route still answered by PHP | The JSON export is stale. Run `laneshift:export-config`. Check rule order: an earlier rule may match first. |
| `502` from the proxy | The lane is not running or its URL/port differs from `lanes.*.url`. |
| Lane sees no user | `APP_KEY` mismatch, wrong session store, or `SESSION_SERIALIZATION=json`. See [Compatibility](/compatibility). |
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
| A lane flag never turns on | The flag store is not Redis, the prefix differs, or `export-config` has not run since the Redis connections changed. See [flags](/features/flags-maintenance). |
| Lane answers while `php artisan down` | The lane has no maintenance middleware, or its down-file path is wrong (`LANESHIFT_DOWN_FILE`). |
| `503` on health during `down` (Go) | Add `/__laneshift/*` to `Maintenance.Except`. |
| SSE arrives in one burst | Something in front of the proxy buffers it, or PHP is not flushing (`ob_flush(); flush();`). See [streaming](/features/streaming). |
| SSE or WebSocket drops after 5 minutes of silence | `--stream-idle-timeout`. Send keep-alives or raise the flag. |
| No `trace_id` in lane logs | The lane has no tracing middleware; [`make:lane`](/features/make-lane) scaffolds do not include it. See [tracing](/features/tracing). |
