# Docker compose

Run PHP, your lanes, Redis and the proxy together in Docker, for development.

::: info At a glance
- **Does:** writes a compose file that starts PHP, your lanes, Redis and the proxy as containers.
- **Need it when:** you want the whole stack in Docker for development.
- **Start with:** `php artisan laneshift:compose`
:::

## Set it up in 5 minutes

`laneshift:compose` is already the one command, so `laneshift:add` only prints it. It changes no file.

1. Preview: `php artisan laneshift:add compose --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.` and `php artisan laneshift:compose`.
2. Run `php artisan laneshift:compose` (or `php artisan laneshift:compose --stdout` to print the files instead of writing them).
3. Check it: `php artisan laneshift:compose --stdout` prints the files; it starts with `# --- docker/php.Dockerfile` and `FROM php:8.4-cli`. Docker itself checks the written file with `docker compose -f docker-compose.laneshift.yml config -q` (not run here).
4. Undo: delete `docker-compose.laneshift.yml` and the `docker/` files it wrote.

## Do this

::: code-group
```bash [PHP]
# in your terminal
php artisan laneshift:compose
docker compose -f docker-compose.laneshift.yml up --build
```
```rust [Rust]
// nothing to add: included when `rust` is in the route map and lanes/rust exists
```
```go [Go]
// nothing to add: included when `go` is in the route map and lanes/go exists
```
:::

Run `composer install` on your machine first (the PHP container bind-mounts your app, `vendor/` included), and have Docker running. The route map needs the lanes you use, with projects at `lanes/<kind>` (or the `cwd` in `dev.lanes`). Then `laneshift:compose` prints:

```text
wrote docker/php.Dockerfile
wrote docker/proxy.Dockerfile
wrote docker/rust.Dockerfile
wrote docker/go.Dockerfile
wrote docker-compose.laneshift.yml
Next: `docker compose -f docker-compose.laneshift.yml up --build` then open http://localhost:8080
```

Run it again and every file prints `skip docker/php.Dockerfile (exists, use --force)`: nothing is overwritten. `docker compose -f docker-compose.laneshift.yml config -q` accepts the generated file. The first `up --build` downloads the PHP, Rust and Go images and compiles both lanes, so it takes a few minutes.

## Check it works

```bash
curl -i http://localhost:8080/__laneshift/health
```

You get `200` once every lane is up. The body lists each lane, something like this:

```text
HTTP/1.1 200 OK
Content-Type: application/json

{"lane":"proxy","lanes":{"go":{"ok":true,"status":200},"php":{"ok":true,"status":200},"rust":{"ok":true,"status":200}},"ok":true}
```

::: warning Common mistakes
- **A lane cannot reach the database** — only SQLite inside the app is wired up. For MySQL or Postgres, put a `DATABASE_URL` the containers can reach in `.env`.
- **Port 8080 is taken** — Docker refuses to publish it. Run with `LANESHIFT_PORT=8090 docker compose -f docker-compose.laneshift.yml up --build`, then open that port.
- **`vendor/dply-io/laneshift` is a symlink** (a Composer `path` repository) — the link points outside the app folder, which the container cannot see. Install the package from Packagist for the Docker stack.
- **Your edits to the compose files are gone** — existing files are kept without `--force`, so a re-run does not overwrite them.
:::

## Try it

Pick lanes and get the files `laneshift:compose` writes.

<TryIt>

<ComposeGenerator/>

</TryIt>

:::: details How it matches Laravel

```bash
php artisan laneshift:compose            # write the files
php artisan laneshift:compose --stdout   # print them instead
php artisan laneshift:compose --force    # overwrite existing files
docker compose -f docker-compose.laneshift.yml up --build   # then open http://localhost:8080
```

