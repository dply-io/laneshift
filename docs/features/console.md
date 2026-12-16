# Live console and `laneshift:top`

A live view of what each lane is doing right now: requests per second, speed and errors. Use it while you move routes.

::: info At a glance
- **Does:** shows each lane's requests per second, speed and errors, in a browser page or the terminal.
- **Need it when:** you are moving routes and want to see right away how each lane copes.
- **Start with:** `php artisan laneshift:top`
:::

## Do this

Under `laneshift:dev`, open `http://127.0.0.1:8080/__laneshift/console` in a browser on the same machine, or use the terminal:

```bash
php artisan laneshift:top
```

To read the same numbers from code:

::: code-group
```php [PHP]
$stats = Laneshift\Top::fetch('http://127.0.0.1:8080/__laneshift/stats', config('laneshift.console.token'));
[$head, $rows] = Laneshift\Top::lanes($stats);
```
```rust [Rust]
// Any HTTP client works: the stats are plain JSON.
let stats: serde_json::Value = reqwest::get("http://127.0.0.1:8080/__laneshift/stats").await?.json().await?;
```
```go [Go]
res, _ := http.Get("http://127.0.0.1:8080/__laneshift/stats")
var stats map[string]any
json.NewDecoder(res.Body).Decode(&stats)
```
:::

## Check it works

```bash
php artisan laneshift:top --once
```

It prints one snapshot and exits. Send a few requests first so there is something to count.

You should see something like this (numbers differ, route table trimmed):

```text
laneshift top  http://127.0.0.1:8080/__laneshift/stats  uptime 1h 07m 34s

+------+-----+--------+--------+--------+--------+----------+
| lane | rps | p50    | p95    | p99    | errors | inflight |
+------+-----+--------+--------+--------+--------+----------+
| go   | 0.0 | 0.0 ms | 0.0 ms | 0.0 ms | 0      | 0        |
| php  | 0.0 | 0.0 ms | 0.0 ms | 0.0 ms | 36     | 0        |
| rust | 0.0 | 0.0 ms | 0.0 ms | 0.0 ms | 3      | 0        |
+------+-----+--------+--------+--------+--------+----------+

+----------------------------+------+------+---------+-----------+-------------+
| route                      | lane | hits | canary  | cache hit | shadow diff |
+----------------------------+------+------+---------+-----------+-------------+
| /search*                   | rust | 3    | -       | -         | -           |
| /demo/canary-live/hit      | php  | 0    | 0% go   | -         | -           |
...
```

::: warning Common mistakes
- **The console is refused, even from your own machine** — without a token it is closed unless the proxy runs with `--console-local` (`laneshift:dev` does), and a request with `X-Forwarded-For`, `Forwarded`, `X-Forwarded-Host` or `X-Real-IP` is refused then too. Set a token. [Access rules](#access-rules-in-detail)
- **`/stats` or `/stream` says no with `?token=`** — those two never take the token in the URL. Send `Authorization: Bearer <token>`.
:::

## Try it

A simulated console: lane speed, route hits, canary and cache.

<TryIt>

<LiveConsole/>

</TryIt>

:::: details How it matches Laravel

The proxy serves `GET /__laneshift/console` (HTML), `GET /__laneshift/stats` (JSON: per lane `rps, p50, p95, p99, errors, inflight`; per route `lane, hits, canary, cache hit rate, shadow diff rate`; uptime) and `GET /__laneshift/stream` (SSE, one snapshot a second). Access is `Authorization: Bearer <token>` when `console.token` is set; without one it is closed, unless `--console-local` lets local requests in. `GET /__laneshift/fallback` follows the same rules.

```php
// config/laneshift.php
'console' => ['token' => env('LANESHIFT_CONSOLE_TOKEN')],   // exported to config.json as console: {token}
```

```bash
php artisan laneshift:top                    # refreshes every second
php artisan laneshift:top --once --url=http://127.0.0.1:8080/__laneshift/stats --token=secret
```

The URL defaults to `http://<laneshift.proxy.listen>/__laneshift/stats` and the token to `laneshift.console.token`.

Demo: `/demo/console`.

### Other `config.json` sections (`laneshift:export-config`)

`disks` (local and s3 from `config/filesystems.php`), `broadcast` (the default reverb/pusher connection from `config/broadcasting.php`) and `console` are added to the exported file. `disks` and `broadcast` contain secrets, so the file is written with mode `0600`.

### Access rules in detail

- No token: closed. With `--console-local` or `LANESHIFT_CONSOLE_LOCAL=1` (never behind a reverse proxy: a plain `proxy_pass` looks local), loopback peers asking for a loopback `Host` (`localhost`, `127.x`, `::1`) get in. A request that carries `X-Forwarded-For`, `Forwarded`, `X-Forwarded-Host` or `X-Real-IP` is refused even from loopback, because a local TLS terminator makes every visitor look local. Set a token to use the console through one.
- Token set: required from everyone, loopback included, as `Authorization: Bearer <token>`. For a browser the page alone also opens as `/__laneshift/console?token=...`; it moves the token into `sessionStorage` and sends the header from then on. `/stats` and `/stream` never accept the token in the URL. The proxy also takes `--console-token` / `$LANESHIFT_CONSOLE_TOKEN`.
- `rps` is averaged over 5 s, percentiles cover the last 60 s, cache hits are counted per route and not as lane requests, console requests are not counted. Keyboard: `p` pauses the page.

::::
