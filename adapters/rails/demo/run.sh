#!/usr/bin/env bash
# The whole demo with one command: Rails + Rust, Go, Laravel and AdonisJS lanes behind laneshift-proxy.
#   ./run.sh          serve on http://127.0.0.1:3920 until Ctrl-C
#   ./run.sh smoke    start everything, run smoke.rb against the proxy, stop
#   ./run.sh move X   while it is running, send /api/* to lane X (rails, rust, go, laravel or adonis)
# SESSION_STORE=cache keeps sessions in Redis. REDIS_URL defaults to redis://127.0.0.1:6379/0.
# Ports: PORT RAILS_PORT RUST_PORT GO_PORT LARAVEL_PORT ADONIS_PORT.
set -euo pipefail
cd "$(dirname "$0")"
die() { echo "run.sh: $*" >&2; exit 1; }
listening() { (exec 3<>"/dev/tcp/$1/$2") 2>/dev/null; }

# Rails 8.1 needs Ruby >= 3.2. If the Ruby on PATH is older (macOS, an old rvm default), use Homebrew's.
new_enough() { ruby -e 'exit(Gem::Version.new(RUBY_VERSION) >= Gem::Version.new("3.2"))' 2>/dev/null; }
if ! new_enough; then
  unset GEM_HOME GEM_PATH RUBYOPT RUBYLIB BUNDLE_GEMFILE
  for dir in /opt/homebrew/opt/ruby/bin /usr/local/opt/ruby/bin; do
    [ -x "$dir/ruby" ] && PATH="$dir:$PATH" && break
  done
  hash -r
  new_enough || die "need Ruby >= 3.2 (brew install ruby, or switch with rbenv/rvm)"
fi
for tool in bundle go cargo php composer node npm; do command -v "$tool" >/dev/null || die "'$tool' is not on PATH"; done
php -r 'exit(extension_loaded("redis") && extension_loaded("pdo_sqlite") ? 0 : 1);' || die "PHP needs the redis and pdo_sqlite extensions"
node -e 'process.exit(process.versions.node.split(".")[0] >= 24 ? 0 : 1)' || die "need Node >= 24"

RAILS_PORT=${RAILS_PORT:-3917} RUST_PORT=${RUST_PORT:-3918} GO_PORT=${GO_PORT:-3919} PORT=${PORT:-3920}
LARAVEL_PORT=${LARAVEL_PORT:-3921} ADONIS_PORT=${ADONIS_PORT:-3922}
export LANESHIFT_RAILS_URL=http://127.0.0.1:$RAILS_PORT
export LANESHIFT_RUST_URL=http://127.0.0.1:$RUST_PORT LANESHIFT_GO_URL=http://127.0.0.1:$GO_PORT
export LANESHIFT_LARAVEL_URL=http://127.0.0.1:$LARAVEL_PORT LANESHIFT_ADONIS_URL=http://127.0.0.1:$ADONIS_PORT
export LANESHIFT_CONFIG="$PWD/storage/laneshift/config.json" DEMO_DB="$PWD/storage/development.sqlite3"
export REDIS_URL=${REDIS_URL:-redis://127.0.0.1:6379/0}
export BUNDLE_PATH=vendor/bundle

if [ "${1:-}" = move ]; then
  # edit only that route, so the running demo's ports stay; the proxy notices and nothing restarts
  exec ruby -rjson -e '
    path, lane = ARGV
    map = JSON.parse(File.read(path))
    abort "unknown lane #{lane}; one of #{map["lanes"].keys.join(", ")}" unless map["lanes"].key?(lane)
    map["routes"].find { |r| r["path"] == "/api/*" }["lane"] = lane
    File.write("#{path}.tmp", JSON.pretty_generate(map), perm: 0o600)
    File.rename("#{path}.tmp", path)
    puts "/api/* -> #{lane}"
  ' "$LANESHIFT_CONFIG" "${2:?usage: ./run.sh move <lane>}"
fi

for p in "$RAILS_PORT" "$RUST_PORT" "$GO_PORT" "$LARAVEL_PORT" "$ADONIS_PORT" "$PORT"; do
  listening 127.0.0.1 "$p" && die "port $p is taken (is the demo already running? or set PORT/RAILS_PORT/RUST_PORT/GO_PORT)"
done

pids=()
trap 'kill ${pids[@]+"${pids[@]}"} 2>/dev/null || true' EXIT
mkdir -p storage tmp

echo "[1/4] gems, composer and npm packages"
bundle install --quiet
(cd laravel && composer install --quiet --no-interaction)
(cd adonis && npm install --silent --no-audit --no-fund)

redis_ok() { bundle exec ruby -e 'require "redis"; Redis.new(url: ENV["REDIS_URL"]).ping' 2>/dev/null; }
if ! redis_ok; then
  [[ $REDIS_URL =~ ^redis://(127\.0\.0\.1|localhost):([0-9]+) ]] && command -v redis-server >/dev/null ||
    die "no Redis at $REDIS_URL (brew install redis && brew services start redis, or docker run -p 6379:6379 redis:7)"
  redis-server --port "${BASH_REMATCH[2]}" --bind 127.0.0.1 --save '' >tmp/redis.log 2>&1 & pids+=($!)
  for _ in $(seq 50); do redis_ok && break; sleep 0.2; done
  redis_ok || die "could not start Redis; see demo/tmp/redis.log"
fi

echo "[2/4] database and route map"
bin/rails db:schema:load db:seed >tmp/setup.log
bin/rails runner 'Rails.cache.clear' >>tmp/setup.log # this demo's namespace only: the counter starts at 0
bin/rails laneshift:export >>tmp/setup.log
echo "[3/4] building the Go lane, Rust lane and proxy (first run takes a few minutes)"
(cd go && go build -o go-lane .)
(cd rust && cargo build --quiet)
(cd ../../../proxy && go build -o "$OLDPWD/tmp/laneshift-proxy" .)

echo "[4/4] starting"
bundle exec puma -b "tcp://127.0.0.1:$RAILS_PORT" config.ru >tmp/rails.log 2>&1 & pids+=($!)
LISTEN=127.0.0.1:$RUST_PORT rust/target/debug/rust-lane >tmp/rust.log 2>&1 & pids+=($!)
LISTEN=127.0.0.1:$GO_PORT go/go-lane >tmp/go.log 2>&1 & pids+=($!)
php -S "127.0.0.1:$LARAVEL_PORT" laravel/app.php >tmp/laravel.log 2>&1 & pids+=($!)
(cd adonis && NODE_ENV=production HOST=127.0.0.1 PORT=$ADONIS_PORT exec node bin/server.js) >tmp/adonis.log 2>&1 & pids+=($!)
tmp/laneshift-proxy --listen "127.0.0.1:$PORT" --config "$LANESHIFT_CONFIG" --access-log off >tmp/proxy.log 2>&1 & pids+=($!)

for p in "$RAILS_PORT" "$RUST_PORT" "$GO_PORT" "$LARAVEL_PORT" "$ADONIS_PORT" "$PORT"; do
  for _ in $(seq 150); do
    listening 127.0.0.1 "$p" && continue 2
    sleep 0.2
  done
  die "nothing came up on port $p; see demo/tmp/*.log"
done

if [ "${1:-}" = smoke ]; then
  ruby smoke.rb "http://127.0.0.1:$PORT"
else
  printf '\n  open  http://127.0.0.1:%s\n  sign in is filled in (ada@example.com). Ctrl-C stops everything.\n\n' "$PORT"
  wait
fi
