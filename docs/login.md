# Login

Your users log in to your app as before, and your lane knows who they are.

Do the [Quick start](/quick-start) first. Then send a path to the lane.

<div data-for-app="laravel">

```php
// config/laneshift.php, in 'routes'
['path' => '/whoami', 'lane' => 'rust'],   // or 'go'
```

Lanes need the same `APP_KEY` and Redis as your app: [set that up once](/frameworks/laravel#share-your-app-s-state).

</div>

<div data-for-app="rails">

The path here is `/api/whoami`. Change the route to `c.route "/api/*", :your_lane` in `config/initializers/laneshift.rb`, then run `bin/rails laneshift:export`. These examples use Rails 8 authentication (`bin/rails generate authentication`). For Devise, see the [adapter README](https://github.com/dply-io/laneshift/blob/main/adapters/rails/README.md).

</div>

<div data-for-app="adonis">

The path here is `/api/whoami`. Change the route to `{ path: '/api/*', lane: 'your lane' }` in `config/laneshift.ts`, then run `node ace laneshift:export-config`. These examples use `SESSION_DRIVER=cookie`. For Redis and database sessions see the [adapter README](https://github.com/dply-io/laneshift/blob/main/adapters/adonis/README.md#lanes-next-to-adonisjs).

</div>

## Read the user

<div data-for-app="laravel">

<div data-for-lane="rust">

```rust
// lanes/rust/src/main.rs
use axum::{extract::State, http::HeaderMap, routing::get, Router};
use laneshift::{Config, Laneshift, Session};

async fn whoami(State(ls): State<Laneshift>, headers: HeaderMap) -> String {
    let session = Session::load(&ls, &headers).await.expect("session");
    format!("rust sees user {:?}\n", session.user_id) // None for a guest
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let ls = Laneshift::connect(Config::load("../../storage/laneshift/config.json")?).await?;
    let app = Router::new()
        .route("/__laneshift/health", get(|| async { r#"{"ok":true,"lane":"rust"}"# }))
        .route("/whoami", get(whoami))
        .with_state(ls);
    let port = std::env::var("PORT").unwrap_or_else(|_| "7001".into());
    let listener = tokio::net::TcpListener::bind(format!("127.0.0.1:{port}")).await?;
    Ok(axum::serve(listener, app).await?)
}
```

```bash
cd lanes/rust && cargo run
```

</div>

<div data-for-lane="go">

```go
// lanes/go/main.go
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	laneshift "github.com/dply-io/laneshift/go"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	cfg, err := laneshift.LoadConfig("../../storage/laneshift/config.json")
	must(err)
	rdb, err := cfg.NewRedis()
	must(err)
	sessions, err := laneshift.NewSessionManager(cfg, rdb, nil) // nil: sessions are in Redis
	must(err)

	mux := http.NewServeMux()
	mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"lane":"go"}`)
	})
	mux.HandleFunc("GET /whoami", func(w http.ResponseWriter, r *http.Request) {
		if s := laneshift.FromContext(r.Context()); s != nil && s.Authenticated() {
			fmt.Fprintln(w, "go sees user", s.UserID)
			return
		}
		fmt.Fprintln(w, "go sees a guest")
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "7002"
	}
	must(http.ListenAndServe("127.0.0.1:"+port, sessions.Middleware(mux)))
}
```

</div>

</div>

<div data-for-app="rails">

<div data-for-lane="rust">

```toml
# lanes/rust/Cargo.toml
[package]
name = "lane"
version = "0.1.0"
edition = "2021"

[dependencies]
laneshift-rails = { path = "../../vendor/laneshift/adapters/rails/rust" }
axum = "0.8"
tokio = { version = "1", features = ["macros", "rt-multi-thread"] }
```

```rust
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

Then put your query where it says `your query here` (change `_session_id` to `session_id`):

```rust
// first: cargo add sqlx --no-default-features --features sqlite,runtime-tokio
// replaces the `let user = ...` lines
let user = rails.rails_user(&headers, |session_id| async move {
    let db = sqlx::SqlitePool::connect("sqlite://../../storage/development.sqlite3").await?;
    let row = sqlx::query("SELECT user_id FROM sessions WHERE id = ?")
        .bind(session_id).fetch_optional(&db).await?;
    Ok::<_, sqlx::Error>(row.map(|r| Value::from(sqlx::Row::get::<i64, _>(&r, 0))))
});
```

</div>

<div data-for-lane="go">

```go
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

```bash
cd lanes/go
go mod edit -require=github.com/dply-io/laneshift/adapters/rails/go@v0.0.0 \
  -replace=github.com/dply-io/laneshift/adapters/rails/go=../../vendor/laneshift/adapters/rails/go
