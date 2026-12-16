# Sanctum token auth

Your API clients keep their Sanctum tokens when you move a route to Rust or Go.

::: info At a glance
- **Does:** lets a Rust or Go lane accept the Sanctum tokens your API clients already hold.
- **Need it when:** an API route with token login moves to a lane.
- **Start with:** add the route to `'routes'`, then `php artisan laneshift:export-config`.
:::

## Do this

First: [Before you start](/quick-start#before-you-start).

::: code-group
```php [PHP]
// config/laneshift.php: add to 'routes' ('rust' or 'go'), then run `php artisan laneshift:export-config`
// ['path' => '/export/*', 'lane' => 'rust'],

// Mint and guard tokens as usual. Nothing laneshift-specific.
$plain = $request->user()->createToken('cli', ['export'])->plainTextToken;   // "7|Zk3..."

Route::middleware(['auth:sanctum', 'abilities:export'])->get('/export/orders', ExportOrders::class);
```
```rust [Rust]
use axum::{extract::State, http::{HeaderMap, Method, StatusCode}, response::IntoResponse, Json};
use laneshift::{Auth, Laneshift};
use serde_json::json;

async fn export(State(ls): State<Laneshift>, method: Method, headers: HeaderMap) -> impl IntoResponse {
    match ls.authenticate(&method, &headers).await {
        Ok(Auth::Guest) => (StatusCode::UNAUTHORIZED, Json(json!({ "message": "Unauthenticated." }))),
        Ok(auth) if !auth.can("export") => (StatusCode::FORBIDDEN, Json(json!({ "message": "Invalid ability provided." }))),
        Ok(auth) => (StatusCode::OK, Json(json!({ "user_id": auth.user_id() }))),
        Err(e) => (StatusCode::INTERNAL_SERVER_ERROR, Json(json!({ "message": e.to_string() }))),
    }
}
```
```go [Go]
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
:::

If you set `sanctum.expiration`, set it in the lane too. It is not exported for you.

## Check it works

Mint a token with the `export` ability, then call the route through the proxy:

```bash
curl -i -H "Authorization: Bearer 7|Zk3..." http://127.0.0.1:8080/export/orders
```

You get `200`, and `X-Laneshift-Lane` names your lane. Without the header you get `401`. A token without `export` gets `403`.

::: warning Common mistakes
- **`401` with a valid token** — `tokenable_type` differs from the configured model (check `Relation::morphMap()`), or the token expired. [Limits](/reference/limits#sanctum-token-auth)
- **Expiry is judged wrong** — lanes read timestamps in `app.timezone` from the export. Re-run `laneshift:export-config` after changing it. [Limits](/reference/limits#sanctum-token-auth)
:::

## Try it

Take a Sanctum token apart and check its abilities and expiry.

<TryIt>

<SanctumTokenLab/>

</TryIt>

:::: details How it matches Laravel

Lanes accept `Authorization: Bearer <id>|<secret>` and check it against Laravel's `personal_access_tokens` table, the way `Laravel\Sanctum\PersonalAccessToken::findToken()` does. A token minted by PHP works in a lane and the reverse.

| Step | Rule |
|---|---|
| Parse | The last case-insensitive `Bearer ` in the header, cut at `,`. |
| Look up | `id\|secret`: row `id`, then `hash_equals(token, sha256(secret))`. A bare token without `\|` is looked up by `sha256(token)`. |
| Reject | `expires_at` in the past, `created_at` older than `sanctum.expiration` minutes, non-numeric id, empty secret. |
| Provider check | A token yields a user only when `tokenable_type` equals the configured user model (default `App\Models\User`) and that row exists and is not soft-deleted. |
| On success | `last_used_at` is written (Rust: unless `track_last_used_at` is `false`). |
| Abilities | The JSON array in `abilities`; `*` means all. |

### Configuration

::: code-group
```json [Rust: config.json]
{ "sanctum": { "expiration": 1440, "track_last_used_at": true, "table": "personal_access_tokens",
               "user_model": "App\\Models\\User", "users_table": "users" } }
```
```go [Go: struct fields]
s := laneshift.NewSanctum(db)             // defaults: table personal_access_tokens, TrackLastUsed true
s.Expiration = 24 * time.Hour             // sanctum.expiration
s.TokenableType = `App\Models\User`       // provider model (the default)
s.UsersTable = "users"                    // its table (the default)
s.Location = time.UTC                     // app.timezone; the helpers take it from the export
s.Placeholder = laneshift.PgPlaceholder   // PostgreSQL ($1, $2, ...)
```
:::

The exporter does not write a `sanctum` section yet, so the Rust crate takes it from whatever you put in `config.json` and otherwise uses the defaults above. `expiration` is in minutes, `null` means never. `laneshift:export-config` (and `laneshift:dev`) rewrite `config.json`, and `laneshift:doctor` flags a hand-edited one, so it is safer to set it in code: `cfg.sanctum.expiration = Some(1440);` before `Laneshift::connect(cfg)`.

### Minting from a lane

Rust and Go can issue tokens. The plain text is `<id>|<40 random characters + crc32b hex>`, stored as sha256, so `auth:sanctum` in Laravel accepts it. Revoking deletes the row.

::: code-group
```rust [Rust]
let (plain, token) = ls.create_token(r"App\Models\User", 42, "from-rust", Some(&["export"]), None).await?;
// plain is shown to the user once; token.id is the row id.
ls.revoke_token(token.id).await?;                         // delete one token
ls.revoke_all_tokens(r"App\Models\User", 42).await?;      // delete all of one user's tokens
```
```go [Go]
plain, token, err := s.CreateToken(ctx, `App\Models\User`, "42", "from-go", []string{"export"}, nil)
// plain is shown to the user once; token.ID is the row id.
err = s.Revoke(ctx, token.ID)                             // delete one token
```
:::

The owner id is an integer, UUID or ULID: Rust takes anything that implements `Display`, Go a string.

Pass `None` (Go: `nil`) for abilities to get `["*"]`, and an expiry time as the last argument for `expires_at`. In Rust, `sanctum.token_prefix` in `config.json` is put in front of the token like `config('sanctum.token_prefix')`. Go has no delete-all call yet; run `DELETE` on the table yourself.

### Sessions and tokens together

- **Rust**: `authenticate()` loads the session cookie first, then the bearer token, like Sanctum's guard order. `Auth::Session` can do everything; `Auth::Token` only its abilities. On anything but `GET`, `HEAD` and `OPTIONS` the session counts only with a matching `X-CSRF-TOKEN` or `X-XSRF-TOKEN` header (a `_token` form field is not read). As on Laravel's `api` group, the cookie counts only when `Origin`/`Referer` is on the exported `session.sanctum_stateful` list (`config('sanctum.stateful')`; empty without `statefulApi()`); otherwise the bearer token decides. A config without the list, such as a hand-written one, skips this check. A token whose model is not `sanctum.user_model` is `Auth::Guest`.
- **Go**: the session fallback is **off** until you set `s.Sessions` (a `*SessionManager`) and `s.StatefulDomains` (Sanctum's `stateful` list). Then a logged-in session counts only when `Origin`/`Referer` matches a stateful domain (and the exported `session.sanctum_stateful` list, when there is one), and unsafe methods also need a valid CSRF token.

::: warning Gotchas
- `tokenable_type` is compared as a string. If your app uses `Relation::morphMap()`, set the alias (for example `user`) as the provider model, not the class name.
- Timestamps are read in `app.timezone`. Rust and the Go helpers take it from the export; with a raw `NewSanctum`, set `Location`.
- Tokens for other models never count as a user in Rust (`user_id` stays `None`), so ids of different models cannot be confused.
- Every authenticated request writes `last_used_at`. Turn it off if the extra `UPDATE` per request matters.
:::

Related: [Sessions, auth, CSRF](/features/sessions), [Rust API](/reference/rust), [Go API](/reference/go).

::::
