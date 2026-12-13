---
app: adonis
---

# AdonisJS

What laneshift needs from an AdonisJS app, and what a lane cannot do.

## Requirements

AdonisJS 7 with the `aes256gcm` encryption driver, Node 24+, Go (to build the proxy) and the toolchain of your lane. Set up with the [Quick start](/quick-start).

Sign-in stays in AdonisJS. Lanes read the same session and CSRF secret, and can share the cache.

## Configure

```ts
// config/laneshift.ts
import env from '#start/env'
import { defineConfig } from 'laneshift-adonis'

export default defineConfig({
  app_url: env.get('APP_URL'),
  lanes: { go: { url: 'http://127.0.0.1:7002' } },    // rust: 7001, php: 7003
  routes: [{ path: '/api/*', lane: 'go' }],
  pins: [{ path: '/account/enter', reason: 'auth' }],  // your own login paths, if any
})
```

```bash
node ace laneshift:export-config    # tmp/laneshift/config.json
```

**Check:** `curl -i http://127.0.0.1:8080/` answers with `X-Laneshift-Lane: node`. That is your AdonisJS app.

## Limits

- Lanes cannot write sessions (login, logout, flash). A remember-me user whose session expired is a guest to a lane.
- No locks, queues, API tokens, maintenance mode, feature flags, rate limits or database models in lanes.
- `dynamodb`, `file` and `memory` session stores are not supported.
- Share the cache only through a Redis-only store (no memory layer).

<div data-for-lane="rust go">

The lane does not read `_csrf` from a JSON body or the query string: send the `x-csrf-token` header.

</div>

The full list is in [DESIGN.md](https://github.com/dply-io/laneshift/blob/main/adapters/adonis/DESIGN.md#not-supported).
