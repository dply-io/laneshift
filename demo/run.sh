#!/usr/bin/env bash
# One command: install, migrate, seed, build the lanes, start everything, print the URLs.
set -euo pipefail
cd "$(dirname "$0")"
DEMO=$PWD; ROOT=$(cd .. && pwd); RUN=$DEMO/.run; mkdir -p "$RUN"
PORT=${PORT:-8080}; PHP_PORT=${PHP_PORT:-8000}; RUST_PORT=${RUST_PORT:-7001}; GO_PORT=${GO_PORT:-7002}; REDIS_PORT=${REDIS_PORT:-6390}
export REDIS_PORT APP_URL="${APP_URL:-http://localhost:$PORT}"
export LANESHIFT_LISTEN="127.0.0.1:$PORT"  # laneshift:top reads the proxy console here
export LANE_RUST_URL="http://127.0.0.1:$RUST_PORT" LANE_GO_URL="http://127.0.0.1:$GO_PORT"  # so the exported route map follows custom ports

say() { printf '\n\033[1m==> %s\033[0m\n' "$*"; }
need() { command -v "$1" >/dev/null || { echo "missing: $1 ($2)"; exit 1; }; }
need php "brew install php"; need composer "brew install composer"; need go "brew install go"
need redis-server "brew install redis"
[ -x "$HOME/.cargo/bin/cargo" ] && export PATH="$HOME/.cargo/bin:$PATH"
need cargo "https://rustup.rs"
php -r 'exit(extension_loaded("redis") ? 0 : 1);' || { echo "missing the PHP redis extension (pecl install redis)"; exit 1; }

# The AdonisJS lane is optional: without Node 24+ (or its packages) the demo runs without it.
NODE_PORT=${NODE_PORT:-7003}; unset LANE_NODE_URL
if command -v node >/dev/null && command -v npm >/dev/null && node -e 'process.exit(+process.versions.node.split(".")[0] >= 24 ? 0 : 1)' \
  && (cd lanes/node && { [ node_modules/.package-lock.json -nt package-lock.json ] || npm ci --silent; }) >"$RUN/node-install.log" 2>&1; then
  export LANE_NODE_URL="http://127.0.0.1:$NODE_PORT"
else echo "  skipping the AdonisJS lane (needs Node 24+ and npm, see demo/.run/node-install.log)"; fi

# Ruby reads source as US-ASCII without a locale (Paddock starts us with none).
export LANG=${LANG:-en_US.UTF-8}
PIDS=()
# Each service is its own process group (set -m in start), so stopping it also takes its children (php -S workers).
cleanup() {
  trap - EXIT; trap '' INT TERM HUP
  echo; echo "stopping…"
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill -TERM -- "-$p" 2>/dev/null || true; done
  [ -f "$RUN/redis.pid" ] && kill "$(cat "$RUN/redis.pid")" 2>/dev/null || true
  for _ in 1 2 3 4 5 6; do
    local alive=; for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill -0 -- "-$p" 2>/dev/null && alive=1; done
    [ -z "$alive" ] && return; sleep 0.5
  done
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill -KILL -- "-$p" 2>/dev/null || true; done
}
trap cleanup EXIT
trap 'exit 130' INT; trap 'exit 143' TERM; trap 'exit 129' HUP
start() { local name=$1; shift; set -m; "$@" </dev/null >"$RUN/$name.log" 2>&1 & PIDS+=($!); set +m; echo "  started $name (pid $!, log demo/.run/$name.log)"; }

say "Redis (private instance on port $REDIS_PORT, your own Redis on 6379 is not touched)"
redis-cli -p "$REDIS_PORT" ping >/dev/null 2>&1 || { redis-server --port "$REDIS_PORT" --dir "$RUN" --pidfile "$RUN/redis.pid" --save "" --appendonly no --daemonize yes >/dev/null; sleep 0.5; }
redis-cli -p "$REDIS_PORT" ping >/dev/null || { echo "could not start redis on $REDIS_PORT"; exit 1; }

# Rails lane: optional. Without Ruby >= 3.2 or its gems it is left out of the route map and the demo starts as before.
RAILS_PORT=${RAILS_PORT:-7004}
rails_env() { env -u GEM_HOME -u GEM_PATH -u RUBYOPT -u RUBYLIB PATH="$RUBY_BIN:$PATH" BUNDLE_GEMFILE="$DEMO/lanes/rails/Gemfile" BUNDLE_PATH="$DEMO/lanes/rails/vendor/bundle" "$@"; }
say "Rails lane (optional)"
export LANE_RAILS_URL=
ruby_on_path=$(command -v ruby || true)
for RUBY_BIN in "${ruby_on_path%/*}" /opt/homebrew/opt/ruby/bin /usr/local/opt/ruby/bin; do
  [ -x "$RUBY_BIN/ruby" ] && [ -x "$RUBY_BIN/bundle" ] && rails_env "$RUBY_BIN/ruby" -e 'exit(Gem::Version.new(RUBY_VERSION) >= Gem::Version.new("3.2"))' 2>/dev/null || continue
  if rails_env bundle install --quiet >"$RUN/rails-build.log" 2>&1; then export LANE_RAILS_URL="http://127.0.0.1:$RAILS_PORT"; fi
  break
