# Typed endpoints and lane attributes

Describe once, in PHP, what an endpoint takes and returns. laneshift writes the matching Rust and Go code and checks that all three answer the same. Use it when the same endpoint exists in more than one lane.

::: info At a glance
- **Does:** turns one PHP description of an endpoint into Rust and Go code, and checks all three answer the same.
- **Need it when:** the same endpoint lives in more than one lane.
- **Start with:** write [the description](#the-description), then `php artisan laneshift:contracts:generate`.
:::

## Set it up in 5 minutes

The description is yours to write, so `laneshift:add` generates nothing for it. It prints the steps and changes no file.

1. Preview: `php artisan laneshift:add contracts --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.` and the step: write a `#[Contract]` class, then run `php artisan laneshift:contracts:generate`.
2. Write the class (see [the description](#the-description)) and generate.
3. Check it: `php artisan laneshift:contracts:test`; [Check it works](#check-it-works) shows the table it prints.
4. Undo: there is nothing to undo; delete the class and the generated files.

## Do this

Write the description (see [a full description](#the-description)), run `php artisan laneshift:contracts:generate`, then fill in the handler:

::: code-group
```php [PHP]
#[Contract('billing.invoice.find', method: 'GET', path: '/api/billing/invoices/{id}', response: FindResponse::class, name: 'FindInvoice', lane: 'rust')]
final class FindRequest
{
    public int $id;
}
// plus a FindResponse class with the fields you return
```
```rust [Rust]
impl FindInvoice for Handler {
    async fn handle(&self, req: FindInvoiceRequest) -> Result<FindInvoiceResponse, FindInvoiceError> {
        todo!() // look up req.id and build the response
    }
}
let router = register_find_invoice(router, Arc::new(handler));
```
```go [Go]
func (h Handler) Handle(ctx context.Context, req contracts.FindInvoiceRequest) (contracts.FindInvoiceResponse, error) {
	panic("todo") // look up req.ID and build the response
}

contracts.RegisterFindInvoice(mux, Handler{})
```
:::

## Run it

The steps below are the ones that produced the output on this page, in a new app with a Rust lane and a Go lane that already link the library ([Validation](/features/validation#run-it) shows how).

1. **Describe the endpoint** in `app/Contracts/` (`contracts.paths` in `config/laneshift.php`). The same file holds the PHP handler: PHP is a lane too, and `contracts:test` compares it with the others.

```php
<?php

namespace App\Contracts;

use Illuminate\Database\Eloquent\ModelNotFoundException;
use Laneshift\Attributes\{Contract, Field, Handles, MapError};

#[Contract('catalog.product.find', method: 'GET', path: '/api/products/{id}', response: ProductResponse::class,
    name: 'FindProduct', sideEffects: 'none', shadowSafe: true, lane: 'rust')]
#[MapError(ModelNotFoundException::class, 404, 'product.not_found', 'Product :id was not found.')]
final class FindProductRequest
{
    #[Field(rules: 'required|integer|min:1', example: 1)]
    public int $id;
}

final class ProductResponse
{
    public int $id;
    public string $name;
}

#[Handles('catalog.product.find')]
final class FindProductHandler
{
    public function __invoke(FindProductRequest $r): ProductResponse
    {
        $rows = [1 => 'Lamp', 2 => 'Desk'];
        isset($rows[$r->id]) || throw (new ModelNotFoundException)->setModel('Product', [$r->id]);
        $o = new ProductResponse;
        [$o->id, $o->name] = [$r->id, $rows[$r->id]];

        return $o;
    }
}
```

2. **Set the options** in `config/laneshift.php` (the other `contracts` keys keep their defaults: the files go to `lanes/rust/src/contracts.rs` and `lanes/go/contracts/contracts.go`, the folders `laneshift:install` made). `serve` makes PHP answer `#[Handles]` classes, and `allow_force_lane` lets the test pin a request to one lane. It is off by default: set it in `.env` for local runs only.

```php
'contracts' => ['serve' => true],
'allow_force_lane' => (bool) env('LANESHIFT_ALLOW_FORCE_LANE', false), // LANESHIFT_ALLOW_FORCE_LANE=true locally
```

3. **Generate:** `php artisan laneshift:contracts:generate` writes `contracts/openapi.json`, the Rust and Go files and one PHP request class per operation.

```text
wrote contracts/openapi.json
wrote lanes/rust/src/contracts.rs
wrote lanes/go/contracts/contracts.go
wrote app/Http/Requests/Contracts/FindProductRequest.php
```

4. **Implement the handler in each lane.** The generated Rust uses `serde` with `derive`, so add `serde = { version = "1", features = ["derive"] }` to the lane's `Cargo.toml`. In Go, import the generated package by your module name (here `lane-go/contracts`).

::: code-group
<!-- not-checked: uses the code generated from FindProduct above, not the demo's -->
```rust [Rust]
mod contracts;
use contracts::{register_find_product, FindProduct, FindProductError, FindProductRequest, FindProductResponse};
use std::sync::Arc;

struct Handler;

impl FindProduct for Handler {
    async fn handle(&self, req: FindProductRequest) -> Result<FindProductResponse, FindProductError> {
        match req.id {
            1 => Ok(FindProductResponse { id: 1, name: "Lamp".into() }),
            2 => Ok(FindProductResponse { id: 2, name: "Desk".into() }),
            _ => Err(FindProductError::ProductNotFound),
        }
    }
}
// in main, before .with_state(..):  let router = register_find_product(router, Arc::new(Handler));
```
<!-- not-checked: uses the code generated from FindProduct above, not the demo's -->
```go [Go]
type handler struct{}

func (handler) Handle(ctx context.Context, req contracts.FindProductRequest) (contracts.FindProductResponse, error) {
	rows := map[int64]string{1: "Lamp", 2: "Desk"}
	name, ok := rows[req.ID]
	if !ok {
		return contracts.FindProductResponse{}, contracts.ErrProductNotFound
	}
	return contracts.FindProductResponse{ID: req.ID, Name: name}, nil
}

// in main:  contracts.RegisterFindProduct(mux, handler{})
```
:::

5. **Export and start:** `php artisan laneshift:export-config` (the `lane: 'rust'` of the attribute becomes a route; `php artisan laneshift:routes` lists it with source `contract`), then `php artisan laneshift:dev`.

## Check it works

```bash
php artisan laneshift:contracts:generate --check   # generated files are up to date
php artisan laneshift:contracts:test               # every lane, through the proxy
```

The first command prints how many files it checked: four for one operation (the schema, the Rust file, the Go file and one PHP request class), more for more operations.

```text
4 generated files up to date
```

The second prints one row per case; a `✘` marks a lane that answers differently, with the reason under the table, and the last line says whether the lanes agree. Here PHP, Rust and Go all answer the same:

```text
+-------------------------------------+-------+-------+-------+
| operation / case                    | php   | rust  | go    |
+-------------------------------------+-------+-------+-------+
| catalog.product.find / valid sample | ✔ 200 | ✔ 200 | ✔ 200 |
| catalog.product.find / unknown id   | ✔ 404 | ✔ 404 | ✔ 404 |
+-------------------------------------+-------+-------+-------+
All lanes agree
```

Ask the endpoint yourself through the proxy. The route goes to the Rust lane:

```bash
curl -si http://127.0.0.1:8080/api/products/1    # 200 {"id":1,"name":"Lamp"}
curl -si http://127.0.0.1:8080/api/products/99   # 404 {"message":"Product 99 was not found.","code":"product.not_found"}
curl -si http://127.0.0.1:8080/api/products/0    # 422 {"message":"The id field must be at least 1.","errors":{"id":["The id field must be at least 1."]}}
```

::: warning Common mistakes
- **`contracts:test` fails every cell with `proxy did not honour X-Laneshift-Force-Lane (allow_force_lane off?)`** — set `allow_force_lane` (`LANESHIFT_ALLOW_FORCE_LANE=true` locally) and run `laneshift:export-config` again. [Commands](#contracts-test)
- **The Rust lane does not compile: `unresolved import serde`** — the generated file needs `serde = { version = "1", features = ["derive"] }` in the lane's `Cargo.toml`.
- **An int-backed enum in a path or query reads as a string in PHP** — Rust coerces it to an int, PHP does not. Use string enums there. [Honest limits](#honest-limits)
- **A half-filled nested object passes** — a nullable or optional nested object softens its children's `required` to `sometimes`. [Honest limits](#honest-limits)
:::

## Try it

Edit a PHP endpoint description and see the JSON Schema, Rust and Go it generates.

<TryIt>

<ContractGenerator/>

</TryIt>

:::: details How it matches Laravel

Write down what one HTTP operation accepts and returns **once**, in PHP. laneshift generates the Rust and Go types, the validation, the error answers and the handler hooks from it, and checks that PHP, Rust and Go really answer the same way.

There are two parts. **Lane attributes** (`#[Lane('rust')]` on a controller) say *where* a route runs. **Typed endpoints** say *what* the route accepts and returns.

### Why one description beats three hand-kept copies

Move a route to a lane and you now have two or three implementations of it. They drift in small, boring ways:

- PHP validates `per_page` as `max:50`; the Rust copy forgot the `max`. Clients see 200 from one lane and 422 from the other.
- The 422 body has to be Laravel's exact shape (`{"message": "...", "errors": {...}}`) or every frontend that reads it breaks. Three people write it three times.
- "Invoice not found" is a 404 `{"message", "code"}` in PHP, a 200 with `null` in Go, and a 500 in Rust.
- Someone renames a response field in PHP. Nothing fails until a customer's integration does.

The description is the single place those answers live. Everything else is generated from it, and `--check` fails CI when a generated file is stale.

### The description

A description is plain PHP: a request class, a response class, and attributes. This is the real one from `demo/app/Contracts/Billing/FindInvoice.php`:

```php
#[Contract('billing.invoice.find', method: 'GET', path: '/api/billing/invoices/{id}', response: FindResponse::class,
    name: 'FindInvoice', sideEffects: 'none', shadowSafe: true, timeoutMs: 2000, lane: 'rust', shadow: true)]
#[MapError(ModelNotFoundException::class, 404, 'invoice.not_found', 'Invoice :id was not found.')]
#[Doc('Fetch one invoice with its lines.')]
final class FindRequest
{
    #[Field(rules: 'required|integer|min:1', example: 1)]
    public int $id;
}

final class FindResponse
{
    public int $id;
    public string $number;
    public InvoiceStatus $status;      // a backed enum
    public int $total_cents;
    public ?string $note;              // nullable: always present, null when empty
    #[Field(items: LineItem::class)]   // a list of nested objects
    public array $lines;
}
```

- **Types.** `int`, `float`, `string`, `bool`, `?T` (or `#[Nullable]`), backed enums, nested classes, and lists via `#[Field(items: ...)]`.
- **Where a field travels.** A `{param}` of the path is `path`. Otherwise `query` for GET/DELETE and the JSON `body` for everything else. Override with `#[Field(in: 'query')]`.
- **Rules.** `#[Field(rules: '...')]` takes the same rule strings as [validation](/features/validation). Without it laneshift infers `required|integer`, `nullable|string`, `in:draft,open,...` from the types. A property with a default (`public int $page = 1;`) is optional and gets the default when absent.
- **Errors.** `#[MapError(exception, status, code, message)]` is the error vocabulary. The message may use `:field` placeholders filled from the request.
- **Per-operation routing.** `lane:`, `shadow:`, `canary:`, `cache:` and `rateLimit:` on `#[Contract]` become route-map entries exactly like config or `#[Lane]` (shadow is refused unless the endpoint is `shadowSafe`, not `writes`, and a GET).
- **PHP serves it too.** A class with `#[Handles('billing.invoice.find')]` and `__invoke(FindRequest): FindResponse` is registered as a route by Laravel itself (`laneshift.contracts.serve = true`), with the same validation and error shapes. PHP stays a lane.

### The browser generator

The widget under Try it: edit the description on the left. The JSON Schema, Rust and Go on the right are produced by the same rules the PHP generator uses, and the last tab is `laneshift:contracts:diff` against the committed version. Remove a field and watch it turn red.

### What gets generated

`php artisan laneshift:contracts:generate` writes four things from the classes above.

**1. OpenAPI 3.1 / JSON Schema**, committed as `contracts/openapi.json` and reviewed like code:

```json
{
  "operationId": "billing.invoice.find",
  "x-laneshift": { "name": "FindInvoice", "sideEffects": "none", "shadowSafe": true, "timeoutMs": 2000, "status": 200 },
  "parameters": [ { "name": "id", "in": "path", "required": true, "schema": { "type": "integer" } } ],
  "responses": { "200": { "…": "…" }, "422": { "…": "…" }, "404": { "x-laneshift-errors": [ { "code": "invoice.not_found", "message": "Invoice :id was not found." } ] } }
}
```

**2. Rust**, one file for the axum lane: serde structs, an error enum, a handler trait and a registration helper. Implementing the operation is `impl FindInvoice for Handler`:

```rust
use std::future::Future;

pub trait FindInvoice: Send + Sync + 'static {
    fn handle(&self, req: FindInvoiceRequest) -> impl Future<Output = Result<FindInvoiceResponse, FindInvoiceError>> + Send;
}

impl FindInvoice for Handler {
    async fn handle(&self, req: FindInvoiceRequest) -> Result<FindInvoiceResponse, FindInvoiceError> {
        let r = self.rows.iter().find(|r| r.id == req.id).ok_or(FindInvoiceError::InvoiceNotFound)?;
        todo!() // ...
    }
}
// router = register_find_invoice(router, Arc::new(handler));
```

Input is path + query + JSON body merged, scalars coerced by their declared type, defaults applied, then validated with the lane's [validator](/features/validation) using the description's rule strings. A failure is Laravel's 422; `FindInvoiceError::InvoiceNotFound` is the 404 `{"message","code"}`.

**3. Go**, same names in Go case, for `net/http` (Go 1.22 patterns). A field called `id` becomes `ID`:

```go
type FindInvoice interface {
	Handle(ctx context.Context, req FindInvoiceRequest) (FindInvoiceResponse, error)
}
// RegisterFindInvoice(mux, handler)   // mux.HandleFunc("GET /api/billing/invoices/{id}", ...)
// return contracts.ErrInvoiceNotFound // -> 404 {"message": "Invoice 99 was not found.", "code": "invoice.not_found"}
```

**4. PHP**, one `FormRequest` per operation under `app/Http/Requests/Contracts/` with `rules()` and `toDto()`, for places that validate at the edge by hand.

All four are deterministic. Commit them.

### Lane attributes (part A)

When the route already exists as an ordinary controller, say where it runs on the controller:

```php
use Laneshift\Attributes\{Lane, PinnedToPhp};

#[Lane('rust', cache: ['ttl' => 60, 'tags' => ['products']])]
class ProductController
{
    public function index() {}                      // rust, cached 60 s

    #[Lane('go', canary: ['percent' => 10, 'lane' => 'php', 'sticky' => 'session'], rateLimit: ['max' => 60, 'window' => 60])]
    public function stats() {}                      // method attribute replaces the class one

    #[PinnedToPhp('writes the session')]
    public function store() {}                      // stays on PHP whatever a broader rule says
}
```

`#[Lane]` takes `shadow`, `canary`, `cache`, `rateLimit` and `methods` and goes on a class, a method or an invokable controller. laneshift reflects over the router's routes, so route groups and `Route::resource` just work, and `/products/{id}` becomes `/products/*`.

**Precedence: explicit config > `#[Lane]` attribute > `#[Contract]`.** A lower rule that an earlier rule already covers is *overridden*, not exported.

```bash
php artisan laneshift:routes           # the merged map, with the source of every rule
php artisan laneshift:export-config    # exports the merged map
php artisan laneshift:suggest --attributes   # prints #[Lane('rust')] lines (with file:line) for the best candidates
```

```
 path              methods  lane  options                       source
 /shop/products    GET      rust  cache={"ttl":60,...}          attribute app/Http/Controllers/ProductController.php:11
 /shop/products/*  GET      rust  ...                           attribute app/Http/Controllers/ProductController.php:11
 /search*          *        rust                                 config
 /shop/products*   GET      go                                  config   (overrides the two attribute rules above)
```

`laneshift:doctor` **warns** (it does not fail) about conflicting attributes: two `#[Lane]` on one target, `#[Lane]` together with `#[PinnedToPhp]`, an unconfigured lane, a canary lane equal to the route's lane, `shadow` on a non-GET. It also warns about a controller moved to a lane that uses what a lane cannot serve: `view()`/Blade, Livewire, session writes, `->with()` flashes, `Auth::login`. That scan is a text match on the method body, a hint and not a proof.

### Commands

```bash
php artisan laneshift:contracts:generate            # write contracts/openapi.json, the Rust, Go and PHP files
php artisan laneshift:contracts:generate --check    # write nothing; exit 1 listing stale files (CI)
php artisan laneshift:contracts:diff --git=main     # breaking changes: committed schema vs. the classes now
php artisan laneshift:contracts:diff old.json new.json
php artisan laneshift:contracts:test                # the cross-lane matrix
```

### `contracts:diff`

Reports, with exit code 1 when anything is breaking: an operation removed, method or path changed, success or error status changed or removed, a request field removed or renamed, a field's type changed, a **new required request field**, a request field becoming required, a response field removed or becoming nullable, a request enum value removed. Warnings (exit 0): rules changed, response enum gained a value. Adding an optional request field or a response field is fine.

### `contracts:test`

Sends each fixture to **every** implementation over real HTTP through the proxy and compares status, normalized JSON and error shape:

```
operation / case                       php   rust  go
billing.invoice.find / valid sample    ✔ 200 ✔ 200 ✔ 200
billing.invoice.find / unknown id      ✔ 404 ✔ 404 ✔ 404
billing.invoice.create / missing lines ✔ 422 ✔ 422 ✘ 200
```

To pin a request to one lane the runner sends `X-Laneshift-Force-Lane: php|rust|go`. The proxy only honours it when `allow_force_lane` is `true` in config (default **false**; never turn it on in production), the TCP peer is loopback, the `Host` is loopback (`localhost`, `127.x`, `::1`), **and** the request has no `X-Forwarded-For`, `X-Forwarded-Host`, `Forwarded` or `X-Real-Ip` header. That last rule fails closed: a local TLS terminator or reverse proxy makes every visitor look like loopback, so those requests are refused. A forced request skips routes, pins, canary, cache and shadow, and the answer carries `X-Laneshift-Forced`. It can still [fail over to PHP](/features/shadow#failover-in-tests-and-in-the-numbers) when `fallback_failover` is `php`: the answer then carries `X-Laneshift-Failover: <lane>`, the runner marks that lane's cell as failed instead of comparing PHP's answer to itself, and the failed lane gets an error in the proxy's stats. If the header is ignored, the test says so instead of passing by accident.

Fixtures live in `contracts/fixtures/<operation>.json` (`{"cases":[{"name","request":{"path","query","body"},"expect"?,"ignore":["$.id","$.data[*].x"]}]}`). Without a file, cases are generated: a valid sample, one per missing required field, a bad number, an unknown id. `--record` stores the first lane's answers as `expect`. `ignore` paths remove values that legitimately differ (ids from a write).

### CI

```yaml
- run: php artisan laneshift:contracts:generate --check
- run: php artisan laneshift:contracts:diff --git=origin/main      # fails the PR on a breaking change
- run: ./run.sh & ...; php artisan laneshift:contracts:test --base=http://127.0.0.1:8080
```

### Compared with RPC tools

RPC-style tools give every operation a protobuf message and a generated client. laneshift's typed endpoints are narrower on purpose, because laneshift is HTTP at the edge:

- **HTTP and JSON only.** No protobuf, no Connect, no gRPC. The wire format is what browsers and Laravel already speak.
- **No streaming yet.** SSE and WebSockets still work through the proxy, but they are not part of a typed endpoint.
- **No client generation.** You get server-side types and an OpenAPI file; feed that to whatever client generator you like.
- **One request class per operation.** Auth and middleware stay on the lane (the handler checks the user), they are not declared in the description.

### Honest limits

- Path and query fields are scalars or enums. Lists and nested objects can only travel in the JSON body.
- A nullable or optional **nested** object softens its children's `required` to `sometimes`: Laravel would otherwise fail `customer.name` when `customer` is null. A half-filled nested object therefore passes.
- Defaults work on the request's own scalar and enum fields, not on nested objects.
- A response class and a request class cannot be the same class; a type name must be unique across descriptions.
- Coercion of an **int-backed enum** in a path or query differs: the Rust lane coerces it to an int, PHP's `Registrar` leaves it a string. Use string enums there.
- Rust and Go compare numbers canonically (`1.0 == 1`) in tests, but write floats on the wire in their own style.
- The browser generator above is a port of the PHP rules, checked by `node scripts/contracts-golden.mjs` against the committed demo output. It omits the runtime prelude of the Rust and Go files.
- The reflection that reads your descriptions runs at boot when `serve` is on. Cache the model if it shows up in a profile.

::::
