#!/usr/bin/env bash
# End to end: log in on AdonisJS through laneshift-proxy, then check that the Rust, Go,
# Laravel and Rails lanes recognise the user, render the console, check CSRF, share the cache, and that a route
# can be moved to any lane and back. Once per session driver. Same needs as run.sh, PHP and Ruby included (redis db 14, prefix
# ls-adonis-demo:, ports 18620-18626; PORT_BASE moves them). Stops only the processes it started.
set -euo pipefail
cd "$(dirname "$0")"
. ./stack.sh
fails=0

[ -n "${PHP_PORT:-}" ] && [ -n "${RAILS_PORT:-}" ] || die "the e2e needs PHP 8.2+ with composer and Ruby 3.3+"
LANES="rust go php rails"
port_of() { case $1 in rust) echo $RUST_PORT ;; go) echo $GO_PORT ;; php) echo $PHP_PORT ;; rails) echo $RAILS_PORT ;; esac; }
prepare
rm -f tmp/db.sqlite3

check() { # name, expected, actual
  if [[ "$3" == *"$2"* ]]; then
    echo "  ok    $1"
  else
    echo "  FAIL  $1: wanted '$2', got '$3'"
    fails=$((fails + 1))
  fi
}
req() { curl -sS -m 10 -b "$WORK/jar" -c "$WORK/jar" -w ' [%{http_code}]' "$@"; }
# Ask one lane, whatever the route map says (loopback only, allow_force_lane).
as() { local lane=$1; shift; req -H "X-Laneshift-Force-Lane: $lane" "$@"; }
headers() { req -D - -o /dev/null "$@" | tr -d '\r' | tr '[:upper:]' '[:lower:]'; }
served_by() { headers "$@" | sed -n 's/^x-laneshift-lane: //p'; }
# Rewrite the exported route map in place, as a re-export would, and let the proxy hot-reload.
remap() { # JSON merged over the exported config
  node -e '
    const fs = require("node:fs"), file = "tmp/laneshift/config.json"
    const next = { ...JSON.parse(fs.readFileSync(file)), ...JSON.parse(process.argv[1]) }
    fs.writeFileSync(file + ".tmp", JSON.stringify(next))
    fs.renameSync(file + ".tmp", file)' "$1"
}
# Waits until /whoami is answered by the lane.
moved_to() { # lane, curl arguments
  local want=$1 got=; shift
  for _ in $(seq 50); do
    got=$(served_by "$@" $PROXY/whoami)
    [ "$got" = "$want" ] && break
    node -e 'setTimeout(()=>{},200)'
  done
  echo "$got"
}