done
[ -n "$LANE_RAILS_URL" ] && echo "  gems ready" || echo "  skipped: needs Ruby >= 3.2 and its gems (brew install ruby; details in demo/.run/rails-build.log)"

say "Laravel app"
[ -f .env ] || cp .env.example .env
composer install --no-interaction --quiet
php artisan package:discover --quiet   # a stale bootstrap/cache/packages.php silently drops new packages (Inertia, Livewire)
[ -e public/storage ] || php artisan storage:link --quiet   # public upload links are 403 without it
grep -q '^APP_KEY=.\+' .env || php artisan key:generate --quiet
touch database/database.sqlite
php artisan migrate --force --quiet
php artisan db:seed --force --quiet
php artisan config:clear --quiet
php artisan demo:export-config
php artisan laneshift:models
php artisan demo:export-pages   # the pages the Rust and Go lanes serve when they are the fallback lane (feature 29)

# PHP_SERVER=artisan (default) | fpm | octane. Only what is already installed is used; nothing is ever installed for you.
PHP_SERVER=${PHP_SERVER:-artisan}
case "$PHP_SERVER" in
  artisan) PHP_LABEL="artisan (php -S, 4 workers)" ;;
  fpm)
    command -v php-fpm >/dev/null || [ -x /usr/local/sbin/php-fpm ] || { echo "PHP_SERVER=fpm needs php-fpm (brew install php ships it). Not installed here."; exit 1; }
    command -v caddy >/dev/null || { echo "PHP_SERVER=fpm needs a FastCGI front (the proxy speaks HTTP, fpm speaks FastCGI): brew install caddy   (or run nginx yourself and use PHP_SERVER=artisan)"; exit 1; }
    PHP_LABEL="php-fpm (4 static workers) behind caddy" ;;
  octane)
    php artisan list --raw 2>/dev/null | grep -q '^octane:start' || { echo "PHP_SERVER=octane needs laravel/octane in demo/:  composer require laravel/octane && php artisan octane:install"; exit 1; }
    if command -v frankenphp >/dev/null; then OCTANE_SERVER=frankenphp
    elif php -m | grep -qi '^swoole$'; then OCTANE_SERVER=swoole
    else echo "PHP_SERVER=octane needs FrankenPHP or Swoole:  brew install dunglas/frankenphp/frankenphp   or   pecl install swoole"; exit 1; fi
    PHP_LABEL="octane ($OCTANE_SERVER, 4 workers)" ;;
  *) echo "PHP_SERVER must be artisan, fpm or octane (got '$PHP_SERVER')"; exit 1 ;;
esac
export LANESHIFT_PHP_SERVER="$PHP_LABEL"   # ServedBy sends it as X-Laneshift-Php-Server; the footer and the bench record it

say "Demo assets (Vue + Inertia)"
[ -f package.json ] && command -v npm >/dev/null && { { [ node_modules/.package-lock.json -nt package-lock.json ] || npm ci --silent; } && npm run build --silent >"$RUN/demo-build.log" 2>&1 && echo "  built demo assets (public/build)" || echo "  demo asset build failed, see demo/.run/demo-build.log"; }

say "Docs site"
if [ -f "$ROOT/docs/package.json" ] && command -v npm >/dev/null; then
  (cd "$ROOT/docs" && { [ node_modules/.package-lock.json -nt package-lock.json ] || npm ci --silent; } && npm run build --silent >"$RUN/docs-build.log" 2>&1) && echo "  built docs" || echo "  docs build failed, see demo/.run/docs-build.log"
else echo "  docs/ not present on this branch, /docs will say so"; fi

say "Marketing site"
if [ -f "$ROOT/site/package.json" ] && command -v npm >/dev/null; then
  (cd "$ROOT/site" && { [ node_modules/.package-lock.json -nt package-lock.json ] || npm ci --silent; } && npm run build --silent >"$RUN/site-build.log" 2>&1) && echo "  built site (/site/)" || echo "  site build failed, see demo/.run/site-build.log"
fi

say "Building lanes"
(cd lanes/rust && cargo build --release --quiet) && echo "  rust lane built"
(cd lanes/go && mkdir -p bin && go build -o bin/lane-go .) && echo "  go lane built"
(cd "$ROOT/proxy" && go build -o "$DEMO/lanes/bin-laneshift-proxy" .) && echo "  proxy built"

