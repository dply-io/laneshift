# Inertia protocol

A Rust or Go lane can serve Inertia pages, using the same frontend as your Laravel app. Use it to move a slow page without rewriting the Vue or React side.

::: info At a glance
- **Does:** lets a Rust or Go lane answer Inertia page requests for your existing frontend.
- **Need it when:** an Inertia page is slow and you do not want to rewrite its Vue or React code.
- **Start with:** route the page to a lane, then render it there (see the code below).
:::

## Set it up in 5 minutes

This is lane code, so `laneshift:add` generates nothing for it. It prints the steps and changes no file.

1. Preview: `php artisan laneshift:add inertia --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.`, the one step (copy the lane code from the Rust or Go tab below) and the check.
2. Send the page to a lane first with `php artisan laneshift:add route-map --route=/users*`, then follow the steps below.
3. Check it: [Check it works](#check-it-works) has the exact command and the answer to expect.
4. Undo: there is nothing to undo; remove the lane code you added.

## Do this

Render the page from the lane you route it to:

::: code-group
```php [PHP]
return Inertia::render('Users/Index', ['users' => $users]);
```
```rust [Rust]
use axum::http::{HeaderMap, Uri};
use laneshift::inertia::{Inertia, InertiaConfig, InertiaRequest, InertiaResponse, Prop, Props};
use serde_json::json;

// needs the "axum" feature
async fn users(uri: Uri, headers: HeaderMap) -> InertiaResponse {
    // public_dir: the app's public folder, here as seen from lanes/rust (where laneshift:dev runs the lane)
    let inertia = Inertia::new(InertiaConfig { public_dir: Some("../../public".into()), ..Default::default() });
    // Laravel sends a full URL in X-Inertia-Location: give the request the scheme and host the visitor used
    let header = |name: &str| headers.get(name).and_then(|v| v.to_str().ok());
    let origin = format!("{}://{}", header("x-forwarded-proto").unwrap_or("http"), header("x-forwarded-host").or(header("host")).unwrap_or(""));
    let req = InertiaRequest::new("GET", uri.path_and_query().unwrap().as_str(), headers).with_origin(&origin);
    let props = Props::new().set("users", Prop::value(json!([{ "id": 1, "name": "Ann" }])));

    inertia.finish(&req, inertia.render(&req, "Users/Index", props))
}
```
```go [Go]
// PublicDir: the app's public folder, here as seen from lanes/go (where laneshift:dev runs the lane)
in := laneshift.NewInertia(laneshift.InertiaConfig{PublicDir: "../../public"})

mux.HandleFunc("GET /users", func(w http.ResponseWriter, r *http.Request) {
	req, _ := in.Request(r)
	props := laneshift.NewInertiaProps().
		Set("users", laneshift.InertiaValue([]map[string]any{{"id": 1, "name": "Ann"}}))
	in.Send(w, req, in.Render(req, "Users/Index", props))
})
```
:::

The lane finds `public/build/manifest.json` through `public_dir` / `PublicDir`. `laneshift:dev` runs a lane from `lanes/<name>`, so the app's public folder is `../../public` there; use an absolute path if you start the lane from somewhere else. For full page loads, add your CSS and JS tags with `root_view` (Rust) or `RootView` (Go). These examples do not read the session: `demo/lanes` in the repository shows logged-in users, flash messages and errors.

## Run it

You need a lane that links the library and the Vue or React app Inertia already serves from Laravel. Add the library as on [Validation](/features/validation#run-it) (Rust also needs the `axum` feature, which `laneshift = { version = "0.6", features = ["axum"] }` has), send the page to the lane and export:

```php
'routes' => [
    ['path' => '/users', 'lane' => 'rust'],   // or 'go'
],
```

Then run `php artisan laneshift:export-config` and start everything with `php artisan laneshift:dev`. Whole programs, from `lanes/<name>`:

::: code-group
```rust [Rust]
use axum::{http::{HeaderMap, Uri}, routing::get, Router};
use laneshift::{axum_support::health_router, inertia::{Inertia, InertiaConfig, InertiaRequest, InertiaResponse, Prop, Props}};
use serde_json::json;

async fn users(uri: Uri, headers: HeaderMap) -> InertiaResponse {
    let inertia = Inertia::new(InertiaConfig { public_dir: Some("../../public".into()), ..Default::default() });
    let header = |name: &str| headers.get(name).and_then(|v| v.to_str().ok());
    let origin = format!("{}://{}", header("x-forwarded-proto").unwrap_or("http"), header("x-forwarded-host").or(header("host")).unwrap_or(""));
    let req = InertiaRequest::new("GET", uri.path_and_query().unwrap().as_str(), headers).with_origin(&origin);
    let props = Props::new().set("users", Prop::value(json!([{ "id": 1, "name": "Ann" }])));
    inertia.finish(&req, inertia.render(&req, "Users/Index", props))
}

#[tokio::main]
async fn main() {
    let app: Router = Router::new().route("/users", get(users)).merge(health_router());
    let port = std::env::var("PORT").unwrap_or("7001".into());
    axum::serve(tokio::net::TcpListener::bind(format!("127.0.0.1:{port}")).await.unwrap(), app).await.unwrap();
}
```
```go [Go]
package main

import (
	"log"
	"net/http"
	"os"

	laneshift "github.com/dply-io/laneshift/go"
)

func main() {
	in := laneshift.NewInertia(laneshift.InertiaConfig{PublicDir: "../../public"})
	mux := http.NewServeMux()
	laneshift.MountHealth(mux, "go")
	mux.HandleFunc("GET /users", func(w http.ResponseWriter, r *http.Request) {
		req, _ := in.Request(r)
		props := laneshift.NewInertiaProps().
			Set("users", laneshift.InertiaValue([]map[string]any{{"id": 1, "name": "Ann"}}))
		in.Send(w, req, in.Render(req, "Users/Index", props))
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux))
}
```
:::

## Check it works

A browser load gets the HTML shell with the page in `data-page`; an Inertia visit (the `X-Inertia` header) gets the page as JSON. Both carry the version the client must send back.

```bash
curl -si http://127.0.0.1:8080/users | grep -iE 'x-laneshift-lane|data-page'
curl -s http://127.0.0.1:8080/users -H 'X-Inertia: true' -H 'X-Inertia-Version: 7dde271add73f61147ee4c6b38a680b0'
```

```text
X-Laneshift-Lane: rust
<script data-page="app" type="application/json">{"component":"Users\/Index","props":{"errors":{},"users":[{"id":1,"name":"Ann"}]},"url":"\/users","version":"7dde271add73f61147ee4c6b38a680b0","sharedProps":["errors"]}</script><div id="app"></div></body>
{"component":"Users\/Index","props":{"errors":{},"users":[{"id":1,"name":"Ann"}]},"url":"\/users","version":"7dde271add73f61147ee4c6b38a680b0","sharedProps":["errors"]}
```

The version is `xxh128` of `public/build/manifest.json`: `php -r 'echo hash("xxh128", file_get_contents("public/build/manifest.json"));'` prints the same string. Send a stale version on a `GET` and the lane answers `409` with an `X-Inertia-Location: <full url>` header and an empty body; the Inertia client then reloads the page. Click through to the page in your app: it loads like any other Inertia page.

::: warning Common mistakes
- **`"version":""` in the page** — the lane did not find `public/build/manifest.json`, so every visit sends the wrong version after a deploy and nothing refreshes. Check `public_dir` / `PublicDir` as seen from where the lane runs.
- **Every Inertia visit answers `409`** — the client's `X-Inertia-Version` is not the lane's version. A client without the header (such as a plain `curl -H 'X-Inertia: true'`) gets `409` once a manifest exists.
- **Flash or errors do not stick on a lane** — session writes need the `redis`, `file` or `cookie` driver. With `database` they return an error. With `cookie`, use the calls that take the response. [Session, flash and errors](#session-flash-and-errors)
- **No server-side rendering in Rust** — `render` never calls the SSR server. Use `render_ssr`. [Server-side rendering](#server-side-rendering)
- **A setting from `config/inertia.php` has no effect** — lanes do not read that file. Set the same value in `InertiaConfig`. [Settings](#settings)
:::

## Try it

Visit a page, change the asset version, and ask for only some props.

<TryIt>

<InertiaProtocol/>

</TryIt>

:::: details How it matches Laravel

A Rust or Go lane can serve [Inertia](https://inertiajs.com) pages next to Laravel. It implements the server side of the protocol the way `inertiajs/inertia-laravel` **3.8** (the version in `demo/composer.lock`) does: `Middleware::handle`, `PropsResolver`, `Response::toResponse`. Where 3.8 differs from v1/v2, the installed source wins and the old behaviour is a switch. The lane reads the same Laravel session as PHP, so `errors`, `flash` and `clear history` set by PHP show up in a lane page and the reverse.

### Protocol

| Header or status | Rule |
|---|---|
| `X-Inertia` | Any non-empty value makes it an Inertia request. The response is `200`, `application/json`, `X-Inertia: true`, body = page JSON. Without it you get the HTML shell. |
| `Vary: X-Inertia` | On every response that goes through `finish`, appended to an existing `Vary`. |
| `X-Inertia-Version` | Compared on **GET** only. A mismatch gives `409` + `X-Inertia-Location: <full url>` + `X-Inertia-Version: <current>`, empty body, and the flash data is kept. POST/PUT/PATCH/DELETE with a stale version go through. |
| `409` + `X-Inertia-Location` | Also what `Inertia::location(url)` returns for an Inertia request (external redirect). Without `X-Inertia` it is a plain `302`. |
| `302` | For `PUT`, `PATCH`, `DELETE` (and `QUERY`) an Inertia request gets `303`, so the browser follows with GET. |
| Redirect with `#fragment` | `409` + `X-Inertia-Redirect: <url>`, unless the request is a prefetch (`Purpose`, `Sec-Purpose` or `X-Moz`). |
| Empty `200` | Becomes a `302` back to `Referer` (or `/`). |
| `X-Inertia-Partial-Component`, `-Data`, `-Except` | Partial reload, only when the component equals the one being rendered. Lists are split on `,`; empty and `0` entries are dropped. |
| `X-Inertia-Reset` | Merge props listed here lose their merge metadata; scroll props also report `reset: true`. |
| `X-Inertia-Infinite-Scroll-Merge-Intent` | `prepend` makes a scroll prop prepend; anything else appends. |
| `X-Inertia-Except-Once-Props` | Keys of once props the client already has. |
| `X-Inertia-Error-Bag` | Wraps the `default` error bag as `{<name>: {...}}`. |

The page object has this key order: `component, props, url, version`, then the non-empty ones of `sharedProps, mergeProps, prependProps, deepMergeProps, matchPropsOn, deferredProps, rescuedProps, scrollProps, onceProps, liveProps`, then `preserveBigIntegers, clearHistory, encryptHistory, flash, preserveFragment`. `url` is the path plus the query, sorted by key and re-encoded as Laravel does, and a trailing slash before the `?` is kept.

### Props

| Kind | Rust | Go | First load | Partial reload |
|---|---|---|---|---|
| value | `Prop::value(json)` | `InertiaValue(v)` | sent | sent when matched by `only`/`except` |
| lazy | `Prop::lazy(f)` | `InertiaLazy(f)` | closure runs, sent | same |
| optional | `Prop::optional(f)` | `InertiaOptional(f)` | never sent | only when asked for |
| defer | `Prop::defer(f, group)` | `InertiaDefer(f, group)` | not sent, listed in `deferredProps[group]` (group `default`) | only when asked for |
| always | `Prop::always(v)` | `InertiaAlways(v)` | sent | survives filtering |
| once | `Prop::once(f)` | `InertiaOnce(f)` | sent, listed in `onceProps` | skipped when its key is in `X-Inertia-Except-Once-Props` |
| merge | `Prop::merge(v)` | `InertiaMerge(v)` | sent, listed in `mergeProps`, `prependProps`, `deepMergeProps` and `matchPropsOn` | metadata only for props kept by the filter and not in `X-Inertia-Reset` |
| object | `Prop::object([(k, Prop)])` | `InertiaObject(...)` | nested | nested paths (`stats.b`) |
| rescue | `Prop::defer_rescue(f, group)` | `InertiaDeferRescue(f, group)` | as defer | an error is logged and the prop is listed in `rescuedProps` |
| scroll | `Prop::scroll(f, meta)` | `InertiaScroll(f, meta)` | sent, listed in `scrollProps` and `mergeProps` | appends or prepends at `data` |

Merge props take `.deep_merge()`, `.prepend()`, `.append(path, match_on)`, `.match_on(k)` in Rust, and `.DeepMerge() .Prepend() .Append() .MatchOn() .Merge()` in Go. `defer`, `optional` and `lazy` can be combined with `.merge()`, and a once prop can be given its own key (`.As(key)` in Go). Dotted keys (`a.b`) are unpacked into nested objects before resolution.

Partial filtering: a path is kept when it equals or descends from an `only` path, or is an ancestor of one (`a` leads to `a.b`), and dropped when it equals or descends from an `except` path. `always` props and children of an already resolved closure bypass the filter. Page props win over shared props with the same key; shared props always include the `errors` always-prop.

### Scroll props

For `<InfiniteScroll>`. Lanes have no Laravel paginator to inspect, so you say where you are in the pages. The second argument gets the value the first one returned.

::: code-group
```rust [Rust]
use laneshift::inertia::{Prop, ScrollMeta};
use serde_json::json;

let posts = Prop::scroll(
    || json!({ "data": [1, 2], "meta": { "current_page": 1 } }),
    |_| ScrollMeta { page_name: "page".into(), previous: json!(null), next: json!(2), current: json!(1) },
);
// .wrapper("items") when the list is not under "data"; .deferred("default") to leave it out of the first load
```
```go [Go]
posts := laneshift.InertiaScroll(
	func() any { return map[string]any{"data": []int{1, 2}} },
	func(any) laneshift.InertiaScrollMeta {
		return laneshift.InertiaScrollMeta{PageName: "page", Next: 2, Current: 1}
	})
// .Wrapper("items") when the list is not under "data"; .Deferred("") to leave it out of the first load
```
:::

### Live props

The client reloads a live prop when a broadcast event arrives. Give the channel and the broadcast name of the event; lanes cannot read them from a PHP event class. The name is the class name (`App\Events\OrderShipped`) unless the event has `broadcastAs`.

::: code-group
```rust [Rust]
use laneshift::inertia::{LiveChannel, Prop};
use serde_json::json;

let orders = Prop::lazy(|| json!([]))
    .live(LiveChannel::private("orders.1"), &["OrderShipped"])
    .throttle(500);
```
```go [Go]
orders := laneshift.InertiaLazy(func() any { return []int{} }).
	Live(laneshift.InertiaPrivateChannel("orders.1"), "OrderShipped").
	Throttle(500)
```
:::

Call `live` once per channel. A live prop cannot also merge (this panics, as PHP throws). Plain, optional, defer, always and once props can all be live. `Inertia::broadcastProps`, which sends prop values inside the event itself, has no helper.

### Server-side rendering

Full page loads can be rendered by the same Node SSR server Laravel uses (the one the Inertia `start-ssr` command runs).

- Rust: set `InertiaConfig.ssr_url` to `http://127.0.0.1:13714` and call `inertia.render_ssr(&req, component, props).await` instead of `render`.
- Go: set `InertiaConfig.SSRURL`; `Render` calls it. `req.DisableSSR = true` turns it off for one request.

While `public/hot` exists (`npm run dev`) the page goes to the Vite dev server, as in Laravel. If the server is down, answers 400 or above, or sends nothing, the browser renders the page itself and the lane logs why. A custom root view gets the head tags and the rendered root from `Page.head` and `page.tag()` (Rust) or `InertiaPage.Head` and `InertiaPage.Body` (Go). The timeout is 30 seconds (`ssr_timeout`, `SSRTimeout`).

Not copied: the check that an SSR bundle file exists, `withoutSsr` path lists, `throw_on_error` and the `SsrRenderFailed` event.

### Settings

Lanes do not read `config/inertia.php`. Set these to match it:

| `config/inertia.php` | Rust `InertiaConfig` | Go `InertiaConfig` |
|---|---|---|
| `preserve_big_integers` | `preserve_big_integers` | `PreserveBigIntegers` |
| `store_previous_url` | `store_previous_url` | `StorePreviousURL` |
| `ssr.url` | `ssr_url` | `SSRURL` |
| `history.encrypt` | `encrypt_history` | `EncryptHistory` |

**Big integers.** Integers outside `±9007199254740991` in props and flash data become `{"$bigint": "..."}`, and the page says `preserveBigIntegers: true`. For one response use `req.preserve_big_integers` (Rust) or `req.PreserveBigIntegers` (Go).

**Previous URL.** An Inertia `GET` sent with `X-Requested-With: XMLHttpRequest`, not a prefetch and not a partial reload, is stored as the session's `_previous.url`, so `back()` in PHP returns there. It is written by `commit` (Rust) or `Send`/`Commit` (Go) and needs a `redis`, `file` or `cookie` session driver (with `cookie`: `commit_to` in Rust). Set `route_name` / `RouteName` to store `_previous.route` too. Lanes do not store the previous URL for full page loads, which Laravel's session middleware does.

### Version

The page `version` and the `X-Inertia-Version` comparison use one string:

- Default: `xxh128` of `public/build/manifest.json` (32 hex characters), else of `public/mix-manifest.json`, else none (an empty string, compared against the header as `""`). If `app.asset_url` is set it is `xxh128(asset_url)`. This is inertia-laravel 3.8.
- `VersionAlgo::Md5` gives the v1/v2 default. An explicit `version` string or hook in `InertiaConfig` overrides both.
- Both lanes read the manifest from `InertiaConfig.public_dir`.

### HTML shell

3.8 renders `<script data-page="app" type="application/json">PAGE</script><div id="app"></div>`, with `JSON_HEX_TAG` so `<` and `>` become `<` and `>`. `PageMode::Attribute` switches to the v1/v2 `<div id="app" data-page="HTML-ESCAPED PAGE"></div>`. The root id (`root_id`, default `app`) is configurable, and `root_view(page_json_html_safe, &Page)` replaces the whole document. All JSON follows PHP's `json_encode`: `/` becomes `\/` and non-ASCII becomes `\uXXXX` with surrogate pairs.

### Session, flash and errors

`SessionState::read` loads the Laravel session through the lane's existing session API, takes `errors`, `_old_input`, `inertia.flash_data`, `inertia.clear_history` and `inertia.preserve_fragment`, ages Laravel's flash data, and writes the payload back when something changed.

- `errors` is a PHP `ViewErrorBag`. The shared prop is `{}` when absent. The `default` bag becomes `field: first message` (arrays with `with_all_errors`). With `X-Inertia-Error-Bag: createUser` and a `default` bag it is `{createUser: {...}}`. With only named bags it is a `{bag: {...}}` map of all of them.
- `flash` and `clearHistory` are pulled from the session when a page is rendered. Redirects, location responses and a version-mismatch `409` put them back, so the next page still shows them.
- `SessionState::write_flash` (Go `WriteFlash`) writes `errors`, `_old_input` and `inertia.flash_data` and lists them in `_flash.old`. **Writes need the `redis`, `file` or `cookie` session driver.** With the database driver reads work and writes return an error.
- The `cookie` driver keeps the session in the browser, so changes go on the response. In Rust use `flash_to(&ls, &session, &mut res)` and end with `commit_to(&ls, &session, &mut res)` on every response built after `SessionState::read`. In Go use `st.WriteFlash(ctx, sessions, resp, flash)` and `st.Commit` (which `Inertia.Send` already calls). These also work with `redis` and `file`.
- The payload is rewritten in the format it was read in (PHP or JSON, wrapped or not). `errors` is written as a `ViewErrorBag` in a PHP session and as `{bag: {format, messages}}` in a JSON one, in both lanes. Other objects in a PHP session keep their private and protected markers when the payload is rewritten.

### Full examples

::: code-group
```rust [Rust]
use laneshift::inertia::{Inertia, InertiaConfig, InertiaRequest, Prop, Props};
use serde_json::json;

let inertia = Inertia::new(InertiaConfig { public_dir: Some("../../public".into()), ..Default::default() }); // version = xxh128 of public/build/manifest.json

async fn users(inertia: &Inertia, req: &InertiaRequest) -> laneshift::inertia::InertiaResponse {
    let props = Props::new()
        .set("users", Prop::lazy(|| json!([{ "id": 1, "name": "Ann" }])))
        .set("stats", Prop::optional(|| json!({ "total": 1 })))
        .set("revenue", Prop::defer(|| json!(1200), "slow"))
        .set("feed", Prop::merge(json!([1, 2, 3])))
        .set("notice", Prop::always(json!("hi")));

    inertia.render(req, "Users/Index", props)
}

// middleware tail (Middleware::handle): Vary, 409 on a stale GET, 302 -> 303, fragment redirects
let resp = inertia.finish(&req, resp);
let away = inertia.location(&req, "https://example.com/away"); // 409 + X-Inertia-Location for Inertia requests
```
```go [Go]
in := laneshift.NewInertia(laneshift.InertiaConfig{
	PublicDir: "../../public",
	// Version: "" means xxh128 of public/build/manifest.json; set VersionAlgo to Md5 for the v1/v2 default.
})

func users(req *laneshift.InertiaRequest) *laneshift.InertiaResponse {
	props := laneshift.NewInertiaProps().
		Set("users", laneshift.InertiaLazy(func() any { return []map[string]any{{"id": 1, "name": "Ann"}} })).
		Set("stats", laneshift.InertiaOptional(func() any { return map[string]any{"total": 1} })).
		Set("revenue", laneshift.InertiaDefer(func() any { return 1200 }, "slow")).
		Set("feed", laneshift.InertiaMerge([]int{1, 2, 3})).
		Set("notice", laneshift.InertiaAlways("hi"))

	return in.Finish(req, in.Render(req, "Users/Index", props))
}
```
:::

See ARCHITECTURE.md section 32.

### Not implemented

- **DevTools.** It records PHP details (source files, prop classes) to Laravel's storage and serves them from Laravel routes. There is nothing for a lane to speak to.
- `Inertia::broadcastProps` and the SSR extras listed under [Server-side rendering](#server-side-rendering).
- Session writes work only with the Redis driver.

### Tests

`scripts/inertia-fixtures.php` boots the real `inertiajs/inertia-laravel` from `demo/vendor`, runs the cases in `scripts/inertia-fixtures/cases.json`, and writes request plus real response (status, headers, body) to `tests/Fixtures/inertia/*.json`. Rust and Go load the same files and compare JSON (key-order-insensitive), headers, and for HTML the shell with the page JSON parsed back out. For SSR they also compare what was sent to the SSR server, and for the previous URL what goes in the session. The widget under Try it runs a JS port of the same rules, checked against the fixtures for the features it shows (not scroll, live or rescued props, big integers or SSR) with `node docs/.vitepress/theme/widgets/kit/inertiaEngine.check.mjs`.

### Demo

The same Vue page is served three ways, and a banner names the lane:

- `/demo/inertia/php`: Laravel with inertia-laravel
- `/demo/inertia/rust`: the Rust lane (`/lane/inertia/rust/*`)
- `/demo/inertia/go`: the Go lane (`/lane/inertia/go/*`)

Related: [Sessions, auth, CSRF](/features/sessions), [Sanctum token auth](/features/sanctum), [Rust API](/reference/rust), [Go API](/reference/go).

::::
