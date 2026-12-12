# Health contract

Give each lane one health URL, so you can see when a lane is down.

## Do this

::: code-group
```php [PHP]
// nothing to add: the package registers the route for PHP
```
```rust [Rust]
let app = Router::new()
    .route("/__laneshift/health", get(|| async { Json(json!({"ok": true, "lane": "rust"})) }));
```
```go [Go]
mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
    json.NewEncoder(w).Encode(map[string]any{"ok": true, "lane": "go"})
})
```
:::

## Check it works

```bash
curl -i http://127.0.0.1:8080/__laneshift/health
```

The proxy asks every lane. You get `503` if any lane is down.

:::: details How it matches Laravel

Every lane, in any language, serves:

```
GET /__laneshift/health  →  200 {"ok":true,"lane":"rust"}
```

`laneshift:doctor` calls it for each lane in the route map, and the proxy aggregates them at its own `/__laneshift/health` (503 if any is down).

On the PHP side the package registers this route and answers `{"ok":true,"lane":"php","maintenance":false}`, also during `artisan down`. To replace it, define the same route in your app, or set `'health_route' => false` in `config/laneshift.php`.

::::
