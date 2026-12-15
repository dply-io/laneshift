#!/usr/bin/env bash
# Crawl a running laneshift stack and check it end to end.
#   PORT=8190 PHP_PORT=8091 ./run.sh &
#   BASE=http://localhost:8190 scripts/crawl.sh
# 1. links: breadth-first from /, /site/, /demo/home, /docs/ (logged in); every same-origin href/src must be 2xx/3xx.
# 2. lanes: the calls each demo page makes must be answered by the right lane (X-Laneshift-Lane) with the right content.
# One PASS/FAIL line per check, a summary, exit 1 on any FAIL. Env: BASE, EMAIL, PASSWORD, MAX (page cap).
# Works on macOS bash 3.2 and Linux; needs curl, awk, sed, grep.
set -uo pipefail
BASE=${BASE:-http://localhost:8080}; BASE=${BASE%/}
EMAIL=${EMAIL:-demo@example.com}; PASSWORD=${PASSWORD:-password}; MAX=${MAX:-5000}
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT; J=$T/jar
pass=0; fail=0
ok()  { pass=$((pass+1)); printf 'PASS  %s\n' "$*"; }
bad() { fail=$((fail+1)); printf 'FAIL  %s\n' "$*"; }
get() { curl -s -m 15 -b "$J" -c "$J" -o "$T/body" -D "$T/head" -w '%{http_code}' "$@"; }  # body $T/body, headers $T/head
hdr() { tr -d '\r' <"$T/head" | awk -F': ' -v k="$1" 'tolower($1)==k{print $2}' | tail -1; }

# ---- login (CSRF form) ----
get "$BASE/login" >/dev/null
tok=$(grep -o 'name="_token" value="[^"]*"' "$T/body" | head -1 | sed 's/.*value="//;s/"//')
get -X POST --data-urlencode "_token=$tok" --data-urlencode "email=$EMAIL" --data-urlencode "password=$PASSWORD" "$BASE/login" >/dev/null
get "$BASE/demo/home" >/dev/null
grep -q "$EMAIL" "$T/body" && ok "login as $EMAIL" || bad "login as $EMAIL (home does not show the user)"

# ---- 1. link crawl ----
seen=$T/seen; queue=$T/queue; : >"$seen"; printf '/\n/site/\n/demo/home\n/docs/\n/shop\n/cart\n/art/icons.svg\n/favicon.svg\n' >"$queue"
n=0; broken=0
while [ -s "$queue" ] && [ "$n" -lt "$MAX" ]; do
  line=$(head -1 "$queue"); sed -i.bak 1d "$queue"; url=${line%%$'\t'*}; from=; case $line in *$'\t'*) from=${line#*$'\t'};; esac
  grep -qxF -- "$url" "$seen" && continue; echo "$url" >>"$seen"
  [ "$url" = /logout ] && continue                               # logout is a POST form
  n=$((n+1)); code=$(get "$BASE$url")
  case $code in 2??|3??) ;; *) broken=$((broken+1)); bad "link $url -> $code${from:+ (from $from)}";; esac
  ct=$(hdr content-type); dir=${url%/*}/
  case $ct in text/html*|text/css*|image/svg*) ;; *) continue;; esac
  {
    # every reference a browser would fetch: href/src (incl. <use href>, <link rel=icon>), srcset, og/twitter images, CSS url()
    grep -oE '(href|src|data-src|poster|data)="[^"]*"' "$T/body" | sed -E 's/^[a-z-]+="//;s/"$//'
    grep -oE '(srcset|imagesrcset)="[^"]*"' "$T/body" | sed -E 's/^[a-z]+="//;s/"$//' | tr ',' '\n' | awk '{print $1}'
    grep -oE '<meta[^>]*(og:image|twitter:image)[^>]*>' "$T/body" | grep -oE 'content="[^"]*"' | sed -E 's/^content="//;s/"$//'
    grep -oE 'url\([^)]*[/.][^)]*\)' "$T/body" | sed -E "s/^url\(//;s/\)\$//;s/^['\"]//;s/['\"]\$//"
  } | sed -E 's/&amp;/\&/g' | while read -r l; do
    case $l in
      ''|'#'*|mailto:*|tel:*|javascript:*|data:*|*'${'*|*'{{'*|*'<'*|*'\\'*) continue;;   # ${..}: a JS template literal in an inline script, not a link
      http://localhost:*|http://127.0.0.1:*) l=/${l#*://*/};;
      http*|//*) continue;;                                      # external: not ours to judge
      /*) ;;
      *) l=$dir$l;;
    esac
    l=${l%%#*}; [ -n "$l" ] && printf '%s\t%s\n' "$l" "$url"
  done | sort -u -t "$(printf '\t')" -k1,1 | awk -F'\t' 'NR==FNR{s[$0];next} !($1 in s)' "$seen" - >>"$queue"
done
[ -s "$queue" ] && bad "link crawl stopped at MAX=$MAX pages with links left"
[ "$broken" -eq 0 ] && ok "link crawl: $n URLs, none broken"

# ---- 2. lane checks: path, expected lane ('' = any), body regex, extra curl args ----
check() {
  local path=$1 want=$2 re=$3; shift 3
  local code got; code=$(get "$@" "$BASE$path"); got=$(hdr x-laneshift-lane)
  if [[ $code != 2* ]]; then bad "$path -> $code"
  elif [ -n "$want" ] && [ "$got" != "$want" ]; then bad "$path served by '$got', want '$want'"
  elif [ -n "$re" ] && ! grep -Eq -- "$re" "$T/body"; then bad "$path ($got) body lacks /$re/"
  else ok "$path -> ${got:-?} /$re/"; fi
}
for p in home routes search export session cache queue models shadow ops edge bench doctor; do check "/demo/$p" php '<h1'; done
check /shop go 'product'; check /cart rust 'shop-strip'; check /shop/routes php 'shop-strip'
check '/search?q=lamp'                      rust 'lamp|Lamp'
check '/lane/rust/session'                  rust "$EMAIL|user"
check '/lane/go/session'                    go   "$EMAIL|user"
check '/lane/php/session'                   php  "$EMAIL|user"
check '/lane/rust/products?limit=3'         rust '"name"|"slug"|"title"'
check '/lane/go/products?limit=3'           go   '"name"|"slug"|"title"'
check '/lane/php/products?limit=3'          php  '"name"|"slug"|"title"'
check '/export/products.csv'                go   'id,|slug'
check '/lane/rust/cache/remember?key=verify&ttl=30' rust 'computed_by'
check '/lane/go/cache/remember?key=verify&ttl=30'   go   'computed_by'
check '/lane/rust/ping'                     rust 'rust'
check '/lane/go/ping'                       go   'go'
check '/lane/php/ping'                      php  'php'
check '/lane/rust/sse?count=2&interval=50'  rust 'data:' -m 5
check '/lane/go/sse?count=2&interval=50'    go   'data:' -m 5
check '/api/v2/products?q=lamp'             rust '.'
check /demo/edge/log                        php  '.'
check /demo/edge/limiter                    php  '.'
check /demo/events                          php  '^[[{]'
check /__laneshift/health                   ''   '"ok"'
for l in rust go; do   # websocket handshake must switch protocols
  h=$(curl -s -m 3 -i -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' \
        -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' "$BASE/lane/$l/ws" | head -1)
  case $h in *101*) ok "/lane/$l/ws -> 101 Switching Protocols";; *) bad "/lane/$l/ws -> ${h:-no response}";; esac
done
get "$BASE/demo/session" >/dev/null; csrf=$(grep -o 'name="csrf-token" content="[^"]*"' "$T/body" | sed 's/.*content="//;s/"//')
for l in php rust go; do   # CSRF: the PHP-issued token must verify in every lane
  code=$(get -X POST -H "X-CSRF-TOKEN: $csrf" "$BASE/lane/$l/csrf"); got=$(hdr x-laneshift-lane)
  if [[ $code == 2* && ( -z $got || $got == "$l" ) ]] && grep -q '"csrf":"valid"' "$T/body"; then ok "POST /lane/$l/csrf accepts the session token"
  else bad "POST /lane/$l/csrf -> $code (lane '${got:-php}') $(head -c 120 "$T/body")"; fi
done

for w in php rust go; do   # shared cache: a value written by one lane is read by the other two (same Redis key and format)
  v=verify-$w-$$; get -X POST -H 'Content-Type: application/json' -H "X-CSRF-TOKEN: $csrf" -d "{\"key\":\"xlane\",\"value\":\"$v\"}" "$BASE/lane/$w/cache" >/dev/null
  for r in php rust go; do
    check "/lane/$r/cache?key=xlane" "$r" "\"$v\""
  done
done
code=$(get -X POST -H "X-CSRF-TOKEN: wrong" "$BASE/lane/rust/csrf")   # negative control: a bad token must not verify
grep -q '"csrf":"valid"' "$T/body" && bad "POST /lane/rust/csrf accepted a wrong token" || ok "POST /lane/rust/csrf rejects a wrong token"

# ---- 3. round-2 features ----
JSON=(-H 'Content-Type: application/json' -H "X-CSRF-TOKEN: $csrf")
tokof() { grep -o '"token":"[^"]*"' "$T/body" | cut -d'"' -f4; }
# Sanctum: a token minted in the lane authenticates against personal_access_tokens; ability and bad-token errors
get -X POST "${JSON[@]}" -d '{"name":"crawl","abilities":["read"]}' "$BASE/lane/rust/tokens" >/dev/null; rt=$(tokof)
get -X POST -H 'X-Laneshift-Demo: 1' -H 'Content-Type: application/json' -d '{"name":"crawl","abilities":["export"]}' "$BASE/lane/go/tokens" >/dev/null; gt=$(tokof)
J=$T/anon   # from here no login cookie: only the bearer token can authenticate
check /lane/rust/protected rust '"ok":true' -H "Authorization: Bearer $rt"
code=$(get -H "Authorization: Bearer $rt" "$BASE/lane/rust/protected?ability=write")
[ "$code" = 403 ] && ok "rust sanctum: token without the ability -> 403" || bad "rust sanctum: missing ability -> $code, want 403"
code=$(get "$BASE/lane/rust/protected"); [ "$code" = 401 ] && ok "rust sanctum: no token -> 401" || bad "rust sanctum: no token -> $code"
check /lane/go/me go '"token_id"' -H "Authorization: Bearer $gt"
check /lane/go/me/export go '"token_id"' -H "Authorization: Bearer $gt"
code=$(get -H "Authorization: Bearer ${gt}x" "$BASE/lane/go/me"); [ "$code" = 401 ] && ok "go sanctum: bad token -> 401" || bad "go sanctum: bad token -> $code"
J=$T/jar
# Tracing: the proxy's traceparent reaches the lane, which continues the trace as a child span
tp=00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01
for l in rust go; do
  get -H "traceparent: $tp" "$BASE/lane/$l/trace" >/dev/null
  grep -q 0af7651916cd43dd8448eb211c80319c "$T/body" && [ -n "$(hdr x-laneshift-request-id)" ] && [ "$(hdr x-laneshift-trace-id)" = 0af7651916cd43dd8448eb211c80319c ] \
    && ok "trace: /lane/$l/trace joins trace 0af7… and the response carries request + trace ids" || bad "trace: /lane/$l/trace did not continue the trace"
done
# Maintenance: PHP 'down' (via the demo's ops page) must 503 every lane, 'up' restores them
post_ops() { get -X POST "${JSON[@]}" -d "$2" "$BASE/demo/ops/$1" >/dev/null; }
post_ops maintenance '{"down":true}'
for p in '/search?q=a' /lane/go/session /export/products.csv /shop; do code=$(get "$BASE$p"); [ "$code" = 503 ] && ok "maintenance: $p -> 503" || bad "maintenance: $p -> $code, want 503"; done
post_ops maintenance '{"down":false}'
code=$(get "$BASE/search?q=a"); [ "$code" = 200 ] && ok "maintenance: back up -> 200" || bad "maintenance: after up -> $code"
# Feature flags: PHP writes, Go evaluates the same cache entry (Rust reads a different store: see docs/VERIFICATION.md)
post_ops flags '{"name":"new-checkout","value":true}'
get "$BASE/lane/go/features" >/dev/null; grep -Eq '"enabled":true[^}]*"exists":true|"exists":true[^}]*"enabled":true|"name":"new-checkout"[^}]*"enabled":true' "$T/body" \
  && ok "flags: PHP-set new-checkout is seen on in the Go lane" || bad "flags: Go lane does not see the PHP-set flag"
get "$BASE/lane/rust/flags" >/dev/null; grep -q 'new-checkout' "$T/body" \
  && ok "flags: PHP-set new-checkout is seen in the Rust lane" || bad "flags: Rust lane does not see the PHP-set flag (it reads Redis hash laneshift:flags, not the §18 cache entries)"
post_ops flags '{"name":"new-checkout"}'
# Edge rate limit (route rate_limit 5 per 20s on /lane/rust/ping): the 6th hit in a window is a 429 with Retry-After. Last, it blocks that path for the window.
sleep 21; codes=""; for i in 1 2 3 4 5 6 7; do codes="$codes $(get "$BASE/lane/rust/ping")"; done
case $codes in *' 200 200 200 200 200 429'*) ok "edge rate limit: 5 x 200 then 429 ($(hdr retry-after)s Retry-After)";; *) bad "edge rate limit: codes$codes";; esac

printf '\n%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
