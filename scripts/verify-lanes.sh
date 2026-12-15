#!/usr/bin/env bash
# Curl every endpoint the demo pages call and FAIL unless the lane that answered (the proxy's X-Laneshift-Lane
# response header, never the body) is the expected one. Real stack only: nothing is mocked.
#   ./run.sh &                                  # or PORT=18180 PHP_PORT=18101 RUST_PORT=17101 GO_PORT=17102 REDIS_PORT=16391 ./run.sh &
#   BASE=http://localhost:8080 scripts/verify-lanes.sh
#   scripts/verify-lanes.sh --write-lanes   also rewrite demo/config/demo-lanes.json (the lane badges of the Demo menu)
# Every check belongs to a demo page (`pk <page-key>`). A page shows a lane badge only when ALL of that lane's checks for
# the page passed with X-Laneshift-Lane == that lane; the script fails when demo/config/demo-lanes.json does not match.
# Extra checks live in scripts/verify-lanes.d/*.sh (sourced here; they can use check/get/hdr/jqs/pk/ok/bad).
# Env: BASE, EMAIL, PASSWORD. Exit 1 on any FAIL. Works on macOS bash 3.2; needs curl, awk, sed, grep, python3.
set -uo pipefail
BASE=${BASE:-http://localhost:8080}; BASE=${BASE%/}
EMAIL=${EMAIL:-demo@example.com}; PASSWORD=${PASSWORD:-password}
HERE=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT; J=$T/jar
WRITE=0; [ "${1:-}" = --write-lanes ] && WRITE=1
pass=0; fail=0; PK=; PL=; RES=$T/results; : >"$RES"
pk()  { PK=$1; PL=; }                                   # the demo page the next checks prove
rec() { [ -n "$PK" ] && [ -n "$PL" ] && echo "$PK $PL $1" >>"$RES"; return 0; }
ok()  { pass=$((pass+1)); printf 'PASS  %s\n' "$*"; rec ok; }
bad() { fail=$((fail+1)); printf 'FAIL  %s\n' "$*"; rec bad; }
get() { curl -s -m 20 -b "$J" -c "$J" -o "$T/body" -D "$T/head" -w '%{http_code}' "$@"; }
hdr() { tr -d '\r' <"$T/head" | awk -F': ' -v k="$1" 'tolower($1)==k{print $2}' | tail -1; }

# check METHOD PATH EXPECTED_LANE EXPECTED_STATUS BODY_REGEX [curl args...]
# EXPECTED_LANE is exact ("php"); a "|" alternation is allowed for the one route that is split on purpose (canary).
check() {
  local m=$1 path=$2 want=$3 st=$4 re=$5; shift 5
  local code got; PL=; case $want in php|rust|go) PL=$want;; esac     # a plain lane name is what the page's badge is judged on
  code=$(get -X "$m" "$@" "$BASE$path"); got=$(hdr x-laneshift-lane)
  if [ "$code" != "$st" ]; then bad "$m $path -> $code, want $st ($(head -c 100 "$T/body" | tr '\n' ' '))"
  elif ! [[ $got =~ ^($want)$ ]]; then bad "$m $path answered by '${got:-none}', want '$want'"
  elif [ -n "$re" ] && ! grep -Eq -- "$re" "$T/body"; then bad "$m $path ($got) body lacks /$re/"
  else ok "$m $path -> $got"; fi
}
jqs() { python3 -c 'import sys,json
d=json.load(sys.stdin)
for k in sys.argv[1:]:
    d=d.get(k) if isinstance(d,dict) else None
print("" if d is None else d)' "$@" <"$T/body"; }

# ---- login (the CSRF form, like the browser) ----
get "$BASE/login" >/dev/null
tok=$(grep -o 'name="_token" value="[^"]*"' "$T/body" | head -1 | sed 's/.*value="//;s/"//')
get -X POST --data-urlencode "_token=$tok" --data-urlencode "email=$EMAIL" --data-urlencode "password=$PASSWORD" "$BASE/login" >/dev/null
get "$BASE/demo/home" >/dev/null; grep -q "$EMAIL" "$T/body" && ok "login as $EMAIL" || bad "login as $EMAIL"
get "$BASE/demo/session" >/dev/null; csrf=$(grep -o 'name="csrf-token" content="[^"]*"' "$T/body" | sed 's/.*content="//;s/"//')
JSON=(-H 'Content-Type: application/json' -H "X-CSRF-TOKEN: $csrf")

# ---- every /demo page is rendered by PHP (not counted towards a lane badge: the badge is about the feature) ----
for v in "$HERE"/demo/resources/views/demo/*.blade.php; do
  n=$(basename "$v" .blade.php)
  case $n in shadow-data) continue;; esac   # fragments / POST-only, not pages
  check GET "/demo/$n" php 200 '<h1'
done
check GET /demo/home php 200 '[Ll]aneshift'
# the pages' live badge reads the proxy's header; no page may trust a lane name the lane wrote about itself
if grep -rniE "x-served-by|data\.lane" "$HERE"/demo/resources/views/demo "$HERE"/demo/public/demo/demo.js >/dev/null 2>&1; then
  bad "a demo page still reads X-Served-By / data.lane: $(grep -rniE 'x-served-by|data\.lane' "$HERE"/demo/resources/views/demo "$HERE"/demo/public/demo/demo.js | cut -c1-120 | head -3 | tr '\n' ' ')"
else ok "demo pages read only X-Laneshift-Lane"; fi
# the status-bar badge asks the page's own URL with HEAD: the proxy must route HEAD to the same lane that renders it
pk shop
for want in '/shop go' '/cart rust' '/shop/routes php' '/checkout php'; do
  set -- $want
  got=$(curl -s -I -m 10 -b "$J" "$BASE$1" | tr -d '\r' | awk -F': ' 'tolower($1)=="x-laneshift-lane"{print $2}')
  PL=$2; [ "$got" = "$2" ] && ok "HEAD $1 -> $2" || bad "HEAD $1 answered by '${got:-none}', want $2"
  check GET "$1" "$2" 200 'laneshift'
done

# ---- route-map routes (the proxy decides; the page shows the lane that answered) ----
pk search; check GET '/search?q=lamp' rust 200 '"count"'
pk rcache; check GET /lane/go/tagged go 200 '.'; check GET '/demo/rcache/catalog' php 200 '.'
pk canary-live; PL=; check GET /demo/canary-live/hit 'php|go' 200 '"ok"|"lane"'
pk canary; check GET /lane/go/ping 'go|php' 200 'pong|lane'     # canary: 30% of these go to php on purpose
pk shadow; check GET '/api/v2/products?q=mug' rust 200 '"data"'

# ---- shared lane contract, one row per lane ----
for l in php rust go; do
  pk session
  check GET "/lane/$l/session"                  $l 200 "$EMAIL|user"
  check POST "/lane/$l/csrf"                    $l 200 '"csrf":"valid"' "${JSON[@]}" -d '{}'
  check POST "/lane/$l/csrf"                    $l 419 'invalid|mismatch' -H 'X-CSRF-TOKEN: wrong' -H 'Content-Type: application/json' -d '{}'
  pk models;  check GET "/lane/$l/products?limit=3"         $l 200 '"products"'
  pk search;  check GET "/lane/$l/search?q=lamp"            $l 200 '"results"'
  pk cache
  check GET "/lane/$l/cache?key=greeting"       $l 200 'key'
  check GET "/lane/$l/cache/remember?key=verify&ttl=30" $l 200 'computed_by'
  check POST "/lane/$l/cache"                   $l 200 'stored|ok' "${JSON[@]}" -d "{\"key\":\"verify-$l\",\"value\":\"v-$l-$$\"}"
  check GET  "/lane/$l/cache?key=verify-$l"     $l 200 "v-$l-$$"
  pk queue;   check POST "/lane/$l/queue"                   $l 200 'queued|lane|pushed' "${JSON[@]}" -d '{"target":"php","note":"verify-lanes"}'
  # go's /ping is canaried 70/30 to php on purpose: retry until go answers (FAIL if it never does in 12 tries)
  pk bench; PL=$l; got=; for _i in 1 2 3 4 5 6 7 8 9 10 11 12; do code=$(get "$BASE/lane/$l/ping"); got=$(hdr x-laneshift-lane); [ "$got" = "$l" ] && [ "$code" = 200 ] && break; done
  if [ "$got" = "$l" ] && [ "$code" = 200 ]; then ok "GET /lane/$l/ping -> $got"; else bad "GET /lane/$l/ping answered by '${got:-none}' ($code), want '$l'"; fi
  pk edge;    check GET "/lane/$l/sse?count=2&interval=50" $l 200 'data:' -m 5
  pk edge;    check GET "/lane/$l/trace"                    $l 200 'trace'
done
for l in rust go; do
  pk edge
  h=$(curl -s -m 3 -i -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' "$BASE/lane/$l/ws" | head -1)
  PL=$l; case $h in *101*) ok "WS /lane/$l/ws -> 101";; *) bad "WS /lane/$l/ws -> ${h:-none}";; esac
done

# ---- /lane/<l>/info: what each lane itself says about the stack (route map, console, doctor, ops pages) ----
for l in php rust go; do
  for k in routes console doctor ops; do pk $k; check GET "/lane/$l/info?path=/search" $l 200 '"route_for"'; done
  pk routes
  for want in '/search rust' '/export/products.csv go' '/shop go' '/cart rust' '/lane/go/session go' '/lane/rust/session rust'; do
    set -- $want; get "$BASE/lane/$l/info?path=$1" >/dev/null
    PL=$l; [ "$(python3 -c 'import json;print(json.load(open("'$T'/body"))["route_for"]["lane"])')" = "$2" ] && ok "routes: $l's own matcher sends $1 to $2" || bad "routes: $l's own matcher sends $1 to $(jqs route_for lane), want $2"
  done
  pk doctor; get "$BASE/lane/$l/info" >/dev/null; PL=$l
  python3 -c 'import json,sys;c=json.load(open("'$T'/body"))["checks"];sys.exit(0 if c["redis"] and c["database"] else 1)' && ok "doctor: $l reaches redis and the database" || bad "doctor: $l checks failed: $(jqs checks)"
  pk ops; get "$BASE/lane/$l/info" >/dev/null; PL=$l
  [ "$(jqs maintenance)" = False ] && ok "ops: $l reports maintenance off" || bad "ops: $l maintenance = $(jqs maintenance)"
  pk console; get "$BASE/lane/$l/info" >/dev/null; PL=$l
  [ -n "$(jqs runtime)" ] && ok "console: $l reports its runtime and pid ($(jqs runtime))" || bad "console: $l reported no runtime"
done

# ---- 24 signed URLs: sign in one lane, verify in every lane (the nine-cell matrix the page shows) ----
pk signed
for s in php rust go; do
  check GET "/lane/$s/signed/link?name=a.txt&ttl=30" $s 200 '"url"'
  url=$(jqs url)
  for v in php rust go; do
    check POST "/lane/$v/signed/verify" $v 200 '"valid":\s*true' "${JSON[@]}" -d "{\"url\":\"$url\"}"
    check POST "/lane/$v/signed/verify" $v 200 '"valid":\s*false' "${JSON[@]}" -d "{\"url\":\"${url/a.txt/stolen.txt}\"}"
  done
  path=${url#*://*/}; check GET "/$path" $s 200 'Report #42'
  check GET "/${path/a.txt/stolen.txt}" $s 403 'ignature'