It writes `docker-compose.laneshift.yml` and `docker/{php,rust,go,proxy}.Dockerfile` for the lanes that exist. A lane is included when it is in the route map's `lanes` **and** its project directory exists (`laneshift.dev.lanes.<kind>.cwd`, default `lanes/<kind>`); otherwise the command prints `skip rust lane ...` and suggests [`make:lane`](/features/make-lane). The Rust binary name is read from `Cargo.toml`.

Services:

| Service | Image and role |
|---|---|
| `redis` | `redis:7-alpine`. |
| `php` | `php:8.4-cli` with the `redis`, `pdo_mysql`, `pdo_pgsql`, `bcmath`, `zip`, `pcntl` extensions. Bind-mounts the app, runs `laneshift:export-config`, then `artisan serve --no-reload` on `:8000` (without the flag, a `.env` file makes `artisan serve` drop the container's `REDIS_HOST`). Run `composer install` on the host first. |
| `rust`, `go` | Multi-stage builds of your lane projects. Each gets `PORT`, `LANESHIFT_CONFIG`, `LANESHIFT_DOWN_FILE`, `REDIS_URL`, `HOST=0.0.0.0`, `APP_KEY`, `DATABASE_URL`, `LANESHIFT_TRUSTED_PROXIES=*` and a **read-only** mount of `./storage`. They start once `php` is healthy, so `config.json` is there when they read it. |
| `proxy` | Builds `laneshift-proxy` from `./proxy` if the directory exists, otherwise `go install`s `github.com/dply-io/laneshift/proxy` at the installed package version (`latest` for a dev install). Gets `REDIS_URL` and publishes `127.0.0.1:8080`; set `LANESHIFT_PORT` to move it. |
| `reverb` | Only with `laravel/reverb` installed: `reverb:start`, published on `127.0.0.1:8081` (`LANESHIFT_REVERB_PORT`). Build the front end with `VITE_REVERB_PORT=8081`. |

Generated for the demo app (abridged):

```yaml
  rust:
    build: {context: ., dockerfile: docker/rust.Dockerfile}
    environment:
      PORT: "7001"
      LANESHIFT_CONFIG: /laravel/storage/laneshift/config.json
      LANESHIFT_DOWN_FILE: /laravel/storage/framework/down
      REDIS_URL: redis://redis:6379/0
      HOST: 0.0.0.0
      APP_KEY: "${APP_KEY:-}"
      DATABASE_URL: "${DATABASE_URL:-}"
    volumes: ["./storage:/laravel/storage:ro"]
  proxy:
    environment:
      REDIS_URL: redis://redis:6379/0
    command: ["-config", "/laravel/storage/laneshift/config.json", "-listen", "0.0.0.0:8080", "-php", "http://php:8000"]
```

The lane URLs inside the stack are `http://rust:<port>` and `http://go:<port>`, taken from the ports in your route map; the `php` service exports them through `LANESHIFT_RUST_URL`, `LANESHIFT_GO_URL` and `LANESHIFT_PHP_URL`, which the published `config/laneshift.php` reads.

::: warning Gotchas
- It is a **dev stack**, not a production image: the PHP container serves with `artisan serve` and the app is bind-mounted.
- `REDIS_URL` names the server. The database and key prefixes come from `config.json`, so `/0` is right even though Laravel's cache is on database 1.
- The proxy restarts until the `php` service has written `config.json` on first boot (`restart: on-failure`).
- `APP_KEY` and `DATABASE_URL` are filled in by Compose from the app's `.env`, so no secret is written into the file. A SQLite database inside the app is mounted into each lane and gets its `DATABASE_URL` for you. Anything else a lane reads from the environment has to be added to the service's `environment:` by hand.
- With `SESSION_DRIVER=file`, the lanes also mount `storage/framework/sessions` writable. Run `laneshift:compose` again after you switch drivers.
- Existing files are never overwritten without `--force`, so hand edits survive a re-run.
:::

Related: [`laneshift:dev`](/reference/commands#laneshift-dev) runs the same pieces without Docker.

::::
