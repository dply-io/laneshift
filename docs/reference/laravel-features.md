---
app: laravel
---

# Laravel features

How a lane does what a Laravel controller does: validation, JSON resources, signed URLs, encryption and more.

## Validation

Check input in a Rust or Go lane with the same rules you write in Laravel, and get the same error messages back.

```php
$data = $request->validate([
    'email' => 'required|email|unique:users,email',
    'items.*.qty' => 'required|integer|min:1',
]);
```

<div data-for-lane="rust">

```rust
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

</div>

<div data-for-lane="go">

```go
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

</div>

**Check:** Send a request with a bad email to the lane route. You get status `422` with `message` and `errors`, as Laravel would send.

## Resources and pagination

Return lists and pages of results from a Rust or Go lane in the same JSON shape Laravel uses.

```php
return ProductResource::collection(Product::orderBy('id')->paginate(5)->withQueryString());
```

<div data-for-lane="rust">

```rust
use laneshift::{resource, Resource};
use serde_json::json;

Resource::make(json!({"id": 1}));    // {"data": {"id": 1}}
Resource::collection(rows.clone());  // {"data": [...]}

// rows = this page only; query = &[("q", "x")]
let body = resource::paginate(rows, total, 5, page_no, "https://shop.test/products", &query);
Json(body)
```

</div>

<div data-for-lane="go">

```go
q := laneshift.QueryParams(r.URL.RawQuery, "page") // ordered, without `page`
page := laneshift.Paginate(rows, total, 5, pageNo, "https://shop.test/products", q)
laneshift.WriteJSON(w, 200, page)
// laneshift.ResourceMake(item), laneshift.ResourceCollection(rows) => {"data": ...}
```

</div>

**Check:** Ask PHP and your lane for the same page and compare the answers. `data`, `links` and `meta` match.

## Signed URLs

A signed link lets someone open one thing without logging in, and stops working if they change it.

Make a link that lasts ten minutes, and check it. All lanes use the same `APP_KEY`.

```php
$url = URL::temporarySignedRoute('files.download', now()->addMinutes(10), ['id' => 42]);

Route::get('/files/{id}', $download)->name('files.download')->middleware('signed');
```

<div data-for-lane="rust">

```rust
let url = ls.signed().make("https://app.test/files/42", Some(now + 600)); // unix seconds

ls.signed().verify(&url, &[])?; // Err on a changed or expired link
```

</div>

<div data-for-lane="go">

```go
signed, _ := laneshift.NewSignedFromConfig(cfg)
url := signed.Make("https://app.test/files/42", time.Now().Add(10*time.Minute))

mux.Handle("GET /files/{id}", signed.Middleware()(handler)) // 403 if changed or expired
```

</div>

**Check:** Open the link: you get the file. Change one character of `42` or of the signature and open it again: you get `403`.

## Crypt and Hash

Encrypt a value in one lane and read it in another, or check a password that Laravel saved.

All lanes use the same `APP_KEY`.

```php
$payload = Crypt::encryptString('secret');   // or Crypt::encrypt(['id' => 7])
$text = Crypt::decryptString($payload);
```

<div data-for-lane="rust">

```rust
let crypt = ls.crypt(); // key, previous keys and cipher from config
let payload = crypt.encrypt_string("secret")?;
let text = crypt.decrypt_string(&payload_from_php)?;
let v = crypt.decrypt(&payload_from_crypt_encrypt)?; // laneshift::Value, e.g. an array
```

</div>

<div data-for-lane="go">

```go
crypt, _ := laneshift.NewCryptFromConfig(cfg)
payload, _ := crypt.EncryptString("secret")
text, err := crypt.DecryptString(payloadFromPHP) // error on a bad MAC or payload
v, err := crypt.Decrypt(payloadFromCryptEncrypt) // arrays come back as *laneshift.Array
```

</div>

**Check:** Encrypt `secret` in PHP (`php artisan tinker`), paste the result into your Rust or Go lane and decrypt it. You get `secret` back.

## Inertia

A Rust or Go lane can serve Inertia pages, using the same frontend as your Laravel app.

Render the page from the lane you route it to:

```php
return Inertia::render('Users/Index', ['users' => $users]);
```

<div data-for-lane="rust">