for driver in cookie redis database; do
  echo "SESSION_DRIVER=$driver"
  export SESSION_DRIVER=$driver
  rm -f "$WORK/jar"
  start_stack

  check "every lane healthy" '"ok":true' "$(curl -sS -m 5 $PROXY/__laneshift/health || true)"

  for lane in $LANES; do
    check "guest is rejected by $lane" '[401]' "$(as $lane $PROXY/whoami)"
    check "guest console goes to login ($lane)" '[303]' "$(as $lane -o /dev/null $PROXY/console)"
    direct=$(headers http://127.0.0.1:$(port_of $lane)/__laneshift/health -H 'x-laneshift-request-id: e2e-1' -H 'traceparent: 00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01')
    check "$lane echoes the request id" 'x-laneshift-request-id: e2e-1' "$direct"
    check "$lane continues the trace" 'traceparent: 00-0af7651916cd43dd8448eb211c80319c-' "$direct"
  done
  direct=$(headers http://127.0.0.1:$PORT/__laneshift/health -H 'x-laneshift-request-id: e2e-1')
  check "adonis echoes the request id" 'x-laneshift-request-id: e2e-1' "$direct"
  check "guest sees the login page" 'Sign in</button>' "$(req $PROXY/)"
  check "guest console goes to login (node)" '[302]' "$(req -o /dev/null $PROXY/console)"

  token=$(req $PROXY/ | sed -n 's/.*name="_csrf" value="\([^"]*\)".*/\1/p' | head -1)
  check "wrong password goes back to the form" 'did not match' "$(req -L $PROXY/login --data-urlencode "_csrf=$token" -d email=demo@example.com -d password=nope)"
  token=$(req $PROXY/ | sed -n 's/.*name="_csrf" value="\([^"]*\)".*/\1/p' | head -1)
  check "log in on adonis" '[302]' "$(req -o /dev/null $PROXY/login --data-urlencode "_csrf=$token" -d email=demo@example.com -d password=secret-password)"

  me=$(req $PROXY/whoami)
  token=$(sed -n 's/.*"csrfToken":"\([^"]*\)".*/\1/p' <<<"$me")
  check "node knows user 1" '"userId":1' "$me"
  for lane in $LANES; do
    check "$lane knows user 1" '"userId":"1"' "$(as $lane $PROXY/whoami)"
    check "$lane whoami has the email" '"email":"demo@example.com"' "$(as $lane $PROXY/whoami)"
  done

  check "the switcher is told every lane" '"lanes":["go","node","php","rails","rust"]' "$(req $PROXY/__laneshift/fallback)"
  for lane in node $LANES; do
    cookie=(-H "cookie: laneshift_lane=$lane")
    check "switcher cookie moves /whoami to $lane" "$lane" "$(served_by "${cookie[@]}" $PROXY/whoami)"
    for path in /login /logout; do
      check "with cookie=$lane, $path stays on the origin" 'node' "$(served_by "${cookie[@]}" $PROXY$path)"
      [ $lane = node ] || check "forced $lane, $path stays on the origin" 'node' "$(served_by -X POST -H "X-Laneshift-Force-Lane: $lane" $PROXY$path)"
    done
    page=$(as $lane $PROXY/console)
    check "$lane renders the console" "data-lane=\"$lane\"" "$page"
    check "$lane console shows the user" 'id="email">demo@example.com</dd>' "$page"
    check "$lane console shows the store" "<dd>$driver</dd>" "$page"
    [[ "$page" != *'{{'* ]] || check "$lane console has no unfilled placeholders" 'none' '{{'
    button=(as $lane $PROXY/cache/e2e-button -H 'accept: application/json' -H "referer: $PROXY/console" -d value=button)
    check "$lane console: 'Try without CSRF token' is refused" '[403]' "$("${button[@]}")"
    check "$lane console: 'Write' succeeds" '[200]' "$("${button[@]}" -H "x-csrf-token: $token")"
  done

  # Move a route with the route map: node -> each lane -> node, the same session throughout.
  for lane in $LANES node; do
    remap "{\"routes\":[{\"path\":\"/whoami\",\"lane\":\"$lane\"}]}"
    check "route map moves /whoami to $lane" "$lane" "$(moved_to $lane)"
    check "$lane answers it for the same user" 'demo@example.com' "$(req $PROXY/whoami)"
  done
  check "a route rule beats the visitor's cookie" 'node' "$(served_by -H 'cookie: laneshift_lane=go' $PROXY/whoami)"
  canary='{"routes":[{"path":"/whoami","lane":"rust","canary":{"lane":"go","percent":PERCENT}}]}'
  remap "${canary/PERCENT/100}"
  check "canary 100% from rust to go" 'go' "$(moved_to go)"
  remap "${canary/PERCENT/0}"
  check "canary rolled back to rust" 'rust' "$(moved_to rust)"
  rm -f "$WORK/shadow.jsonl"
  remap "{\"shadow\":{\"report\":\"$WORK/shadow.jsonl\",\"sample\":1},\"routes\":[{\"path\":\"/whoami\",\"lane\":\"go\",\"shadow\":true,\"shadow_lane\":\"rust\"}]}"
  check "rust shadows go: go answers" 'go' "$(moved_to go)"
  for _ in $(seq 25); do [ -s "$WORK/shadow.jsonl" ] && break; req -o /dev/null $PROXY/whoami >/dev/null; node -e 'setTimeout(()=>{},200)'; done
  report=$(head -1 "$WORK/shadow.jsonl" 2>/dev/null || true)
  check "the shadow report compares go" '"lane":"go"' "$report"
  check "the shadow report compares rust" '"lane":"rust"' "$report"
  remap '{"routes":[]}'
  check "route removed: back on the origin" 'node' "$(moved_to node)"

  xsrf=$(awk '$6 == "XSRF-TOKEN" { print $7 }' "$WORK/jar")
  for lane in $LANES; do
    url=$PROXY/cache/from-$lane
    post=(as $lane $url)
    check "$lane POST without token" '[403]' "$("${post[@]}" -d value=x)"
    check "$lane POST with a wrong token" '[403]' "$("${post[@]}" -d value=x -H 'x-csrf-token: abcdefgh-nope')"
    check "$lane POST with x-csrf-token" '[200]' "$("${post[@]}" -d "value=hi-from-$lane" -H "x-csrf-token: $token")"
    check "$lane POST with _csrf field" '[200]' "$("${post[@]}" -d "value=hi-from-$lane" --data-urlencode "_csrf=$token")"
    check "$lane POST with x-xsrf-token" '[200]' "$("${post[@]}" -d "value=hi-from-$lane" -H "x-xsrf-token: $xsrf")"
    check "adonis reads $lane's cache entry" "\"value\":\"hi-from-$lane\"" "$(req $PROXY/cache/from-$lane)"
    minted=$(as $lane $PROXY/console | sed -n 's/.*data-csrf="\([^"]*\)".*/\1/p')
    check "Shield accepts the token $lane minted" '[200]' "$(as node $PROXY/cache/minted-$lane -d value=x -H "x-csrf-token: $minted")"
  done

  check "node writes the cache" '"ok":true' "$(req $PROXY/cache/from-node -H "x-csrf-token: $token" -H 'content-type: application/json' -d '{"value":"hi-from-node"}')"
  for lane in $LANES; do
    check "$lane reads it" '"value":"hi-from-node"' "$(as $lane $PROXY/cache/from-node)"
  done
  check "rust reads go's entry" '"value":"hi-from-go"' "$(as rust $PROXY/cache/from-go)"
  check "php reads rails' entry" '"value":"hi-from-rails"' "$(as php $PROXY/cache/from-rails)"
  check "rails reads php's entry" '"value":"hi-from-php"' "$(as rails $PROXY/cache/from-php)"

  req $PROXY/cache/tagged -H "x-csrf-token: $token" -H 'content-type: application/json' -d '{"value":"tagged","tag":"demo"}' >/dev/null
  for lane in $LANES; do
    check "$lane reads a tagged entry" '"value":"tagged"' "$(as $lane $PROXY/cache/tagged)"
  done
  check "adonis deletes by tag" '"ok":true' "$(req -X DELETE $PROXY/cache-tags/demo -H "x-csrf-token: $token")"
  for lane in $LANES; do
    check "$lane sees the tag deletion" '"value":null' "$(as $lane $PROXY/cache/tagged)"
  done

  cp "$WORK/jar" "$WORK/before-logout"
  minter=rust
  [ $driver = redis ] && minter=go
  token=$(as $minter $PROXY/console | sed -n 's/.*name="_csrf" value="\([^"]*\)".*/\1/p' | head -1)
  check "adonis accepts the token $minter minted" '[302]' "$(req -o /dev/null $PROXY/logout --data-urlencode "_csrf=$token")"
  for lane in $LANES; do
    check "$lane sees the logout" '[401]' "$(as $lane $PROXY/whoami)"
  done
  check "node sees the logout" '"userId":null' "$(req $PROXY/whoami)"
  # A stateful store forgets the old id. The cookie store keeps the whole session in the cookie, so nothing (AdonisJS
  # included) can revoke a copied one: assert that, rather than skip it, so the limit stays visible.
  replay() { curl -sS -m 5 -b "$WORK/before-logout" -w ' [%{http_code}]' -H "X-Laneshift-Force-Lane: $1" $PROXY/whoami; }
  for lane in $LANES; do
    if [ "$driver" != cookie ]; then
      check "old cookie is dead in $lane" '[401]' "$(replay $lane)"
    else
      check "cookie store CANNOT revoke: a replayed old cookie is still logged in ($lane)" '"userId":"1"' "$(replay $lane)"
    fi
  done
  if [ "$driver" != cookie ]; then
    check "old cookie is a guest in node" '"userId":null' "$(replay node)"
  else
    check "cookie store CANNOT revoke: a replayed old cookie is still logged in (node)" '"userId":1' "$(replay node)"
  fi
  stop
done

[ "$fails" = 0 ] && echo "all passed" || { echo "$fails failed"; exit 1; }
