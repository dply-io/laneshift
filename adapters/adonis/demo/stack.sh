# Sourced by run.sh and e2e.sh: build the proxy and lanes, start the four processes,
# stop exactly those processes again.
. ./env.sh
PROXY=http://127.0.0.1:$PROXY_PORT
WORK=$(mktemp -d)
PIDS=()

die() { echo "$*" >&2; exit 1; }

stop() {
  for pid in "${PIDS[@]:-}"; do [ -n "$pid" ] && kill "$pid" 2>/dev/null || true; done
  wait 2>/dev/null || true
  PIDS=()
}
trap 'stop; rm -rf "$WORK"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

listening() { (exec 3<>"/dev/tcp/$1/$2") 2>/dev/null; }

# The Laravel and Rails lanes need tools the rest of the demo does not: they join when present.
if command -v composer >/dev/null && php -r 'exit(PHP_VERSION_ID < 80200 ? 1 : 0);' 2>/dev/null; then
  export PHP_PORT=$((PORT_BASE + 5))
fi
# The Rails lane's gems (Gemfile.lock) need Ruby >= 3.3. If the one on PATH is older (macOS, an old rvm), try Homebrew's.
RUBY=(env BUNDLE_PATH=vendor/bundle)
new_enough() { "${RUBY[@]}" ruby -e 'exit(Gem::Version.new(RUBY_VERSION) >= Gem::Version.new("3.3"))' 2>/dev/null; }
if ! new_enough; then
  for dir in /opt/homebrew/opt/ruby/bin /usr/local/opt/ruby/bin; do
    [ -x "$dir/ruby" ] || continue
    RUBY=(env -u GEM_HOME -u GEM_PATH -u RUBYOPT -u RUBYLIB -u BUNDLE_GEMFILE "PATH=$dir:$PATH" BUNDLE_PATH=vendor/bundle)
    break
  done
fi
if new_enough; then export RAILS_PORT=$((PORT_BASE + 6)); fi

prepare() {
  for tool in node npm go cargo curl; do
    command -v "$tool" >/dev/null || die "$tool is not installed"
  done
  node -e 'process.exit(process.versions.node.split(".")[0] >= 24 ? 0 : 1)' || die "needs Node 24 or newer, this is $(node -v)"
  listening "$REDIS_HOST" "$REDIS_PORT" || die "no redis on $REDIS_HOST:$REDIS_PORT; start one first"
  for port in $PROXY_PORT $PORT $RUST_PORT $GO_PORT ${PHP_PORT:-} ${RAILS_PORT:-}; do
    ! listening 127.0.0.1 "$port" || die "port $port is in use (is the demo already running?)"
  done

  echo "Installing AdonisJS packages..."
  # npm does not notice edits to a copied file: dependency, so always take it again.
  rm -rf node_modules/laneshift-adonis
  npm install --no-audit --no-fund --loglevel=error >/dev/null
  echo "Building the proxy and the Go and Rust lanes (the first Rust build takes a minute)..."
  (cd ../../../proxy && go build -o "$WORK/proxy" .)
  (cd lanes/go && go build -o "$WORK/go-lane" .)
  (cd lanes/rust && cargo build -q --release)
  if [ -n "${PHP_PORT:-}" ]; then
    echo "Installing the Laravel lane's packages..."
    (cd lanes/php && composer install --no-interaction --no-progress --quiet)
  else
    echo "No Laravel lane: it needs PHP 8.2+ and composer."
  fi
  if [ -n "${RAILS_PORT:-}" ]; then
    echo "Installing the Rails lane's gems (the first time takes a minute)..."
    (cd lanes/rails && "${RUBY[@]}" bundle install --quiet)
  else
    echo "No Rails lane: it needs Ruby 3.3+."
  fi
  mkdir -p tmp
}

# Waits for the health endpoint of the process started last.
healthy() { # port, name
  for _ in $(seq 150); do
    curl -sf -m 1 "http://127.0.0.1:$1/__laneshift/health" >/dev/null 2>&1 && return 0
    kill -0 "${PIDS[${#PIDS[@]} - 1]}" 2>/dev/null || break
    node -e 'setTimeout(()=>{},200)'
  done
  grep -v '^[[:space:]]*from ' "$WORK/$2.log" | tail -20 >&2 # without backtrace frames, or the error line is cut off
  die "$2 did not start (log above)"
}

start_stack() {
  node ace migration:run >"$WORK/migrate.log" 2>&1 || { cat "$WORK/migrate.log" >&2; die "migration failed"; }
  node ace laneshift:export-config >/dev/null
  node --import=@poppinss/ts-exec bin/server.ts >"$WORK/node.log" 2>&1 &
  PIDS+=($!)
  healthy $PORT node
  (cd lanes/rust && exec ./target/release/demo-rust-lane) >"$WORK/rust.log" 2>&1 &
  PIDS+=($!)
  healthy $RUST_PORT rust
  (cd lanes/go && exec "$WORK/go-lane") >"$WORK/go.log" 2>&1 &
  PIDS+=($!)
  healthy $GO_PORT go
  if [ -n "${PHP_PORT:-}" ]; then
    # Laravel takes REDIS_HOST, PORT and DB from env.sh; the lane adds the key prefix itself.
    (cd lanes/php && REDIS_CLIENT=predis REDIS_PREFIX= LOG_CHANNEL=stderr exec php -S 127.0.0.1:$PHP_PORT index.php) >"$WORK/php.log" 2>&1 &
    PIDS+=($!)
    healthy $PHP_PORT php
  fi
  if [ -n "${RAILS_PORT:-}" ]; then
    (cd lanes/rails && RAILS_ENV=production exec "${RUBY[@]}" bundle exec puma -b tcp://127.0.0.1:$RAILS_PORT config.ru) >"$WORK/rails.log" 2>&1 &
    PIDS+=($!)
    healthy $RAILS_PORT rails
  fi
  "$WORK/proxy" --listen 127.0.0.1:$PROXY_PORT --config tmp/laneshift/config.json --access-log off >"$WORK/proxy.log" 2>&1 &
  PIDS+=($!)
  healthy $PROXY_PORT proxy
}