done

# ---- 25 Crypt + Hash: encrypt in A, decrypt in B ----
pk crypt
for a in php rust go; do for b in php rust go; do
  check POST "/lane/$a/crypt/encrypt" $a 200 'payload' "${JSON[@]}" -d '{"text":"verify me"}'; pl=$(jqs payload)
  check POST "/lane/$b/crypt/decrypt" $b 200 'verify me' "${JSON[@]}" -d "{\"payload\":\"$pl\"}"
done; done
for a in php rust go; do for b in php rust go; do   # a cookie set by A is read by B (the jar keeps the Set-Cookie)
  check POST "/lane/$a/crypt/cookie" $a 200 'cookie_value|set' "${JSON[@]}" -d "{\"value\":\"from-$a\"}"
  check GET  "/lane/$b/crypt/cookie" $b 200 "from-$a"
done; done
for a in php rust go; do
  check POST "/lane/$a/hash/make" $a 200 '"hash"' "${JSON[@]}" -d '{"plain":"s3cret"}'; hh=$(jqs hash)
  for b in php rust go; do
    check POST "/lane/$b/hash/check" $b 200 '"check":\s*true'  "${JSON[@]}" -d "{\"plain\":\"s3cret\",\"hashed\":\"$hh\"}"
    check POST "/lane/$b/hash/check" $b 200 '"check":\s*false' "${JSON[@]}" -d "{\"plain\":\"wrong\",\"hashed\":\"$hh\"}"
  done
