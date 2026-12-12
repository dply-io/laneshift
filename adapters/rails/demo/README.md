# laneshift Rails demo

One command, from the repository root:

```sh
adapters/rails/demo/run.sh
```

Then open <http://127.0.0.1:3920>. The demo account is already filled in; press **Sign in**. Ctrl-C stops everything.

It installs the gems into `vendor/bundle` (plus the Laravel and AdonisJS lanes' packages), resets the demo
database and its cache keys, builds the Go lane, Rust lane and `laneshift-proxy`, and starts all of them with
Rails. The lanes are `go/`, `rust/`, `laravel/app.php` (a one-file Laravel 12 app) and `adonis/` (AdonisJS 7). The first run downloads and compiles,
so give it a few minutes.

**Needs:** Ruby >= 3.2, Go, Cargo, PHP 8.2+ (with `redis` and `pdo_sqlite`) and Composer, Node 24+ and Redis 7+ on `127.0.0.1:6379` (or `REDIS_URL`). If the `ruby` on your
`PATH` is older (an rvm default, say), the script picks up Homebrew's. If Redis is down and `redis-server` is
installed, it starts a private one.

## What to try

1. Switch between **Rails**, **Rust**, **Go**, **Laravel** and **Adonis** (click, or keys `1` to `5`). Same signed-in user; the badge and
   the proxy's `X-Laneshift-Lane` header say which runtime answered.
2. **Write with Rust** (or any other lane) posts an ordinary Rails `form_with` to that lane. It checks Rails' own
   authenticity token and writes to `Rails.cache`; Rails shows the new count.
3. **Try it without the token**: refused with 422, nothing written.
4. **Sign out**: all five stop knowing you.
5. **Move a route**: `/api/whoami` and `/api/visit` exist in every runtime. In a second terminal,
   `./run.sh move rust` (or `rails`, `go`, `laravel`, `adonis`), then reload. Nothing restarts.

## Options

```sh
./run.sh smoke                  # start, run the end-to-end checks, stop
SESSION_STORE=cache ./run.sh    # keep sessions in Redis instead of the cookie
PORT=4000 ./run.sh              # also RAILS_PORT, RUST_PORT, GO_PORT, LARAVEL_PORT, ADONIS_PORT
```

Logs are in `tmp/*.log`.
