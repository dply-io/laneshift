# Route map

List the routes you want Rust or Go to serve; PHP keeps the rest.

::: info At a glance
- **Does:** names which routes Rust or Go serve, while PHP keeps all the others.
- **Need it when:** you are ready to move your first route, or the next one.
- **Start with:** list the routes in `config/laneshift.php`, then `php artisan laneshift:export-config`.
:::

## Do this

::: code-group
```php [PHP]
// config/laneshift.php
return [
  'lanes' => [
    'rust' => ['url' => 'http://127.0.0.1:7001'],
    'go'   => ['url' => 'http://127.0.0.1:7002'],
  ],
  'routes' => [
    ['path' => '/search*',  'lane' => 'rust'],
    ['path' => '/export/*', 'lane' => 'go', 'methods' => ['GET', 'POST']],
  ],
];

// then: php artisan laneshift:export-config
```
```rust [Rust]
let cfg = laneshift::Config::load("storage/laneshift/config.json")?;
```
```go [Go]
cfg, err := laneshift.LoadConfig("storage/laneshift/config.json")
```
:::

## Check it works

With `php artisan laneshift:dev` running:

```bash
curl -s -D - -o /dev/null "http://127.0.0.1:8080/search?q=a"
```

The response says `X-Laneshift-Lane: rust`:

```text
HTTP/1.1 200 OK
Content-Type: application/json
X-Laneshift-Lane: rust
```

::: warning Common mistakes
- **The route map is rejected** — a route's `lane` must be `rust` or `go` and exist under `lanes`. [Route map](#a-fuller-config)
- **`/api*` also matches `/apiary`** — glob `*` crosses `/`. Use `/api/*`. [Compatibility](/compatibility#other)
:::

## Try it

Edit the rules, type a path and see which lane takes it.

<TryIt>

<RouteMapPlayground/>

</TryIt>

:::: details How it matches Laravel

One PHP file decides which lane serves each path.

### A fuller config

```php
// config/laneshift.php
return [
  'lanes' => [
    'rust' => ['url' => 'http://127.0.0.1:7001'],
    'go'   => ['url' => 'http://127.0.0.1:7002'],
  ],
  'routes' => [
    ['path' => '/search*',  'lane' => 'rust'],
    ['path' => '/export/*', 'lane' => 'go', 'methods' => ['GET', 'POST']],
    ['path' => '/api/v2/*', 'lane' => 'rust', 'shadow' => true],
  ],
  'shadow' => ['sample' => 0.1, 'report' => storage_path('laneshift/shadow.jsonl')],
];
```

| Key | Meaning |
|---|---|
| `path` | Glob. `*` matches any characters including `/`. Everything else is literal. |
| `lane` | `rust` or `go` (must exist under `lanes`). |
| `methods` | Optional. Omitted means any method. `GET` also matches `HEAD`, so a `GET` lane route must answer `HEAD`. |
| `shadow` | Optional. See [Shadow requests](/features/shadow#shadow-requests). |
| `rate_limit` | Optional `['max' => 60, 'window' => 60, 'name' => 'api']`, enforced by the proxy. A top-level `rate_limit` (`redis`, `prefix`, `default`) sets the Redis connection and a default. See [Shared rate limiting](/features/rate-limit#at-the-edge-in-the-proxy). |

First match wins, PHP is the fallback. Put narrow rules above broad ones. Any other key, or Laravel's `{id}` syntax in a path, is refused by `export-config`.

### Export for the lanes

```bash
php artisan laneshift:export-config   # writes storage/laneshift/config.json
```

```php
use Laneshift\RouteMap;

$map = RouteMap::fromConfig(config('laneshift'))->assertValid();   // throws on a bad config
```

::::