done

# ---- 26 validation: the same input gives the same status and the same Laravel body in every lane ----
pk validation
bad_in='{"name":"Al","email":"demo@example.com","age":12,"password":"short","password_confirmation":"different","role":"admin","tos":null,"tags":["ok","not ok!"]}'
good_in='{"name":"Alice","email":"alice-verify@new.test","age":31,"password":"a long password","password_confirmation":"a long password","role":"seller","tos":"on","tags":["red","blue"]}'
for l in php rust go; do
  check POST "/lane/$l/validate" $l 422 '"errors"' "${JSON[@]}" -d "$bad_in"; python3 -c 'import json,sys;d=json.load(sys.stdin);d.pop("lane",None);print(json.dumps(d))' <"$T/body" >"$T/v422.$l"
  check POST "/lane/$l/validate" $l 200 '"valid":\s*true' "${JSON[@]}" -d "$good_in"
done
PL=; cmp -s "$T/v422.php" "$T/v422.rust" && cmp -s "$T/v422.php" "$T/v422.go" && ok "validation: the 422 body is identical in php, rust and go" || bad "validation: 422 bodies differ between lanes"

# ---- 27 resources + pagination ----
pk resources
for k in length simple cursor; do
  for l in php rust go; do
    check GET "/lane/$l/products/page?kind=$k&per_page=4" $l 200 '"data"'
    python3 -c 'import sys,json;sys.stdout.write(json.dumps(json.load(sys.stdin)).replace("/lane/'$l'/","/lane/X/"))' <"$T/body" >"$T/pg.$k.$l"
  done
  PL=; cmp -s "$T/pg.$k.php" "$T/pg.$k.rust" && cmp -s "$T/pg.$k.php" "$T/pg.$k.go" && ok "pagination ($k): php, rust and go bodies are identical" || bad "pagination ($k): lane bodies differ"
