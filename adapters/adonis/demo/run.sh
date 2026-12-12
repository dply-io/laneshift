#!/usr/bin/env bash
# The whole demo with one command: AdonisJS, the Rust, Go, Laravel and Rails lanes and
# laneshift-proxy. Ctrl-C stops them all. SESSION_DRIVER=redis (default) | cookie | database.
set -euo pipefail
cd "$(dirname "$0")"
. ./stack.sh

prepare
start_stack

cat <<BANNER

  laneshift for AdonisJS is running

    open      $PROXY
    log in    demo@example.com / secret-password
    sessions  $SESSION_DRIVER
    logs      $WORK

  Ctrl-C to stop.
BANNER

# If any one process dies, say which and stop the rest.
while true; do
  for pid in "${PIDS[@]}"; do
    kill -0 "$pid" 2>/dev/null || { tail -n 20 "$WORK"/*.log >&2; die "a demo process stopped (logs above)"; }
  done
  sleep 1
done
