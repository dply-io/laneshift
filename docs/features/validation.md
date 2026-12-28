# Validation

Check input in a Rust or Go lane with the same rules you write in Laravel, and get the same error messages back. Use it when a route that accepts input moves to a lane.

::: info At a glance
- **Does:** checks input in Rust or Go with your Laravel rules and returns the same error messages.
- **Need it when:** a route that takes input, like a form post, moves to a lane.
- **Start with:** `Validator::make(input, rules)` in Rust, see [Validate a request](#validate-a-request).
:::

## Set it up in 5 minutes

1. Preview: `php artisan laneshift:add validation --dry-run` prints the lane file it would write and every edit.
2. Apply it: `php artisan laneshift:add validation`. It adds the route `/lane-demo/validation/*`, writes `lanes/<lane>/feature_validation.go` or `lanes/<lane>/src/feature_validation.rs` (rules `name: required|string|min:3`, `email: required|email`), registers it at the lane's `// laneshift:features` marker and adds the `laneshift` module or crate (see [`laneshift:add`](/features/add#lane-code)). Edit the rules in the file. Pass `--route=` for your real path.
3. Check it: `curl -s -X POST -H 'Content-Type: application/json' -d '{"name":"ab"}' http://127.0.0.1:8080/lane-demo/validation/x`. A generated Go lane and a generated Rust lane both answered `422` with `{"message":...,"errors":{...}}` (name too short, email missing). The `message` quotes a different first error: Go said `"The email field is required. (and 1 more error)"`, Rust `"The name field must be at least 3 characters. (and 1 more error)"`. And `{"name":"Ada","email":"ada@example.com"}` answered `200` with `"valid":true`. [Check it works](#check-it-works) has the full command.
4. Undo: delete the lane file, the registration line and the route line the command printed.

## Do this

::: code-group
```php [PHP]
$data = $request->validate([
    'email' => 'required|email|unique:users,email',
    'items.*.qty' => 'required|integer|min:1',
]);
```
```rust [Rust]
use axum::{extract::State, http::StatusCode, response::{IntoResponse, Response}, Json};
use laneshift::{Laneshift, Validator};
use serde_json::Value;

async fn store(State(ls): State<Laneshift>, Json(input): Json<Value>) -> Response {
    let rules = [("email", "required|email|unique:users,email"), ("items.*.qty", "required|integer|min:1")];
    match Validator::make(input, rules).with_db(&ls).validate().await {
        Ok(validated) => Json(validated.0).into_response(), // only keys that have rules
        // {"message": "The email field is required. (and 1 more error)", "errors": {"email": [...]}}
        Err(e) => (StatusCode::UNPROCESSABLE_ENTITY, Json(e.to_json())).into_response(),
    }
}
```
```go [Go]
v := laneshift.ValidatorMake(input, map[string]string{
    "email":       "required|email|unique:users,email",
    "items.*.qty": "required|integer|min:1",
})
v.DB = &laneshift.SQLPresence{DB: db}
validated, errs := v.Validate()
if errs != nil {
    errs.Write(w) // 422 {"message","errors"}
    return
}
```
:::

## Run it

Validation needs no session or cache, only a lane that links the library (the starter lanes from `laneshift:install` do not). Nothing else is required, except `DATABASE_URL` for `exists` and `unique`.

1. Add the library: Rust `laneshift = { version = "0.6", features = ["axum"] }` plus `axum`, `tokio` and `serde_json` ([Rust API](/reference/rust)); Go `go get github.com/dply-io/laneshift/go` and your SQL driver ([Go API](/reference/go)).
2. Send the route to the lane in `config/laneshift.php`, then export: `php artisan laneshift:export-config`.

```php
'routes' => [
    ['path' => '/rust/validate', 'lane' => 'rust', 'methods' => ['POST']],
    ['path' => '/go/validate', 'lane' => 'go', 'methods' => ['POST']],
],
```

3. Write the lane. These are whole programs: run each from `lanes/<name>` inside the Laravel app folder.

::: code-group
```rust [Rust]
use axum::{extract::State, http::StatusCode, response::{IntoResponse, Response}, routing::post, Json, Router};
use laneshift::{axum_support::health_router, Config, Laneshift, Validator};
use serde_json::Value;

async fn store(State(ls): State<Laneshift>, Json(input): Json<Value>) -> Response {
    let rules = [("email", "required|email|unique:users,email"), ("items.*.qty", "required|integer|min:1")];
    match Validator::make(input, rules).with_db(&ls).validate().await {
        Ok(validated) => Json(validated.0).into_response(),
        Err(e) => (StatusCode::UNPROCESSABLE_ENTITY, Json(e.to_json())).into_response(),
    }
}

#[tokio::main]
async fn main() {
    let cfg = Config::load_from_root("../..").unwrap(); // the Laravel app folder: reads storage/laneshift/config.json
    let ls = Laneshift::connect(cfg).await.unwrap(); // Redis and the database, when the environment names them
    let app = Router::new().route("/rust/validate", post(store)).merge(health_router()).with_state(ls);
    let port = std::env::var("PORT").unwrap_or("7001".into());
    axum::serve(tokio::net::TcpListener::bind(format!("127.0.0.1:{port}")).await.unwrap(), app).await.unwrap();
}
```
```go [Go]
package main

import (
	"database/sql"
	"log"
	"net/http"
	"os"

	laneshift "github.com/dply-io/laneshift/go"
	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "../../database/database.sqlite") // your SQL driver and DSN
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	laneshift.MountHealth(mux, "go")
	mux.HandleFunc("POST /go/validate", func(w http.ResponseWriter, r *http.Request) {
		data, ok := laneshift.ValidateRequest(w, r, map[string]string{
			"email":       "required|email|unique:users,email",
			"items.*.qty": "required|integer|min:1",
		}, &laneshift.SQLPresence{DB: db})
		if !ok {
			return // ValidateRequest already answered 422
		}
		laneshift.WriteJSON(w, 200, data)
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux))
}
```
:::

4. Start everything with `php artisan laneshift:dev`. It gives each lane its `PORT` and passes on the environment Laravel loaded from `.env`, so `APP_KEY` and `DATABASE_URL` reach the lane. To start the lane by hand, load `.env` first: `set -a; . ../../.env; set +a; PORT=7001 cargo run`. For a SQLite file, `DATABASE_URL=sqlite:///abs/path/database.sqlite`.

## Check it works

Send a bad email and a quantity of 0 through the proxy (the same call works on `/go/validate`; `X-Laneshift-Lane` says who answered):

```bash
curl -s -w '\n%{http_code}\n' -X POST http://127.0.0.1:8080/rust/validate \
  -H 'Content-Type: application/json' -H 'Accept: application/json' \
  -d '{"email":"nope","items":[{"qty":0}]}'
```

```text
{"message":"The email field must be a valid email address. (and 1 more error)","errors":{"email":["The email field must be a valid email address."],"items.0.qty":["The items.0.qty field must be at least 1."]}}
422
```

Rust and Go print the same body, which is what `$request->validate()` sends to a JSON client. A good request answers `200` with only the keys that have rules:

```text
{"email":"new@example.com","items":[{"qty":2}]}
200
```

An email already in `users` answers `422` with `The email has already been taken.`

::: warning Common mistakes
- **The lane panics at start with `APP_KEY must be 16 or 32 bytes, got 0`** — it was started without Laravel's environment. Use `laneshift:dev`, or load `.env` first (step 4).
- **`502 laneshift: lane rust unavailable`** — nothing listens on the lane's port. Look at the lane's log; `php artisan laneshift:doctor` names the lane.
- **`unique` or `exists` fails with no database** — Rust answers the rule's own error (`The email has already been taken.`), Go answers `500 {"message":"Server Error"}`. Set `DATABASE_URL` (Rust) or `DB` (Go). [Config](#config)
- **A misspelled rule panics** — `laneshift: validation rule "requird" is not supported`. Rust panics when the validator is built. Go panics when a request first reaches that rule, so a typo can hide until a field is sent. [Validation rules](#rules)
- **An empty string fails a rule** — empty strings are not `null` here. Normalise the JSON like Laravel's middleware does. [Gotchas](#gotchas)
:::

## Try it

Type some input and rules and see the messages and the 422 body.

<TryIt>

<ValidationPlayground/>

</TryIt>

:::: details How it matches Laravel

A lane can validate JSON input with Laravel's own rule strings and answer with Laravel's English messages and its 422 body. You write `required|email|unique:users,email` once and get the same errors, in the same order, that `$request->validate()` would give. The rules are checked against real `Illuminate\Validation\Validator` in the tests.

### Validate a request

Give `Validator` the input and a `field => "rule|rule:arg"` list. On success you get only the keys that have rules; on failure you get the 422 body.

### Validate an HTTP request in one step

Decode the body, validate it and answer with the 422 on failure. Go has `ValidateRequest` for this (it reads a JSON or form body). In Rust, let axum decode the JSON and send `to_json()` yourself.

::: code-group
```rust [Rust]
use axum::{extract::State, http::StatusCode, response::{IntoResponse, Response}, Json};
use laneshift::{Laneshift, Validator};
use serde_json::Value;

async fn store(State(ls): State<Laneshift>, Json(input): Json<Value>) -> Response {
    let rules = [("email", "required|email|unique:users,email")];
    match Validator::make(input, rules).with_db(&ls).validate().await {
        Ok(validated) => Json(validated.0).into_response(),
        Err(e) => (StatusCode::UNPROCESSABLE_ENTITY, Json(e.to_json())).into_response(),
    }
}
```
```go [Go]
data, ok := laneshift.ValidateRequest(w, r, rules, &laneshift.SQLPresence{DB: db})
if !ok {
    return
}
```
:::

### Keep the error order

Rust rules are an ordered iterable of `(field, rules)` pairs, so pass an array or `Vec` and errors come back in that order. A Go `map` has no order, so `ValidatorMake` visits fields alphabetically. Use `ValidatorMakeOrdered` when the order of the error keys matters.

::: code-group
```rust [Rust]
use laneshift::Validator;
use serde_json::json;

let v = Validator::make(json!({}), [
    ("slug", "required|alpha_dash|unique:products,slug"),
    ("items.*.qty", "integer|min:1"),
]);
```
```go [Go]
v := laneshift.ValidatorMakeOrdered(input, []laneshift.FieldRule{
    {Field: "slug", Rules: "required|alpha_dash|unique:products,slug"},
    {Field: "items.*.qty", Rules: "integer|min:1"},
})
```
:::

### Rules

The union of both lanes:

`required` `nullable` `sometimes` `bail` `string` `integer` `numeric` `boolean` `array` `email` `url` `uuid` `alpha` `alpha_num` `alpha_dash` `date` `min` `max` `size` `between` `in` `not_in` `regex` `not_regex` `confirmed` `same` `different` `accepted` `declined` `present` `filled` `digits` `digits_between` `exists` `unique`, plus dot and wildcard fields (`items.*.qty`).

A rule a lane does not know is a programming error, as in Laravel: Go panics and Rust `Validator::make` panics too when it builds the validator. `Validator::try_make` returns the error as a `String` instead.

`exists:table,column` and `unique:table,column[,ignore_id[,id_column]]` run through the lane's own database connection. The table and column come from the rule string you wrote, never from request input, and values are bound as parameters.

### Config

| Option | Where | Default | Meaning |
|---|---|---|---|
| `with_db(&ls)` | Rust `Validator` | none | Uses the lane's `DATABASE_URL` pool for `exists`/`unique`. Without it those rules fail (a normal 422 error). |
| `DB` | Go `Validator` field | `nil` | A `PresenceVerifier`; `&SQLPresence{DB: db}` is the `database/sql` one. Without it `exists`/`unique` fail and `errs.Write` answers 500. |
| `Placeholder` | Go `SQLPresence` | `?` | Renders the n-th bind marker, for example `func(n int) string { return fmt.Sprintf("$%d", n) }` on Postgres. |
| `Messages` | Go `Validator` field | Laravel English | Overrides texts: `"rule"` or `"field.rule"` to a message with `:attribute`. |
| `Attributes` | Go `Validator` field | field name, `_` as space | Display names for fields. |

### Gotchas

- Messages use `:attribute` = the field name with `_` turned into a space (camelCase is snake-cased first), and the size rules pick the numeric, string or array wording from the other rules on the field.
- Empty strings are not `null` here. Laravel's `ConvertEmptyStringsToNull` and `TrimStrings` middleware do that to a request before validation; if your lane should match, normalise the JSON the same way (the demo does).
- Errors list explicit fields first, wildcard-expanded fields after, like Laravel. A failed `required` or `accepted` stops that field's remaining rules, and so does a failure after `bail`.
- `validated()` drops array keys that have no rules (Laravel's `excludeUnvalidatedArrayKeys`, the default in new apps).
- Literal dotted keys are not special: `a.b` always means the nested path, as in Laravel.
- Rust `date` understands the ISO-like formats forms send, not everything `strtotime` does. Rust `regex` uses the `regex` crate (no look-around or backreferences). `email` is the RFC 5322 shape without DNS or spoof checks.
- `exists` with an array counts distinct matching values, as Laravel does, so duplicate rows never cover a value that matches nothing. The default column is the rule's own key (last non-`*` segment), never a request-supplied key.
- No helpers wrapper exists yet for validation: use `Validator` directly in both lanes.

### Go deeper

- Details: the validation section of [ARCHITECTURE.md](https://github.com/dply-io/laneshift/blob/main/ARCHITECTURE.md).
- Demo: <a href="/demo/validation" target="_self">/demo/validation</a> sends the same data to PHP, Rust and Go and compares.
- [Rust API](/reference/rust) and [Go API](/reference/go).

::::
