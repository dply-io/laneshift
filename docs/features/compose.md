# Docker compose

Run PHP, your lanes, Redis and the proxy together in Docker, for development.

::: info At a glance
- **Does:** writes a compose file that starts PHP, your lanes, Redis and the proxy as containers.
- **Need it when:** you want the whole stack in Docker for development.
- **Start with:** `php artisan laneshift:compose`
:::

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

Run `composer install` on your machine first.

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
- **A lane cannot find `APP_KEY` or the cache prefix** — compose passes only the listed variables. Add the rest to the service's `environment:` by hand.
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
| `rust`, `go` | Multi-stage builds of your lane projects. Each gets `PORT`, `LANESHIFT_CONFIG`, `LANESHIFT_DOWN_FILE`, `REDIS_URL`, `HOST=0.0.0.0` and a **read-only** mount of `./storage`. They start once `php` is healthy, so `config.json` is there when they read it. |
| `proxy` | Builds `laneshift-proxy` from `./proxy` if the directory exists, otherwise `go install`s `github.com/dply-io/laneshift/proxy@latest`. Gets `REDIS_URL` and publishes `8080:8080`. |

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
- Lanes only get the variables listed above. Anything else a lane reads from the environment (`APP_KEY`, `CACHE_PREFIX`, `SESSION_DRIVER`, `DATABASE_URL`) has to be added to the service's `environment:` by hand, and the cache prefix must be the same in every lane.
- With `SESSION_DRIVER=file`, the lanes also mount `storage/framework/sessions` writable. Run `laneshift:compose` again after you switch drivers.
- Existing files are never overwritten without `--force`, so hand edits survive a re-run.
:::

Related: [`laneshift:dev`](/reference/commands#laneshift-dev) runs the same pieces without Docker.

::::
