#!/usr/bin/env bash
# Live: log in on Laravel through laneshift-proxy and every lane sees the user; log out and every lane sees a guest,
# also for a replayed copy of the old cookie (docs/plans/login-writes.md). Once with redis sessions, once with database
# sessions. Lanes do not read Laravel's cookie driver, so it is not covered.
# Starts its own Redis, database, lanes and proxy on PORT_BASE (18740) to PORT_BASE+9 and stops only those. No .env needed.
# Needs: composer, redis-server, Go, cargo, Node 24+, Ruby 3.2+.
set -euo pipefail
cd "$(dirname "$0")"
DEMO=$PWD
PORT_BASE=${PORT_BASE:-18740}
PORT=$PORT_BASE PHP_PORT=$((PORT_BASE + 1)) RUST_PORT=$((PORT_BASE + 2)) GO_PORT=$((PORT_BASE + 3))
RAILS_PORT=$((PORT_BASE + 4)) NODE_PORT=$((PORT_BASE + 5)) REDIS_PORT=$((PORT_BASE + 9))
WORK=$(mktemp -d); PIDS=(); fails=0
die() { echo "$*" >&2; exit 1; }
# Only the given processes: a bare `wait` would also wait for Redis, which outlives each driver run.
stop() {
  for pid in "${PIDS[@]:-}"; do [ -n "$pid" ] && kill "$pid" 2>/dev/null || true; done
  for pid in "${PIDS[@]:-}"; do
    [ -n "$pid" ] || continue
    for _ in $(seq 25); do kill -0 "$pid" 2>/dev/null || break; sleep 0.2; done
    kill -9 "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
  PIDS=()
}
trap 'stop; rm -rf "$WORK"' EXIT
trap 'exit 130' INT; trap 'exit 143' TERM
listening() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

export LANG=${LANG:-en_US.UTF-8}
RUBY_PATH=$PATH
for dir in "" /opt/homebrew/opt/ruby/bin /usr/local/opt/ruby/bin; do
  env -u GEM_HOME -u GEM_PATH PATH="${dir:+$dir:}$PATH" ruby -e 'exit(Gem::Version.new(RUBY_VERSION) >= Gem::Version.new("3.2"))' 2>/dev/null \
    && { RUBY_PATH="${dir:+$dir:}$PATH"; break; }
done
# an array, not a function: in the background, $! must be puma itself
RB=(env -u GEM_HOME -u GEM_PATH -u RUBYOPT -u RUBYLIB PATH="$RUBY_PATH" BUNDLE_GEMFILE="$DEMO/lanes/rails/Gemfile" BUNDLE_PATH="$DEMO/lanes/rails/vendor/bundle")
for tool in php composer go cargo node npm curl redis-server; do command -v $tool >/dev/null || die "missing: $tool"; done
for p in $PORT $PHP_PORT $RUST_PORT $GO_PORT $RAILS_PORT $NODE_PORT $REDIS_PORT; do ! listening $p || die "port $p is in use; set PORT_BASE"; done

# Everything the app and the lanes read, so this never depends on (or touches) a .env file.
export APP_ENV=local APP_DEBUG=true APP_KEY="base64:$(head -c 32 /dev/urandom | base64)" APP_URL=http://127.0.0.1:$PORT
export DB_CONNECTION=sqlite DB_DATABASE="$WORK/db.sqlite" DEMO_DB="$WORK/db.sqlite" DATABASE_URL="sqlite://$WORK/db.sqlite"
export REDIS_HOST=127.0.0.1 REDIS_PORT REDIS_PREFIX= REDIS_URL=redis://127.0.0.1:$REDIS_PORT/0 REDIS_DB=0 REDIS_CACHE_DB=0
export CACHE_STORE=redis CACHE_PREFIX=ls-e2e-auth_ QUEUE_CONNECTION=sync LOG_CHANNEL=stderr
export SESSION_COOKIE=laneshift_demo_session
export LANE_RUST_URL=http://127.0.0.1:$RUST_PORT LANE_GO_URL=http://127.0.0.1:$GO_PORT
export LANE_RAILS_URL=http://127.0.0.1:$RAILS_PORT LANE_NODE_URL=http://127.0.0.1:$NODE_PORT LANESHIFT_PHP_URL=http://127.0.0.1:$PHP_PORT
# Laravel writes storage and the config cache under $WORK too: a demo running from this checkout hot-reloads its own config.
export LARAVEL_STORAGE_PATH="$WORK/storage" APP_CONFIG_CACHE="$WORK/config.php" DB_URL=
export LANESHIFT_CONFIG="$WORK/storage/laneshift/config.json" LANESHIFT_PAGES="$WORK/storage/laneshift/pages"
mkdir -p "$WORK"/storage/{app,logs,laneshift,framework/{cache/data,sessions,views}}

echo "installing and building (the first run takes a few minutes)"
composer install --no-interaction --quiet
(cd lanes/node && { [ node_modules/.package-lock.json -nt package-lock.json ] || npm ci --silent; })
"${RB[@]}" bundle install --quiet
(cd lanes/rust && cargo build --release --quiet)
(cd lanes/go && go build -o "$WORK/go-lane" .)
(cd ../proxy && go build -o "$WORK/proxy" .)

