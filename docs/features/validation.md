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
- **A Go-only rule passes in Rust** — `present`, `filled`, `declined` and `digits_between` are ignored there. [Validation rules](#rules)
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

### Validate an HTTP request in one step (Go)

`ValidateRequest` decodes a JSON or form body, validates it and writes the 422 for you.

```go
data, ok := laneshift.ValidateRequest(w, r, rules, &laneshift.SQLPresence{DB: db})
if !ok {
    return
}
```

### Keep the error order

A Go `map` has no order, so `ValidatorMake` visits fields alphabetically. Use `ValidatorMakeOrdered` when the order of the error keys matters.

```go
v := laneshift.ValidatorMakeOrdered(input, []laneshift.FieldRule{
    {Field: "slug", Rules: "required|alpha_dash|unique:products,slug"},
    {Field: "items.*.qty", Rules: "integer|min:1"},
})
```

In Rust, rules are an ordered iterable of `(field, rules)` pairs, so pass an array or `Vec`.

### Rules

The union of both lanes:

`required` `nullable` `sometimes` `bail` `string` `integer` `numeric` `boolean` `array` `email` `url` `uuid` `alpha` `alpha_num` `alpha_dash` `date` `min` `max` `size` `between` `in` `not_in` `regex` `not_regex` `confirmed` `same` `different` `accepted` `digits` `exists` `unique`, plus dot and wildcard fields (`items.*.qty`).

Go only: `present`, `filled`, `declined`, `digits_between`. The Rust lane does not implement them and ignores them silently (the field passes), where Laravel would apply them. A Go lane panics on a rule it does not know; Rust ignores it.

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
- Rust `exists` counts distinct matching values, slightly stricter than Laravel when a column has duplicates. The default column is the rule's own key (last non-`*` segment), never a request-supplied key.
- No helpers wrapper exists yet for validation: use `Validator` directly in both lanes.

### Go deeper

- §26 of [ARCHITECTURE.md](https://github.com/dply-io/laneshift/blob/main/ARCHITECTURE.md).
- Demo: <a href="/demo/validation" target="_self">/demo/validation</a> sends the same data to PHP, Rust and Go and compares.
- [Rust API](/reference/rust) and [Go API](/reference/go).

::::
