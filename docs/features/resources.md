# API resources and pagination

Return lists and pages of results from a Rust or Go lane in the same JSON shape Laravel uses. Use it so your frontend cannot tell which one answered.

::: info At a glance
- **Does:** builds lists and pages of results in Laravel's JSON shape from Rust or Go.
- **Need it when:** a list endpoint moves to a lane and the frontend must not notice.
- **Start with:** `Resource::collection(rows)` in Rust or `laneshift.ResourceCollection(rows)` in Go, see [Wrap and paginate](#wrap-and-paginate).
:::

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

## Check it works

Ask PHP and your lane for the same page and compare the answers. `data`, `links` and `meta` match.

::: warning Common mistakes
- **`paginate` returns the wrong rows** — it takes only the current page's rows and the total, and does not slice. Fetch that page yourself. [Gotchas](#gotchas)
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
