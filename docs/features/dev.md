# Dev server

One command starts PHP, your lanes and the proxy, with all their output in one place. Use it for local work.

::: info At a glance
- **Does:** starts PHP, your lanes and the proxy together and shows their output in one place.
- **Need it when:** you are working on the app on your own machine.
- **Start with:** `php artisan laneshift:dev`
:::

## Set it up in 5 minutes

It is one command, so `laneshift:add` generates nothing. It prints the step and changes no file.

1. Preview: `php artisan laneshift:add dev --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.` and `php artisan laneshift:dev`.
2. Run `php artisan laneshift:dev` (you need `laneshift-proxy` on your `PATH`, see [Proxy rules](/features/proxy), and a route that points at a lane, see [Route map](/features/route-map)).
3. Check it: [Check it works](#check-it-works) shows the log lines to expect; then open `http://127.0.0.1:8080/__laneshift/health`.
4. Undo: there is nothing to undo; Ctrl-C stops everything it started.

## Do this

See [Before you start](/quick-start#before-you-start) (the proxy has to be built and on your `PATH`), then:

What you need first: a route that points at each lane you want, a lane project to run (`laneshift:install` or [`make:lane`](/features/make-lane)), and `laneshift-proxy` on your `PATH`. No Redis is needed unless your lanes use it.

::: code-group
```bash [PHP]
php artisan laneshift:dev
```
```bash [Rust]
# runs `cargo run` in the Rust lane's directory (dev.lanes.rust)
php artisan laneshift:dev
```
```bash [Go]
# runs `go run .` in the Go lane's directory (dev.lanes.go)
php artisan laneshift:dev
```
:::

It validates the route map (and prints the errors and stops if it is invalid), writes `storage/laneshift/config.json`, then starts `artisan serve`, each lane a route uses, and the proxy. The proxy waits until PHP and the lanes accept connections.

## Check it works

```text
laneshift dev: http://127.0.0.1:8080 (Ctrl-C to stop)
[rust] Finished `dev` profile [unoptimized + debuginfo] target(s) in 0.55s
[rust] Running `target/debug/lane-rust`
[rust] rust lane listening on 127.0.0.1:7001
[go] 2026/12/17 07:37:31 go lane listening on 127.0.0.1:7002
[php] INFO Server running on [http://127.0.0.1:8000].
[proxy] 2026/12/17 07:37:32 laneshift-proxy listening on 127.0.0.1:8080 (2 routes)
```

Open `http://127.0.0.1:8080`. Each log line starts with `[php]`, `[rust]`, `[go]` or `[proxy]`; the proxy also logs one JSON line per request (`lane`, `route`, `status`, `request_id`). Only lanes that the config sends traffic to are started: the `lane` of a route, a canary lane and the `fallback_lane`. Ctrl-C stops everything it started. The lanes get `PORT`, `SERVER_HOST`, `SERVER_PORT`, `LANESHIFT_CONFIG`, `LANESHIFT_LANE` and `LANESHIFT_DOWN_FILE`, and inherit your environment (`APP_KEY`, `REDIS_URL`).

Options, config keys and defaults:

| Option or key | Default | Meaning |
|---|---|---|
| `--no-serve` | off | Do not start `artisan serve`. Serve PHP yourself at `php.url` (`LANESHIFT_PHP_URL`, default `http://127.0.0.1:8000`). |
| `--no-proxy` | off | Do not start the proxy; run it or Caddy, Nginx, Apache or Traefik yourself. |
| `dev.lanes.<name>.command`, `.cwd` | `cargo run`, `go run .`; `lanes/rust`, `lanes/go` | What starts a lane and where. `make:lane` changes the `cwd`. |
| `dev.proxy.command` | `laneshift-proxy -config {config} -listen {listen} -php {php}` | `{config}`, `{listen}` and `{php}` are filled in. An empty `command` starts no proxy. |
| `dev.wait` | `60` | Seconds the proxy waits for PHP and the lanes before it starts anyway. |
| `proxy.listen` (`LANESHIFT_LISTEN`) | `127.0.0.1:8080` | Where the proxy listens. |

::: warning Common mistakes
- **A lane did not start** — `laneshift:dev` only starts lanes that a route, a canary or `fallback_lane` names. Add a route that points at it. [Limits](/reference/limits#dev-server)
- **`[proxy] sh: line 0: exec: laneshift-proxy: not found`** — build the proxy and put it on your `PATH`. [Quick start](/quick-start#_1-install)
- **`listen tcp 127.0.0.1:8080: bind: address already in use`** (a lane), `laneshift-proxy cannot listen on 127.0.0.1:8080: … address already in use` (proxy), `Failed to listen on 127.0.0.1:8000 (reason: Address already in use)` (PHP), or `Failed to listen on 127.0.0.1:8000 (reason: Address already in use)` (PHP) — something else uses the port. Stop it, or change `LANESHIFT_LISTEN` or the lane URL.
- **`502` from the proxy while one lane's log shows a compile error** — the lane did not build. Fix it in the lane's directory; the others keep running, and `laneshift:dev` does not restart a lane that exited.
- **After `make:lane` the starter lane no longer runs** — `dev.lanes.<kind>.cwd` now points at the new project. [make:lane](/features/make-lane#laneshift-make-lane)
:::

## Try it

Filter the log by lane or follow one request id.

<TryIt>

<DevLogPlayer/>

</TryIt>

:::: details How it matches Laravel

`php artisan laneshift:dev` starts `artisan serve`, every lane in use and the proxy with one multiplexed log. Each line is prefixed with the process name, `[php]`, `[rust]`, `[go]`, `[proxy]`.

Flags: `--no-serve` skips `artisan serve`, `--no-proxy` skips the proxy. Commands and working directories come from `dev` in `config/laneshift.php`.

::::
