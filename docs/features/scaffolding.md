# Lane scaffolding

Get a starter Rust and Go server inside your app with one command.

## Do this

::: code-group
```bash [PHP]
# in your terminal
php artisan laneshift:install
```
```bash [Rust]
cd lanes/rust && cargo run
```
```bash [Go]
cd lanes/go && go run .
```
:::

## Check it works

```bash
curl http://127.0.0.1:7001/   # Hello from Rust! path=/
curl http://127.0.0.1:7002/   # Hello from Go! path=/
```

:::: details How it matches Laravel

`php artisan laneshift:install` creates a runnable starting point for each lane.

```bash
php artisan laneshift:install            # config + both lanes
```

It produces:

```
config/laneshift.php
lanes/rust/   Cargo.toml, src/main.rs      (std-only hello-world server on $PORT, default 7001)
lanes/go/     go.mod, main.go              (net/http hello-world server on $PORT, default 7002)
storage/laneshift/                         (empty; run laneshift:export-config to fill it)
```

These are deliberately dependency-free. Add a route, then move to the helper libraries when the handler needs shared state. To start a lane that already has a health route, maintenance mode, a feature flag and your models, use [`laneshift:make:lane`](/features/make-lane) instead.

### Next step: share the user's session

Once a handler needs the Laravel session, depend on the `laneshift` crate (with `axum`) or the Go module.

::: code-group
```rust [Rust]
use axum::{extract::State, http::HeaderMap, Json};
use laneshift::{Laneshift, Session};
use serde_json::json;

// handler: read the Laravel session, respond as JSON
async fn whoami(State(ls): State<Laneshift>, headers: HeaderMap) -> Json<serde_json::Value> {
    let user_id = Session::load(&ls, &headers).await.ok().and_then(|s| s.user_id);
    Json(json!({ "user_id": user_id }))
}
```
```go [Go]
import (
	"encoding/json"
	"net/http"

	laneshift "github.com/dply-io/laneshift/go"
)

// once, in main: sessions, _ := laneshift.NewSessionManager(cfg, rdb, nil); handler := sessions.Middleware(mux)
func whoami(w http.ResponseWriter, r *http.Request) {
	s := laneshift.FromContext(r.Context())
	if s == nil || !s.Authenticated() {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"user_id": s.UserID})
}
```
```php [PHP]
// nothing to write: PHP keeps serving unclaimed routes.
// Declare the route in config/laneshift.php, then re-export.
```
:::

::::
