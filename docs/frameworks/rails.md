# Rails

Keep Rails and move single routes to Rust, Go, PHP or Node behind `laneshift-proxy`. Lanes see the same signed-in user,
check Rails' own CSRF tokens and share `Rails.cache`. Rails stays in charge of login: lanes read sessions and never write them.

Needs Rails 8.1, Ruby 3.2+, Go (to build the proxy) and the toolchain of each lane you run. Nothing is published to
RubyGems, crates.io, Packagist or npm yet, so you install from a checkout.

## Run everything

Five steps, from an empty folder to everything running. After that: [send work between them](/send-work#rails-app).

## 0. New app

Skip this if you have an app.

```bash
gem install rails -v '~> 8.1'
rails new blog
cd blog
bin/rails generate authentication
bin/rails db:migrate
bin/rails runner 'User.create!(email_address: "you@example.com", password: "password")'
```

Sign-in sends you to `/`, so give the new app a root page. In `config/routes.rb`:

```ruby
root "rails/health#show"
```

## 1. Install

From your Rails app:

```bash
git clone https://github.com/dply-io/laneshift vendor/laneshift
(cd vendor/laneshift/proxy && go build -o laneshift-proxy .)
```

```ruby
# Gemfile
gem "laneshift-rails", path: "vendor/laneshift/adapters/rails"
```

```bash
bundle install
bin/rails generate laneshift:install    # config/initializers/laneshift.rb, and ignores /storage/laneshift/
```

## 2. Declare a route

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

Export again after changing routes or `secret_key_base`. The proxy reloads by itself; restart the lanes after a new key.

## 3. Write the lane

A `whoami` that answers for users signed in with Rails 8 authentication (`bin/rails generate authentication`).
It answers 401 until you fill in the query. For Devise, see the [adapter README](https://github.com/dply-io/laneshift/blob/main/adapters/rails/README.md).

::: code-group

```go [Go]
// lanes/go/main.go
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"

	rails "github.com/dply-io/laneshift/adapters/rails/go"
)

// Rails 8 authentication keeps sessions in your database: SELECT user_id FROM sessions WHERE id = ?
func userOfSession(ctx context.Context, sessionID int64) (any, bool, error) {
	return nil, false, nil // your query here
}

func main() {
	app, err := rails.Open("../../storage/laneshift/config.json")
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /__laneshift/health", rails.Health("go"))
	mux.HandleFunc("GET /api/whoami", func(w http.ResponseWriter, r *http.Request) {
		id, ok, err := app.UserID(r, rails.Auth{RailsSession: userOfSession})
		if err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
		} else if !ok {
			http.Error(w, "Unauthenticated.", http.StatusUnauthorized)
		} else {
			fmt.Fprintln(w, "user", id)
		}
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:7002", mux))
}
```

```rust [Rust]
// lanes/rust/src/main.rs
use axum::{extract::State, http::{HeaderMap, StatusCode}, routing::get, Router};
use laneshift_rails::{Rails, Value};

async fn whoami(State(rails): State<Rails>, headers: HeaderMap) -> (StatusCode, String) {
    // Rails 8 authentication keeps sessions in your database: SELECT user_id FROM sessions WHERE id = ?
    let user = rails.rails_user(&headers, |_session_id| async move {
        Ok::<Option<Value>, std::io::Error>(None) // your query here
    });
    match user.await {
        Ok(Some(id)) => (StatusCode::OK, format!("user {id}\n")),
        Ok(None) => (StatusCode::UNAUTHORIZED, "Unauthenticated.\n".into()),
        Err(e) => (StatusCode::INTERNAL_SERVER_ERROR, format!("{e}\n")),
    }
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let rails = Rails::open("../../storage/laneshift/config.json").await?;
    let app = Router::new()
        .route("/__laneshift/health", get(|| async { r#"{"ok":true,"lane":"rust"}"# }))
        .route("/api/whoami", get(whoami))
        .with_state(rails);
    let listener = tokio::net::TcpListener::bind("127.0.0.1:7001").await?;
    Ok(axum::serve(listener, app).await?)
}
```

```php [PHP]
<?php
// lanes/php/index.php
require __DIR__.'/../../vendor/laneshift/adapters/rails/php/Rails.php';

$rails = Laneshift\Rails\Rails::open(__DIR__.'/../../storage/laneshift/config.json');
if ($_SERVER['REQUEST_URI'] === '/__laneshift/health') exit('{"ok":true,"lane":"php"}');

// Rails 8 authentication keeps sessions in your database: SELECT user_id FROM sessions WHERE id = ?
$user = $rails->railsUserId($_SERVER['HTTP_COOKIE'] ?? '', fn ($sessionId) => null); // your query here
http_response_code($user ? 200 : 401);
echo $user ? "user $user\n" : "Unauthenticated.\n";
```

```js [Node]
// lanes/node/server.js
import { createServer } from 'node:http'
import { open } from 'laneshift-rails-node'

const rails = open('../../storage/laneshift/config.json')

createServer(async (req, res) => {
  if (req.url === '/__laneshift/health') return res.end('{"ok":true,"lane":"node"}')
  // Rails 8 authentication keeps sessions in your database: SELECT user_id FROM sessions WHERE id = ?
  const user = await rails.railsUserId(req.headers.cookie, async (sessionId) => null) // your query here
  res.statusCode = user ? 200 : 401
  res.end(user ? `user ${user}\n` : 'Unauthenticated.\n')
}).listen(7004, '127.0.0.1')
```

:::

## 4. Run it

Start Rails, then the lane, then the proxy, each in its own terminal from the app's root.

```bash
bin/rails server    # 127.0.0.1:3000
```

::: code-group

```bash [Go]
cd lanes/go
go mod init lane
go mod edit -require=github.com/dply-io/laneshift/adapters/rails/go@v0.0.0 \
  -replace=github.com/dply-io/laneshift/adapters/rails/go=../../vendor/laneshift/adapters/rails/go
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
laneshift-rails = { path = "../../vendor/laneshift/adapters/rails/rust" }
axum = "0.8"
tokio = { version = "1", features = ["macros", "rt-multi-thread"] }
```

```bash [PHP]
# needs ext-redis only for Rails.cache and Redis sessions
php -S 127.0.0.1:7003 lanes/php/index.php
```

```bash [Node]
cd lanes/node
npm init -y && npm pkg set type=module
npm install ../../vendor/laneshift/adapters/rails/node
node server.js
```

:::

```bash
vendor/laneshift/proxy/laneshift-proxy --config storage/laneshift/config.json    # listens on 127.0.0.1:8080
```

Open `http://127.0.0.1:8080/session/new`, sign in, then visit `/api/whoami`. The `X-Laneshift-Lane` response header says who answered.
Only the proxy should be able to reach Rails and the lanes.

## Limits

- Sessions: the cookie store, or `:cache_store` with a Redis cache. No ActiveRecord sessions.
- `Rails.cache` is shared only with `:redis_cache_store` given as a single `url:`, cache format 7.1+ and the default coder.
- Cookies must use AES-256-GCM and the JSON serializer. CSRF tokens in their own cookie are not supported.
- Rotating `secret_key_base` signs lane users out until you export again.

The full list and the wire formats are in [DESIGN.md](https://github.com/dply-io/laneshift/blob/main/adapters/rails/DESIGN.md#not-supported). The demo runs Rails with four
lanes: `vendor/laneshift/adapters/rails/demo/run.sh` ([what it needs](https://github.com/dply-io/laneshift/blob/main/adapters/rails/demo/README.md)).

The reverse also works, with less: [Rails as a lane next to a Laravel app](https://github.com/dply-io/laneshift/blob/main/adapters/rails/DESIGN.md#rails-as-a-lane-next-to-a-laravel-origin).