go mod tidy
go run .
```

Fill in `userOfSession`:

```go
// replaces userOfSession. Add imports "database/sql", "errors", _ "modernc.org/sqlite", then go mod tidy
func userOfSession(ctx context.Context, sessionID int64) (any, bool, error) {
	db, err := sql.Open("sqlite", "../../storage/development.sqlite3")
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	var id int64
	err = db.QueryRowContext(ctx, "SELECT user_id FROM sessions WHERE id = ?", sessionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return id, err == nil, err
}
```

</div>

<div data-for-lane="php">

```php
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

Put your query where it says `your query here`:

```php
// replaces the `$user = ...` line
$db = new PDO('sqlite:'.__DIR__.'/../../storage/development.sqlite3');
$user = $rails->railsUserId($_SERVER['HTTP_COOKIE'] ?? '', function ($sessionId) use ($db) {
    $q = $db->prepare('SELECT user_id FROM sessions WHERE id = ?');
    $q->execute([$sessionId]);
    return $q->fetchColumn() ?: null;
});
```

</div>

<div data-for-lane="node">

```js
// lanes/node/server.mjs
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

```bash
cd lanes/node
npm init -y
npm install ../../vendor/laneshift/adapters/rails/node
node server.mjs
```

Put your query where it says `your query here`.

</div>

</div>

<div data-for-app="adonis">

Start the lane with the app's key, from the app's folder:

```bash
export APP_KEY=$(sed -n 's/^APP_KEY=//p' .env)
```

<div data-for-lane="rust">

```toml
# lanes/rust/Cargo.toml
[package]
name = "lane"
version = "0.1.0"
edition = "2021"

[dependencies]
laneshift-adonis = { path = "../../vendor/laneshift/adapters/adonis/rust" }
axum = "0.8"
tokio = { version = "1", features = ["macros", "rt-multi-thread"] }
```

```rust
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

```bash
cd lanes/rust && cargo run
```

</div>

<div data-for-lane="go">

```go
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

```bash
cd lanes/go
go mod edit -require=github.com/dply-io/laneshift/adapters/adonis/go@v0.0.0 \
  -replace=github.com/dply-io/laneshift/adapters/adonis/go=../../vendor/laneshift/adapters/adonis/go
go mod tidy
go run .
```

</div>

<div data-for-lane="php">

```php
<?php
// lanes/php/index.php
require __DIR__.'/../../vendor/laneshift/adapters/adonis/php/Adonis.php';

if ($_SERVER['REQUEST_URI'] === '/__laneshift/health') exit('{"ok":true,"lane":"php"}');

$adonis = new Laneshift\Adonis\Adonis([getenv('APP_KEY')], 'cookie');
$user = $adonis->session($_SERVER['HTTP_COOKIE'] ?? '')?->userId();
http_response_code($user ? 200 : 401);
echo $user ? "user $user\n" : "Unauthenticated.\n";
```

```bash
php -S 127.0.0.1:7003 lanes/php/index.php
```

</div>

</div>

## Check it

<div data-for-app="laravel">

Start `php artisan laneshift:dev` again. Open `http://127.0.0.1:8080/whoami`: a guest. Log in to your app and open it again: your user id.

</div>

<div data-for-app="rails">

Open `http://127.0.0.1:8080/session/new`, sign in, then open `/api/whoami`: your user id. Signed out you get `401`.

</div>

<div data-for-app="adonis">

Open `http://127.0.0.1:8080/signup`, make an account, then open `/api/whoami`: your user id. Signed out you get `401`.

</div>

## Writes need a CSRF check

A logged-in session is not a CSRF check. Verify the token on every POST, PUT, PATCH and DELETE.

<div data-for-app="laravel">

<div data-for-lane="rust">

```rust
use axum::{extract::State, http::{HeaderMap, StatusCode}, response::{IntoResponse, Response}, Json};
use laneshift::{verify_csrf, Laneshift, Session};
use serde_json::json;

async fn update(State(ls): State<Laneshift>, headers: HeaderMap) -> Response {
    let session = match Session::load(&ls, &headers).await {   // id, user_id: Option<i64>, csrf_token, get(key)
        Ok(s) => s,
        Err(e) => return (StatusCode::INTERNAL_SERVER_ERROR, e.to_string()).into_response(),
    };
    // second argument: the `_token` form field, when the body carries one
    if !verify_csrf(&ls, &headers, None, &session) {
        return StatusCode::from_u16(419).unwrap().into_response();
    }
    Json(json!({ "user_id": session.user_id })).into_response()   // None for a guest
}
```

</div>

<div data-for-lane="go">

```go
import (
	"net/http"

	laneshift "github.com/dply-io/laneshift/go"
)

// sessions, _ := laneshift.NewSessionManager(cfg, rdb, nil)   // once, in main
// http.ListenAndServe(addr, sessions.Middleware(mux))          // loads the session into the context
func update(sessions *laneshift.SessionManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := laneshift.FromContext(r.Context()) // nil for a guest; ID, UserID, CSRFToken, Get(key)
		if s == nil || !sessions.VerifyCSRF(r, s) {
			http.Error(w, "CSRF token mismatch", 419)
			return
		}
		w.Write([]byte("user " + s.UserID))
	}
}
```

</div>

Send the `X-XSRF-TOKEN` header from the browser. Without it you get `419`.

</div>

<div data-for-app="rails">

<div data-for-lane="rust">

Call `verify_csrf` from the adapter. See [the formats](https://github.com/dply-io/laneshift/blob/main/adapters/rails/DESIGN.md#_4-csrf).

</div>

<div data-for-lane="go">

Call `VerifyCSRF` from the adapter. See [the formats](https://github.com/dply-io/laneshift/blob/main/adapters/rails/DESIGN.md#_4-csrf).

</div>

<div data-for-lane="php">

Call `validCsrf` from the adapter. See [the formats](https://github.com/dply-io/laneshift/blob/main/adapters/rails/DESIGN.md#_4-csrf).

</div>

<div data-for-lane="node">

Call `verifyCsrf` from the adapter. See [the formats](https://github.com/dply-io/laneshift/blob/main/adapters/rails/DESIGN.md#_4-csrf).

</div>

</div>

<div data-for-app="adonis">

<div data-for-lane="rust">

`app.verify_csrf(&method, &headers, csrf_field, Some(&session))`

</div>

<div data-for-lane="go">

`app.VerifyCSRF(r, s)`

</div>

<div data-for-lane="php">

`$adonis->verifyCsrf($method, $session, $csrfField, $csrfHeader, $xsrfHeader)`

</div>

</div>

## Login and logout stay in your app

Lanes read sessions. They never log anyone in or out, and never change a password. The proxy keeps login, logout, sign-up and password paths on your app, whatever the route map says, and answers them with `X-Laneshift-Pinned: auth`.

<div data-for-app="laravel">

The export adds your app's own auth routes. List any other one in `pins` with `'reason' => 'auth'`.

</div>

<div data-for-app="rails">

The export adds the routes of your Rails authentication and Devise controllers.

</div>

<div data-for-app="adonis">

List any other path of your own: `pins: [{ path: '/account/enter', reason: 'auth' }]`.

</div>

<div data-for-app="laravel">

## API tokens

API clients keep their Sanctum tokens when a route moves to a lane. If you set `sanctum.expiration`, set it in the lane too.

<div data-for-lane="rust">

```rust
use axum::{extract::State, http::{HeaderMap, StatusCode}, response::IntoResponse, Json};
use laneshift::{Auth, Laneshift};
use serde_json::json;

async fn export(State(ls): State<Laneshift>, headers: HeaderMap) -> impl IntoResponse {
    match ls.authenticate(&headers).await {
        Ok(Auth::Guest) => (StatusCode::UNAUTHORIZED, Json(json!({ "message": "Unauthenticated." }))),
        Ok(auth) if !auth.can("export") => (StatusCode::FORBIDDEN, Json(json!({ "message": "Invalid ability provided." }))),
        Ok(auth) => (StatusCode::OK, Json(json!({ "user_id": auth.user_id() }))),
        Err(e) => (StatusCode::INTERNAL_SERVER_ERROR, Json(json!({ "message": e.to_string() }))),
    }
}
```

</div>

<div data-for-lane="go">

```go
import (
	"database/sql"
	"fmt"
	"net/http"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

func exportRoutes(mux *http.ServeMux, db *sql.DB) {
	s := laneshift.NewSanctum(db)
	s.TokenableType = `App\Models\User`
	s.Expiration = 24 * time.Hour // config('sanctum.expiration') = 1440 minutes; zero means tokens never age out

	// 401 {"message":"Unauthenticated."} without a token, 403 {"message":"Invalid ability provided."} without "export".
	mux.Handle("GET /export/orders", s.Middleware("export")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := laneshift.TokenFromContext(r.Context())
		fmt.Fprintf(w, "token %d (%s) for %s %s\n", t.ID, t.Name, t.TokenableType, t.TokenableID)
	})))
}
```

</div>

**Check:** call the route with `Authorization: Bearer <token>`. You get `200`; without the header `401`; without the ability `403`.

</div>
