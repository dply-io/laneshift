# API resources and pagination

Return lists and pages of results from a Rust or Go lane in the same JSON shape Laravel uses. Use it so your frontend cannot tell which one answered.

::: info At a glance
- **Does:** builds lists and pages of results in Laravel's JSON shape from Rust or Go.
- **Need it when:** a list endpoint moves to a lane and the frontend must not notice.
- **Start with:** `Resource::collection(rows)` in Rust or `laneshift.ResourceCollection(rows)` in Go, see [Wrap and paginate](#wrap-and-paginate).
:::

## Set it up in 5 minutes

This is lane code, so `laneshift:add` generates nothing for it. It prints the steps and changes no file.

1. Preview: `php artisan laneshift:add resources --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.`, the one step (copy the lane code from the Rust or Go tab below) and the check.
2. Send the list endpoint to a lane first with `php artisan laneshift:add route-map --route=/products*`, then follow the steps below.
3. Check it: [Check it works](#check-it-works) has the exact command and the answer to expect.
4. Undo: there is nothing to undo; remove the lane code you added.

## Do this

::: code-group
```php [PHP]
return ProductResource::collection(Product::orderBy('id')->paginate(5)->withQueryString());
```
```rust [Rust]
use laneshift::{resource, Resource};
use serde_json::json;

Resource::make(json!({"id": 1}));    // {"data": {"id": 1}}
Resource::collection(rows.clone());  // {"data": [...]}

// rows = this page only; query = &[("q", "x")]
let body = resource::paginate(rows, total, 5, page_no, "https://shop.test/products", &query);
Json(body)
```
```go [Go]
q := laneshift.QueryParams(r.URL.RawQuery, "page") // ordered, without `page`
page := laneshift.Paginate(rows, total, 5, pageNo, "https://shop.test/products", q)
laneshift.WriteJSON(w, 200, page)
// laneshift.ResourceMake(item), laneshift.ResourceCollection(rows) => {"data": ...}
```
:::

## Run it

You need a lane that links the library and reads your table. Steps 1 and 2 are the same as on [Validation](/features/validation#run-it): add the library, then send the route to the lane and run `php artisan laneshift:export-config`.

```php
'routes' => [
    ['path' => '/rust/products', 'lane' => 'rust'],
    ['path' => '/go/products', 'lane' => 'go'],
],
```

These whole programs page through a `products` table, 3 per page, from `lanes/<name>` inside the Laravel app folder. `DATABASE_URL` names the database (Rust; for SQLite `sqlite:///abs/path/database.sqlite`), and the Go lane opens it itself. Rust also needs `sqlx = { version = "0.9", default-features = false, features = ["runtime-tokio", "sqlite", "any"] }`: use the driver your database needs.

::: code-group
```rust [Rust]
use axum::{extract::{Query, State}, routing::get, Json, Router};
use laneshift::{axum_support::health_router, resource, Config, Laneshift};
use serde_json::{json, Value};
use std::collections::HashMap;

async fn products(State(ls): State<Laneshift>, Query(q): Query<HashMap<String, String>>) -> Json<Value> {
    let page: i64 = q.get("page").and_then(|p| p.parse().ok()).unwrap_or(1).max(1);
    let db = ls.db().unwrap();
    let total: i64 = sqlx::query_scalar("select count(*) from products").fetch_one(db).await.unwrap();
    let rows: Vec<(i64, String)> = sqlx::query_as("select id, name from products order by id limit 3 offset ?")
        .bind((page - 1) * 3)
        .fetch_all(db)
        .await
        .unwrap();
    let rows = rows.into_iter().map(|(id, name)| json!({"id": id, "name": name})).collect();
    // add the request's other query pairs (without `page`) as the last argument to keep them on every link
    Json(resource::paginate(rows, total, 3, page, "http://127.0.0.1:8080/rust/products", &[]))
}

#[tokio::main]
async fn main() {
    let ls = Laneshift::connect(Config::load_from_root("../..").unwrap()).await.unwrap();
    let app = Router::new().route("/rust/products", get(products)).merge(health_router()).with_state(ls);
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
	"strconv"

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
	mux.HandleFunc("GET /go/products", func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		page = max(page, 1)
		var total int
		db.QueryRow("select count(*) from products").Scan(&total)
		rows, err := db.Query("select id, name from products order by id limit 3 offset ?", (page-1)*3)
		if err != nil {
			http.Error(w, `{"message":"Server Error"}`, 500)
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var name string
			rows.Scan(&id, &name)
			items = append(items, map[string]any{"id": id, "name": name})
		}
		q := laneshift.QueryParams(r.URL.RawQuery, "page") // the other query pairs, in order
		laneshift.WriteJSON(w, 200, laneshift.Paginate(items, total, 3, page, "http://127.0.0.1:8080/go/products", q))
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux))
}
```
:::

Start it with `php artisan laneshift:dev`.

## Check it works

Ask the lane for the last page of a 7-row table, with an extra `q` pair:

```bash
curl -s 'http://127.0.0.1:8080/go/products?page=3&q=x'
```

```json
{"data":[{"id":7,"name":"Vase"}],"links":{"first":"http://127.0.0.1:8080/go/products?q=x&page=1","last":"http://127.0.0.1:8080/go/products?q=x&page=3","prev":"http://127.0.0.1:8080/go/products?q=x&page=2","next":null},"meta":{"current_page":3,"from":7,"last_page":3,"links":[{"url":"http://127.0.0.1:8080/go/products?q=x&page=2","label":"&laquo; Previous","page":2,"active":false},{"url":"http://127.0.0.1:8080/go/products?q=x&page=1","label":"1","page":1,"active":false},{"url":"http://127.0.0.1:8080/go/products?q=x&page=2","label":"2","page":2,"active":false},{"url":"http://127.0.0.1:8080/go/products?q=x&page=3","label":"3","page":3,"active":true},{"url":null,"label":"Next &raquo;","page":null,"active":false}],"path":"http://127.0.0.1:8080/go/products","per_page":3,"to":7,"total":7}}
```

Ask PHP and the lane for the same page and compare the decoded JSON. `data`, `links` and `meta` match. The output above is shown with escapes decoded: Go's pagination types write the `&` in the links as `\u0026` (a JSON parser reads the same text), so compare parsed JSON and not raw bytes. The first page has `prev: null` and a Previous entry with `"url": null, "page": null`.

::: warning Common mistakes
- **`paginate` returns the wrong rows** — it takes only the current page's rows and the total, and does not slice. Fetch that page yourself. [Gotchas](#gotchas)
- **Links point at the lane's own port** — `path` is used as given. Pass the public URL (the proxy's host), as the programs above do.
- **Cursor arguments in the wrong order** — Rust and Go order them differently. Check the signature in your lane. [Gotchas](#gotchas)
:::

## Try it

Page through the products and compare the three paginators.

<TryIt>

<ResourcesPagination/>

</TryIt>

:::: details How it matches Laravel

A lane can answer in the JSON that a Laravel `JsonResource` and the three paginators produce, without Eloquent. You hand over the rows and the total, and get `data`, `links` and `meta` key for key as Laravel 12 sends them, including the `...` page window. You care because a client cannot tell whether Laravel or a lane answered. The rows are yours: use the [generated models](/features/models) so that dates and decimals print as Eloquent prints them.

### Wrap and paginate

`make` and `collection` wrap in `{"data": ...}`. `paginate` also needs the total. Pass `query` as the request's query without `page` (Laravel's `withQueryString()`); the page parameter is added last.

### Simple and cursor pagination

Both skip the total. Fetch `per_page + 1` rows: the extra row only tells the paginator there is a next page, and it is dropped.

::: code-group
```php [PHP]
Product::orderBy('id')->simplePaginate(5);
Product::orderBy('id')->cursorPaginate(5);
```
```rust [Rust]
use laneshift::resource::{self, Cursor};

resource::simple_paginate(rows.clone(), 5, page_no, path, &query);
// cursor: rows in query order, the decoded ?cursor=, and the order-by columns
resource::cursor_paginate(rows, 5, Cursor::decode(&cursor_param).as_ref(), &["id"], path, &query);
```
```go [Go]
laneshift.SimplePaginate(rows, 5, pageNo, path, q)
cq := laneshift.QueryParams(r.URL.RawQuery, "cursor")
laneshift.CursorPaginate(rows, 5, path, cq, laneshift.DecodeCursor(r.URL.Query().Get("cursor")), []string{"id"})
```
:::

For a `previous` cursor, run the query in the opposite order (`WHERE id < ? ORDER BY id DESC LIMIT per+1`) and pass the rows as returned; the lane reverses them like `CursorPaginator` does.

### What comes out

| Call | Laravel | JSON |
|---|---|---|
| `Resource::make(item)` / `collection(items)` | `new Resource($x)` / `Resource::collection($xs)` | `{"data": ...}` |
| `paginate(items, total, per_page, page, path, query)` | `paginate()` | `data`, `links{first,last,prev,next}`, `meta{current_page,from,last_page,links[],path,per_page,to,total}` |
| `simple_paginate(items, per_page, page, path, query)` | `simplePaginate()` | `links{first,last:null,prev,next}`, `meta{current_page,current_page_url,from,path,per_page,to}` |
| `cursor_paginate(...)` | `cursorPaginate()` | `links{first:null,last:null,prev,next}`, `meta{path,per_page,next_cursor,prev_cursor}` |

Each entry of `meta.links` has `url`, `label`, `page` and `active`; the `...` separator has no `page`. Entries for Previous and Next have `"page": null` when there is no such page.

### Config

| Option | Where | Default | Meaning |
|---|---|---|---|
| `per_page` | argument | Rust and Go clamp to at least 1; Go uses 15 for 0 or less | Rows per page. |
| `page` | argument | clamped to at least 1 | Current page; read it from the request yourself. |
| `path` | argument | none | Base URL used in every link and `meta.path`. |
| `query` | argument | none | Extra query pairs kept on every link (`appends`). Rust: `&[(&str, &str)]`; Go: `[]Param` from `QueryParams`. |
| `columns` / `params` | argument of `cursor_paginate` | none | Order-by columns stored in the cursor. |

### Gotchas

- The cursor is URL-safe base64 of JSON, so a cursor from Laravel decodes in a lane (`Cursor::decode`, `DecodeCursor`) and the other way around.
- The two lanes order the cursor arguments differently: Rust is `(rows, per_page, cursor, columns, path, query)`, Go is `(rows, perPage, path, query, cursor, params)`.
- Page links keep the request's other query parameters and put `page` (or `cursor`) last, replacing a same-named key.
- `paginate` takes only the current page's rows and the total; it does not slice for you.
- Go's `Paginate` and `SimplePaginate` are generic over the row type; `CursorPaginate` takes `[]map[string]any`.
- Rust exports `Resource` at the crate root, but the paginators live in `laneshift::resource` (`laneshift::resource::paginate`).
- No helpers wrapper exists yet for resources: use these functions directly.

### Go deeper

- Details: the API resources section of [ARCHITECTURE.md](https://github.com/dply-io/laneshift/blob/main/ARCHITECTURE.md).
- Demo: <a href="/demo/resources" target="_self">/demo/resources</a> pages through the products API in PHP, Rust and Go and checks the three bodies match.
- [Rust API](/reference/rust) and [Go API](/reference/go).

::::