done

# ---- 28 storage + broadcasting ----
png=$T/p.png; printf 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==' | base64 -d >"$png"
for l in rust go; do
  pk storage
  check POST "/lane/$l/upload" $l 200 'stored_as' -H "X-CSRF-TOKEN: $csrf" -F "file=@$png;type=image/png;filename=v.png"
  sp=$(jqs stored_as)
  check GET "/lane/$l/uploads?ttl=30" $l 200 "$sp"
  su=$(python3 -c 'import json,sys;d=json.load(sys.stdin)
print(next((f["signed_url"] for f in d["files"] if f["path"]=="'"$sp"'"),""))' <"$T/body"); su=/${su#*://*/}
  if [ "$su" != / ]; then check GET "$su" $l 200 ''; else PL=$l; bad "/lane/$l/uploads gave no signed url"; fi
  check GET "${su}x" $l 403 ''
  check POST "/lane/$l/uploads/delete?path=$sp" $l 200 'deleted' -H "X-CSRF-TOKEN: $csrf"
  check GET "/lane/$l/s3/presign?path=a.txt" $l 200 'X-Amz-Signature'
  pk broadcast
  check POST "/lane/$l/broadcast" $l 200 'body_md5' "${JSON[@]}" -d '{"channel":"demo.verify","event":"Ping","message":"hi"}'
  check POST "/lane/$l/broadcast" $l 403 'demo' "${JSON[@]}" -d '{"channel":"orders","event":"Ping","message":"hi"}'
  check POST "/lane/$l/broadcast/auth" $l 200 '"auth"' -H "X-CSRF-TOKEN: $csrf" --data-urlencode socket_id=1.2 --data-urlencode channel_name=private-demo.x
  check GET "/lane/$l/broadcast/log" $l 200 'requests'
  h=$(curl -s -m 3 -i -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' "$BASE/lane/$l/broadcast/ws" | head -1)
  PL=$l; case $h in *101*) ok "WS /lane/$l/broadcast/ws -> 101";; *) bad "WS /lane/$l/broadcast/ws -> ${h:-none}";; esac
