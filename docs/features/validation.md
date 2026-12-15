# Validation

Check input in a Rust or Go lane with the same rules you write in Laravel, and get the same error messages back. Use it when a route that accepts input moves to a lane.

::: info At a glance
- **Does:** checks input in Rust or Go with your Laravel rules and returns the same error messages.
- **Need it when:** a route that takes input, like a form post, moves to a lane.
- **Start with:** `Validator::make(input, rules)` in Rust, see [Validate a request](#validate-a-request).
:::

## Do this

::: code-group
```php [PHP]
$data = $request->validate([
    'email' => 'required|email|unique:users,email',
    'items.*.qty' => 'required|integer|min:1',
]);
```
```rust [Rust]
use axum::{http::StatusCode, response::{IntoResponse, Response}, Json};
use laneshift::{Laneshift, Validator};
use serde_json::Value;

async fn store(ls: &Laneshift, input: Value) -> Response {
    let rules = [("email", "required|email|unique:users,email"), ("items.*.qty", "required|integer|min:1")];
    match Validator::make(input, rules).with_db(ls).validate().await {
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

## Check it works

Send a request with a bad email to the lane route. You get status `422` with `message` and `errors`, as Laravel would send.

::: warning Common mistakes
- **A misspelled rule panics** — a rule name the lane does not know panics in both lanes, at build in Rust. [Validation rules](#rules)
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
use axum::{http::StatusCode, response::{IntoResponse, Response}, Json};
use laneshift::{Laneshift, Validator};
use serde_json::Value;

async fn store(ls: Laneshift, Json(input): Json<Value>) -> Response {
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
