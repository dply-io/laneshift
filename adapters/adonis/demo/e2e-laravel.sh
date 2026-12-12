#!/usr/bin/env bash
# AdonisJS as a lane: a Laravel-session origin (real Illuminate components, php -S) behind
# laneshift-proxy, with /whoami and /cache/{key} moved to AdonisJS and back. Needs PHP 8.2+,
# composer and redis, and ports 18620, 18621 and 18624. Stops only the processes it started.
set -euo pipefail
cd "$(dirname "$0")"
. ./stack.sh
export SESSION_ORIGIN=laravel LARAVEL_APP_KEY=base64:$(printf 'laneshift-demo-laravel-key-00000' | base64)
ORIGIN_PORT=$((PORT_BASE + 4))
ORIGIN=http://127.0.0.1:$ORIGIN_PORT
fails=0

check() { # name, expected, actual
  if [[ "$3" == *"$2"* ]]; then
    echo "  ok    $1"
  else
    echo "  FAIL  $1: wanted '$2', got '$3'"
    fails=$((fails + 1))
  fi
}
req() { curl -sS -m 10 -b "$WORK/jar" -c "$WORK/jar" -w ' [%{http_code}]' "$@"; }
served_by() { req -D - -o /dev/null "$@" | tr -d '\r' | tr '[:upper:]' '[:lower:]' | sed -n 's/^x-laneshift-lane: //p'; }
remap() { # lane that has /whoami and /cache/*
  node -e '
    const fs = require("node:fs"), [file, lane] = process.argv.slice(1)
    const config = JSON.parse(fs.readFileSync(file))
    config.routes = lane === "php" ? [] : ["/whoami", "/cache/*"].map((path) => ({ path, lane }))
    fs.writeFileSync(file + ".tmp", JSON.stringify(config))
    fs.renameSync(file + ".tmp", file)' "$WORK/config.json" "$1"
  for _ in $(seq 50); do
    [ "$(served_by $PROXY/whoami)" = "$1" ] && return 0
    node -e 'setTimeout(()=>{},200)'
  done
}

for tool in node npm php composer go curl; do command -v "$tool" >/dev/null || die "$tool is not installed"; done
listening "$REDIS_HOST" "$REDIS_PORT" || die "no redis on $REDIS_HOST:$REDIS_PORT; start one first"
for port in $PROXY_PORT $PORT $ORIGIN_PORT; do ! listening 127.0.0.1 $port || die "port $port is in use"; done
(cd ../laravel-origin && composer install --no-interaction --no-progress --quiet)
rm -rf node_modules/laneshift-adonis
npm install --no-audit --no-fund --loglevel=error >/dev/null
(cd ../../../proxy && go build -o "$WORK/proxy" .)

for driver in redis database; do
  echo "Laravel SESSION_DRIVER=$driver"
  rm -f "$WORK/jar"
  if [ $driver = database ]; then export ORIGIN_DATABASE="$WORK/laravel.sqlite"; else unset ORIGIN_DATABASE; fi

  (cd ../laravel-origin && APP_KEY=$LARAVEL_APP_KEY SESSION_DRIVER=$driver exec php -S 127.0.0.1:$ORIGIN_PORT origin.php) >"$WORK/php.log" 2>&1 &
  PIDS+=($!)
  healthy $ORIGIN_PORT php
  LANESHIFT_LANE=node node --import=@poppinss/ts-exec bin/server.ts >"$WORK/node.log" 2>&1 &
  PIDS+=($!)
  healthy $PORT node
  cat >"$WORK/config.json" <<JSON
{ "origin": "php", "fallback_lane": "php", "routes": [],
  "lanes": { "php": { "url": "$ORIGIN" }, "node": { "url": "http://127.0.0.1:$PORT" } },
  "pins": [{ "path": "/login", "reason": "session-write" }, { "path": "/logout", "reason": "session-write" }] }
JSON
  "$WORK/proxy" --listen 127.0.0.1:$PROXY_PORT --config "$WORK/config.json" --access-log off >"$WORK/proxy.log" 2>&1 &
  PIDS+=($!)
  healthy $PROXY_PORT proxy

  check "guest is rejected by adonis" '[401]' "$(curl -sS -m 5 -w ' [%{http_code}]' http://127.0.0.1:$PORT/whoami)"
  check "log in on laravel" '"userId":"42"' "$(req -X POST $PROXY/login)"
  token=$(req $PROXY/whoami | sed -n 's/.*"csrfToken":"\([^"]*\)".*/\1/p')
  xsrf=$(awk '$6 == "XSRF-TOKEN" { print $7 }' "$WORK/jar")
  check "laravel wrote the cache" '"ok":true' "$(req $PROXY/cache/from-php -H "x-csrf-token: $token" -d value=from-laravel)"

  remap node
  check "/whoami moved to adonis" 'node' "$(served_by $PROXY/whoami)"
  check "adonis knows laravel's user" '{"lane":"node","userId":"42"} [200]' "$(req $PROXY/whoami)"
  check "adonis reads laravel's cache" '"value":"from-laravel"' "$(req $PROXY/cache/from-php)"
  url=$PROXY/cache/from-node
  check "adonis: POST without token" '[419]' "$(req $url -d value=x)"
  check "adonis: POST with a wrong token" '[419]' "$(req $url -d value=x -H 'x-csrf-token: nope')"
  check "adonis: x-csrf-token" '[200]' "$(req $url -d value=from-adonis -H "x-csrf-token: $token")"
  check "adonis: _token field" '[200]' "$(req $url -d value=from-adonis -d "_token=$token")"
  check "adonis: x-xsrf-token" '[200]' "$(req $url -d value=from-adonis -H "x-xsrf-token: $xsrf")"
  cookies=$(req -D - -o /dev/null $PROXY/whoami | grep -i '^set-cookie' || true)
  [ -z "$cookies" ] && cookies=none
  check "the lane sets no cookies of its own" 'none' "$cookies"
  check "login is pinned to laravel" 'php' "$(served_by -X GET $PROXY/login)"

  remap php
  check "/whoami moved back to laravel" 'php' "$(served_by $PROXY/whoami)"
  check "laravel reads adonis's cache entry" '"value":"from-adonis"' "$(req $PROXY/cache/from-node)"
  cp "$WORK/jar" "$WORK/before-logout"
  remap node
  token=$(req -X GET $PROXY/login | sed -n 's/.*"csrfToken":"\([^"]*\)".*/\1/p')
  check "log out on laravel" '"userId":null' "$(req -X POST $PROXY/logout -H "x-csrf-token: $token")"
  check "adonis sees the logout" '[401]' "$(req $PROXY/whoami)"
  check "the old cookie is dead in adonis" '[401]' "$(curl -sS -m 5 -b "$WORK/before-logout" -w ' [%{http_code}]' $PROXY/whoami)"
  stop
done

[ "$fails" = 0 ] && echo "all passed" || { echo "$fails failed"; exit 1; }