done
pk storage; check GET /lane/php/storage/list php 200 '.'

# ---- per-feature checks added by the lane slices ----
for f in "$HERE"/scripts/verify-lanes.d/*.sh; do [ -f "$f" ] && . "$f"; done
pk none

# ---- the Demo menu's lane badges come from these results ----
PAGES=$(php -r 'foreach (include $argv[1] as $g) foreach ($g as $p) if (is_array($p) && isset($p["key"], $p["lanes"])) echo $p["key"], " "; ' "$HERE/demo/config/demo-pages.php" 2>/dev/null)
python3 - "$RES" "$HERE/demo/config/demo-lanes.json" "$WRITE" "$PAGES" <<'PY' || fail=$((fail+1))
import json, sys, collections, os
res, out, write = sys.argv[1], sys.argv[2], sys.argv[3] == '1'
st = collections.defaultdict(lambda: collections.defaultdict(lambda: [0, 0]))
for line in open(res):
    k, l, r = line.split()
    st[k][l][0 if r == 'ok' else 1] += 1
lanes = {k: [l for l in ('php', 'rust', 'go') if v[l][0] and not v[l][1]] for k, v in sorted(st.items())}
# every demo page must run in all three lanes. The one exception is listed here, with its reason; anything else missing a lane FAILS.
PHP_ONLY = {'livewire': 'Livewire components only run in PHP; the proxy pins them there'}
gaps = []
assert len(sys.argv[4].split()) >= 20, 'could not read the page list from demo-pages.php'
for k in sys.argv[4].split():
    want_l = ['php'] if k in PHP_ONLY else ['php', 'rust', 'go']
    if lanes.get(k) != want_l:
        gaps.append('%s: proved %s, need %s' % (k, lanes.get(k), want_l))
for g in gaps: print('FAIL  page missing a lane: ' + g)
want = json.dumps(lanes, indent=2) + "\n"
have = open(out).read() if os.path.exists(out) else ''
if write:
    open(out, 'w').write(want); print('WROTE ' + out)
elif have != want:
    print('FAIL  demo/config/demo-lanes.json differs from what this run proved (rerun with --write-lanes):')
    for k in sorted(set(lanes) | set(json.loads(have or '{}'))):
        a, b = lanes.get(k), json.loads(have or '{}').get(k)
        if a != b: print('        %s: committed %s, proved %s' % (k, b, a))
    sys.exit(1)
if gaps: sys.exit(1)
if not write and have == want:
    print('PASS  demo-lanes.json matches the proven lanes (%d pages)' % len(lanes))
PY

printf '\n%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