redis-server --port $REDIS_PORT --bind 127.0.0.1 --save '' --appendonly no --dir "$WORK" >"$WORK/redis.log" 2>&1 & redis=$!
trap 'stop; kill $redis 2>/dev/null || true; rm -rf "$WORK"' EXIT

up() { # port name
  for _ in $(seq 150); do listening "$1" && return 0; sleep 0.2; done
  tail -20 "$WORK/$2.log" >&2; die "$2 did not start"
}
up $REDIS_PORT redis
touch "$WORK/db.sqlite"

start_stack() {
  php artisan migrate --force --quiet
  php artisan db:seed --force --quiet
  php artisan demo:export-config >/dev/null
  php artisan demo:export-pages >/dev/null
  php artisan serve --no-reload --host=127.0.0.1 --port=$PHP_PORT >"$WORK/php.log" 2>&1 & PIDS+=($!); up $PHP_PORT php
  PORT=$RUST_PORT lanes/rust/target/release/laneshift-demo-rust >"$WORK/rust.log" 2>&1 & PIDS+=($!); up $RUST_PORT rust
  PORT=$GO_PORT "$WORK/go-lane" >"$WORK/go.log" 2>&1 & PIDS+=($!); up $GO_PORT go
  "${RB[@]}" bundle exec puma -b tcp://127.0.0.1:$RAILS_PORT lanes/rails/config.ru >"$WORK/rails.log" 2>&1 & PIDS+=($!); up $RAILS_PORT rails
  if [[ " $LANES " == *" node "* ]]; then
    PORT=$NODE_PORT HOST=127.0.0.1 node lanes/node/bin/server.js >"$WORK/node.log" 2>&1 & PIDS+=($!); up $NODE_PORT node
  fi
  "$WORK/proxy" --listen 127.0.0.1:$PORT --config "$LANESHIFT_CONFIG" --php $LANESHIFT_PHP_URL --access-log off >"$WORK/proxy.log" 2>&1 &
  PIDS+=($!); up $PORT proxy
}

B=http://127.0.0.1:$PORT
check() { # name, expected, actual
  if [[ "$3" == *"$2"* ]]; then echo "  ok    $1"; else echo "  FAIL  $1: wanted '$2', got '${3:0:200}'"; fails=$((fails + 1)); fi
}
req() { curl -sS -m 20 -b "$WORK/jar" -c "$WORK/jar" "$@"; }
headers() { req -D - -o /dev/null "$@" | tr -d '\r' | tr '[:upper:]' '[:lower:]'; }
token() { req $B/login | sed -n 's/.*name="_token" value="\([^"]*\)".*/\1/p' | head -1; }
session_of() { req -D "$WORK/head" $B/lane/$1/session; grep -qi "^x-laneshift-lane: $1" "$WORK/head" || echo ' (served by another lane)'; }

for driver in redis database; do
  echo "SESSION_DRIVER=$driver"
  export SESSION_DRIVER=$driver
  LANES="php rust go rails node"
  if [ $driver = database ]; then
    LANES="php rust go rails"
    echo "  SKIP  node: the demo's node lane reads redis sessions only"
  fi
  rm -f "$WORK/jar"
  start_stack

  for lane in $LANES; do
    check "guest is a guest in $lane" '"authenticated":false' "$(session_of $lane)"
  done
  # no switch, header or cookie moves the auth routes to a lane
  for lane in $LANES; do
    [ $lane != php ] || continue
    check "/login stays on Laravel (cookie=$lane)" 'x-laneshift-lane: php' "$(headers -H "cookie: laneshift_lane=$lane" $B/login)"
    for path in /login /logout; do
      check "$path stays on Laravel (forced $lane)" 'x-laneshift-lane: php' "$(headers -X POST -H "X-Laneshift-Force-Lane: $lane" $B$path)"
    done
  done

  check "log in on Laravel" '302' "$(req -o /dev/null -w '%{http_code}' $B/login --data-urlencode "_token=$(token)" -d email=demo@example.com -d password=password)"
  for lane in $LANES; do
    me=$(session_of $lane)
    check "$lane sees the user" '"authenticated":true' "$me"
    check "$lane sees user 1" '"user_id":1' "$me"
    [[ "$me" != *'served by another lane'* ]] || check "$lane itself answered" 'yes' 'another lane did'
  done

  cp "$WORK/jar" "$WORK/before-logout"
  csrf=$(session_of php | sed -n 's/.*"csrf_token":"\([^"]*\)".*/\1/p')
  check "log out on Laravel" '302' "$(req -o /dev/null -w '%{http_code}' $B/logout --data-urlencode "_token=$csrf")"
  for lane in $LANES; do
    check "$lane sees a guest after logout" '"authenticated":false' "$(session_of $lane)"
    check "$lane: the replayed old cookie is a guest" '"authenticated":false' "$(curl -sS -m 20 -b "$WORK/before-logout" $B/lane/$lane/session)"
  done
  stop
done

[ "$fails" = 0 ] && echo "all passed" || { echo "$fails failed"; exit 1; }
