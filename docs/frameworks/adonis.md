# AdonisJS

Keep AdonisJS and move single routes to Rust, Go or PHP behind `laneshift-proxy`. Lanes read the same session cookie,
signed-in user and CSRF secret, and can share the cache. AdonisJS stays in charge of login: lanes never write sessions.

Needs AdonisJS 7 with the `aes256gcm` encryption driver, Node 24+, Go (to build the proxy) and the toolchain of each lane
you run. Nothing is published to npm, crates.io or a Go module proxy yet, so you install from a checkout.

## Run everything

Five steps, from an empty folder to everything running. After that: [send work between them](/send-work#adonisjs-app).

## 0. New app

Skip this if you have an app.

```bash
npm init adonisjs@latest shop -- -K github:adonisjs/starter-kits/hypermedia --pkg=npm
cd shop
```

## 1. Install

From your AdonisJS app:

```bash
git clone https://github.com/dply-io/laneshift vendor/laneshift
(cd vendor/laneshift/proxy && go build -o laneshift-proxy .)
npm install --install-links file:vendor/laneshift/adapters/adonis/package
node ace configure laneshift-adonis    # config/laneshift.ts, the command, the request middleware
```

## 2. Declare a route

```ts
// config/laneshift.ts
import env from '#start/env'
import { defineConfig } from 'laneshift-adonis'

export default defineConfig({
  app_url: env.get('APP_URL'),
  lanes: { go: { url: 'http://127.0.0.1:7002' } },    // rust: 7001, php: 7003
  routes: [{ path: '/api/*', lane: 'go' }],
  pins: [{ path: '/login' }, { path: '/logout' }, { path: '/signup' }],    // only AdonisJS writes sessions
})
```

```bash
node ace laneshift:export-config    # tmp/laneshift/config.json
```

## 3. Write the lane

A `whoami` for `SESSION_DRIVER=cookie`. Every lane needs the app's `APP_KEY`. Redis and database sessions also work:
see the [adapter README](https://github.com/dply-io/laneshift/blob/main/adapters/adonis/README.md#lanes-next-to-adonisjs). A logged-in session is not a CSRF check: verify
CSRF on every unsafe request.

::: code-group

```go [Go]
// lanes/go/main.go
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	adonis "github.com/dply-io/laneshift/adapters/adonis/go"
)

func main() {
	app, err := adonis.New(adonis.Config{AppKeys: []string{os.Getenv("APP_KEY")}, Driver: "cookie"})
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /__laneshift/health", adonis.Health("go"))
	mux.HandleFunc("GET /api/whoami", func(w http.ResponseWriter, r *http.Request) {
		if s, err := app.Session(r); err == nil {
			if user, ok := s.UserID(); ok {
				fmt.Fprintln(w, "user", user)
				return
			}
		}
		http.Error(w, "Unauthenticated.", http.StatusUnauthorized)
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:7002", adonis.Request(mux)))
}
```

```rust [Rust]
// lanes/rust/src/main.rs
use std::sync::Arc;

use axum::{extract::State, http::{HeaderMap, StatusCode}, routing::get, Router};
use laneshift_adonis::{Adonis, Config, Driver};

async fn whoami(State(app): State<Arc<Adonis>>, headers: HeaderMap) -> (StatusCode, String) {
    match app.session(&headers).await.ok().and_then(|s| s.user_id()) {
        Some(user) => (StatusCode::OK, format!("user {user}\n")),
        None => (StatusCode::UNAUTHORIZED, "Unauthenticated.\n".into()),
    }
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let app = Adonis::new(Config::new(std::env::var("APP_KEY")?, Driver::Cookie))?;
    let router = Router::new()
        .route("/__laneshift/health", get(|| async { r#"{"ok":true,"lane":"rust"}"# }))
        .route("/api/whoami", get(whoami))
        .with_state(Arc::new(app));
    let listener = tokio::net::TcpListener::bind("127.0.0.1:7001").await?;
    Ok(axum::serve(listener, router).await?)
}
```

```php [PHP]
<?php
// lanes/php/index.php
require __DIR__.'/../../vendor/laneshift/adapters/adonis/php/Adonis.php';

if ($_SERVER['REQUEST_URI'] === '/__laneshift/health') exit('{"ok":true,"lane":"php"}');

$adonis = new Laneshift\Adonis\Adonis([getenv('APP_KEY')], 'cookie');
$user = $adonis->session($_SERVER['HTTP_COOKIE'] ?? '')?->userId();
http_response_code($user ? 200 : 401);
echo $user ? "user $user\n" : "Unauthenticated.\n";
```

:::

## 4. Run it

Start AdonisJS first.

```bash
npm run dev    # APP_URL must point at it
```

Then the lane, in another terminal with `APP_KEY` set to the app's key. From the app's folder:

```bash
export APP_KEY=$(sed -n 's/^APP_KEY=//p' .env)
```

::: code-group

```bash [Go]
cd lanes/go
go mod init lane
go mod edit -require=github.com/dply-io/laneshift/adapters/adonis/go@v0.0.0 \
  -replace=github.com/dply-io/laneshift/adapters/adonis/go=../../vendor/laneshift/adapters/adonis/go
go mod tidy
go run .
```

```toml [Rust]
# lanes/rust/Cargo.toml, then: cd lanes/rust && cargo run
[package]
name = "lane"
version = "0.1.0"
edition = "2021"

[dependencies]
laneshift-adonis = { path = "../../vendor/laneshift/adapters/adonis/rust" }
axum = "0.8"
tokio = { version = "1", features = ["macros", "rt-multi-thread"] }
```

```bash [PHP]
php -S 127.0.0.1:7003 lanes/php/index.php
```

:::

And the proxy:

```bash
vendor/laneshift/proxy/laneshift-proxy --config tmp/laneshift/config.json    # listens on 127.0.0.1:8080
```

Open `http://127.0.0.1:8080/signup`, make an account, then visit `/api/whoami`. `X-Laneshift-Lane: node` means AdonisJS answered.

## Limits

- Not available to lanes: session writes (login, logout, flash), locks, queues, API tokens, maintenance mode, flags,
  rate limits and database models. A remember-me user whose session expired is a guest to a lane.
- `dynamodb`, `file` and `memory` session stores are not supported.
- Go and Rust do not read `_csrf` from a JSON body or the query string: send the `x-csrf-token` header.
- Share the cache only through a redis-only store (no memory layer).

The full list is in [DESIGN.md](https://github.com/dply-io/laneshift/blob/main/adapters/adonis/DESIGN.md#not-supported). There are Ruby (Rails) helpers too, and the demo runs
AdonisJS with every lane: see the [adapter README](https://github.com/dply-io/laneshift/blob/main/adapters/adonis/README.md#run-the-demo). AdonisJS can also be a
[lane next to a Laravel app](https://github.com/dply-io/laneshift/blob/main/adapters/adonis/README.md#adonisjs-as-a-lane-laravel-origin).
