# Demo-only settings, sourced by e2e.sh. Not secrets: a throwaway key for a local demo.
# The proxy takes PORT_BASE, AdonisJS and the lanes the ports after it (+4 is e2e-laravel.sh's origin).
PORT_BASE=${PORT_BASE:-18620}
export PROXY_PORT=$PORT_BASE RUST_PORT=$((PORT_BASE + 2)) GO_PORT=$((PORT_BASE + 3))
export TZ=UTC HOST=127.0.0.1 PORT=$((PORT_BASE + 1)) NODE_ENV=development LOG_LEVEL=info
export APP_KEY=${APP_KEY:-laneshift-adonis-demo-key-000000}
export APP_URL=http://127.0.0.1:$PORT
export SESSION_DRIVER=${SESSION_DRIVER:-redis}
export REDIS_HOST=127.0.0.1 REDIS_PORT=${REDIS_PORT:-6379} REDIS_DB=14
export REDIS_KEY_PREFIX=ls-adonis-demo:
export DB_DATABASE=db.sqlite3

# Ruby reads source as US-ASCII without a locale (Paddock and CI start us with none).
export LANG=${LANG:-en_US.UTF-8}
