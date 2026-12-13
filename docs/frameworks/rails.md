---
app: rails
---

# Rails

What laneshift needs from a Rails app, and what a lane cannot do.

## Requirements

Rails 8.1, Ruby 3.2+, Go (to build the proxy) and the toolchain of your lane. Set up with the [Quick start](/quick-start).

Sign-in stays in Rails. Lanes see the same user, check Rails' CSRF tokens and share `Rails.cache`.

## Configure

```ruby
# config/initializers/laneshift.rb
Laneshift.configure do |c|
  c.rails_url = ENV.fetch("LANESHIFT_RAILS_URL", "http://127.0.0.1:3000")
  c.lane :go, "http://127.0.0.1:7002"    # rust: 7001, php: 7003, node: 7004
  c.route "/api/*", :go
end
```

```bash
bin/rails laneshift:export    # storage/laneshift/config.json, mode 0600: it holds cookie keys
```

**Check:** export again after you change routes or `secret_key_base`. The proxy reloads by itself. Restart the lanes after a new key. Only the proxy should be able to reach Rails and the lanes.

## Limits

- Sessions: the cookie store, or `:cache_store` with a Redis cache. No ActiveRecord sessions.
- `Rails.cache` is shared only with `:redis_cache_store` given as a single `url:`, cache format 7.1+ and the default coder.
- Cookies must use AES-256-GCM and the JSON serializer. CSRF tokens in their own cookie are not supported.
- Jobs, events, maintenance mode and feature flags are not shared with lanes.
- Rotating `secret_key_base` signs lane users out until you export again.

The full list is in [DESIGN.md](https://github.com/dply-io/laneshift/blob/main/adapters/rails/DESIGN.md#not-supported).