say "Starting"
export PHP_CLI_SERVER_WORKERS=4
export DEMO_DB="$DEMO/database/database.sqlite" DATABASE_URL="sqlite://$DEMO/database/database.sqlite" REDIS_URL="redis://127.0.0.1:$REDIS_PORT/0"
_rp=$REDIS_PORT; _au=$APP_URL; set -a; . ./.env; set +a; REDIS_PORT=$_rp; APP_URL=$_au   # lanes read the same env as Laravel (APP_KEY, SESSION_*, CACHE_PREFIX, REDIS_*)
export LANESHIFT_CONFIG="$DEMO/storage/laneshift/config.json" LANESHIFT_PAGES="$DEMO/storage/laneshift/pages"
case "$PHP_SERVER" in
  artisan) start php php artisan serve --no-reload --host=127.0.0.1 --port="$PHP_PORT" ;;
  fpm)
    FPM_PORT=$((PHP_PORT + 1000))
    cat >"$RUN/fpm.conf" <<CONF
[global]
daemonize = no
error_log = $RUN/fpm-error.log
[www]
listen = 127.0.0.1:$FPM_PORT
pm = static
pm.max_children = 4
clear_env = no
CONF
    printf '{\n  admin off\n  auto_https off\n}\n:%s {\n  bind 127.0.0.1\n  root * %s/public\n  php_fastcgi 127.0.0.1:%s\n  file_server\n}\n' "$PHP_PORT" "$DEMO" "$FPM_PORT" >"$RUN/Caddyfile"
    start fpm "$(command -v php-fpm || echo /usr/local/sbin/php-fpm)" --nodaemonize --fpm-config "$RUN/fpm.conf" -d variables_order=EGPCS
    start caddy caddy run --config "$RUN/Caddyfile" --adapter caddyfile ;;
  octane) start php php artisan octane:start --server="$OCTANE_SERVER" --host=127.0.0.1 --port="$PHP_PORT" --workers=4 ;;
esac
start queue php artisan queue:work redis --queue=default --sleep=1 --tries=3
# A visitor who presses "go down" and leaves must not take the site down for everyone: lift maintenance after ~1-2 minutes, however it was set.
# ponytail: fixed TTL, also lifts an operator's own `artisan down`; fine for a demo.
start reaper bash -c 'while sleep 5; do [ -n "$(find storage/framework/down -mmin +1 2>/dev/null)" ] && rm -f storage/framework/down; done'
start rust env PORT="$RUST_PORT" lanes/rust/target/release/laneshift-demo-rust
start go env PORT="$GO_PORT" lanes/go/bin/lane-go
[ -z "$LANE_RAILS_URL" ] || start rails rails_env bundle exec puma -t 16:16 -b "tcp://127.0.0.1:$RAILS_PORT" lanes/rails/config.ru
[ -z "${LANE_NODE_URL:-}" ] || start node env PORT="$NODE_PORT" HOST=127.0.0.1 node lanes/node/bin/server.js
mkdir -p storage/laneshift; : > storage/laneshift/access.jsonl
start proxy lanes/bin-laneshift-proxy --listen "127.0.0.1:$PORT" --config "$LANESHIFT_CONFIG" --php "http://127.0.0.1:$PHP_PORT" --access-log "$DEMO/storage/laneshift/access.jsonl"

for i in $(seq 1 40); do curl -fs "http://127.0.0.1:$PORT/__laneshift/health" >/dev/null 2>&1 && break; sleep 0.5; done
curl -fs "http://127.0.0.1:$PORT/__laneshift/health" >/dev/null || { echo "The stack did not come up. Look at demo/.run/*.log"; exit 1; }

B=http://localhost:$PORT
cat <<EOF

  Laneshift demo is up (log in with demo@example.com / password)

  Site            $B/
  Demo home       $B/demo/home
  Shop (php)      $B/shop
  Route map       $B/demo/routes
  Search (rust)   $B/demo/search
  Export (go)     $B/demo/export
  Session / CSRF  $B/demo/session
  Cache + lock    $B/demo/cache
  Queues          $B/demo/queue
  Models          $B/demo/models
  Shadow diffs    $B/demo/shadow
  Edge (SSE, WS) $B/demo/edge
  Canary rollout  $B/demo/canary
  Response cache  $B/demo/rcache
  Live console    $B/__laneshift/console?token=demo
  Benchmarks      $B/demo/bench
  Doctor          $B/demo/doctor
  Fallback lane   the lane menu in the header of every demo page, per visitor (php server: $PHP_LABEL)
  Docs            $B/docs/

  Ctrl-C stops everything.
EOF
wait