```rust
use axum::http::{HeaderMap, Uri};
use laneshift::inertia::{Inertia, InertiaConfig, InertiaRequest, InertiaResponse, Prop, Props};
use serde_json::json;

// needs the "axum" feature
async fn users(uri: Uri, headers: HeaderMap) -> InertiaResponse {
    let inertia = Inertia::new(InertiaConfig { public_dir: Some("public".into()), ..Default::default() });
    let req = InertiaRequest::new("GET", uri.path_and_query().unwrap().as_str(), headers);
    let props = Props::new().set("users", Prop::value(json!([{ "id": 1, "name": "Ann" }])));

    inertia.finish(&req, inertia.render(&req, "Users/Index", props))
}
```

</div>

<div data-for-lane="go">

```go
in := laneshift.NewInertia(laneshift.InertiaConfig{})

mux.HandleFunc("GET /users", func(w http.ResponseWriter, r *http.Request) {
	req, _ := in.Request(r)
	props := laneshift.NewInertiaProps().
		Set("users", laneshift.InertiaValue([]map[string]any{{"id": 1, "name": "Ann"}}))
	in.Send(w, req, in.Render(req, "Users/Index", props))
})
```

</div>

Run the lane from your Laravel app folder, so it finds `public/build/manifest.json`. For full page loads, add your CSS and JS tags with `root_view` (Rust) or `RootView` (Go). These examples do not read the session: `demo/lanes` in the repository shows logged-in users, flash messages and errors.

**Check:**

```bash
curl -si http://127.0.0.1:8080/users | grep -iE 'x-laneshift-lane|data-page'
```

The lane is `rust` or `go`, and the page data is in the HTML. Then click to it in your app: it loads like any other Inertia page.

## Livewire

Livewire pages keep running on PHP while your other routes move to Rust or Go.

If a Blade page embeds a component (`<livewire:stats />`), pin that page to PHP, then run `php artisan laneshift:export-config`:

```php
// config/laneshift.php
'pins' => ['/dashboard'],
```

This is PHP config only. Rust and Go lanes need no code.

**Check:**

```bash
php artisan laneshift:doctor
```

Look for `✔ Livewire routes stay on php`. In the browser, a `wire:click` request answers with `X-Laneshift-Pinned: livewire`.

## Contracts

Describe once, in PHP, what an endpoint takes and returns.

Write the description in PHP, run `php artisan laneshift:contracts:generate`, then fill in the handler:

```php
#[Contract('billing.invoice.find', method: 'GET', path: '/api/billing/invoices/{id}', response: FindResponse::class, name: 'FindInvoice', lane: 'rust')]
final class FindRequest
{
    public int $id;
}
// plus a FindResponse class with the fields you return
```

<div data-for-lane="rust">

```rust
impl FindInvoice for Handler {
    async fn handle(&self, req: FindInvoiceRequest) -> Result<FindInvoiceResponse, FindInvoiceError> {
        // look up req.id and build the response
    }
}
let router = register_find_invoice(router, Arc::new(handler));
```

</div>

<div data-for-lane="go">

```go
func (h Handler) Handle(ctx context.Context, req contracts.FindInvoiceRequest) (contracts.FindInvoiceResponse, error) {
	// look up req.ID and build the response
}

contracts.RegisterFindInvoice(mux, Handler{})
```

</div>

**Check:**

```bash
php artisan laneshift:contracts:generate --check   # generated files are up to date
php artisan laneshift:contracts:test               # every lane, through the proxy
```

The second command prints one row per case. A `✘` shows the lane that answers differently.

## Response cache

The proxy keeps a copy of a page and answers the next visitor without calling your app.

Turn it on for a route, then run `php artisan laneshift:export-config`:

```php
// config/laneshift.php, in 'routes'
['path' => '/catalog', 'lane' => 'php', 'cache' => ['ttl' => 60, 'tags' => ['products']]],
```

When the data changes, drop the copies:

```php
Laneshift\Cache::forgetTag('products');
```

<div data-for-lane="rust">

```rust
ls.response_cache()?.forget_tag("products").await?;
```

</div>

<div data-for-lane="go">

```go
rdb, _ := cfg.NewRedis()
laneshift.NewResponseCacheFromConfig(rdb, cfg).ForgetTag(ctx, "products")
```

</div>

**Check:**

```bash
curl -si http://127.0.0.1:8080/catalog | grep -i x-laneshift-cache    # MISS
curl -si http://127.0.0.1:8080/catalog | grep -i x-laneshift-cache    # HIT
```

`BYPASS` means the answer could not be cached. The usual causes are Laravel's default `Cache-Control: private` and a session cookie.
