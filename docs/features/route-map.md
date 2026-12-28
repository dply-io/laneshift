# Route map

List the routes you want Rust or Go to serve; PHP keeps the rest.

::: info At a glance
- **Does:** names which routes Rust or Go serve, while PHP keeps all the others.
- **Need it when:** you are ready to move your first route, or the next one.
- **Start with:** list the routes in `config/laneshift.php`, then `php artisan laneshift:export-config`.
:::

## Set it up in 5 minutes

You need the starter lanes (`php artisan laneshift:install`, see [New lanes](/features/make-lane)).

1. Preview, which writes nothing: `php artisan laneshift:add route-map --dry-run`
2. Apply it: `php artisan laneshift:add route-map`. It adds one rule to `routes` in `config/laneshift.php` and runs `laneshift:export-config`:

   ```text
   ['path' => '/lane-demo/route-map/*', 'lane' => 'rust']
   ```

   The path is a demo one, so none of your pages moves. Use `--route=/search*` for a real path and `--lane=go` (a folder under `lanes/`) for another lane.
3. Check it: `php artisan laneshift:routes` prints

   ```text
   +---+------------------------+---------+------+---------+--------+
   | # | path                   | methods | lane | options | source |
   +---+------------------------+---------+------+---------+--------+
   | 1 | /lane-demo/route-map/* | *       | rust |         | config |
   +---+------------------------+---------+------+---------+--------+
   ```

   Then run `php artisan laneshift:dev` and open `http://127.0.0.1:8080/lane-demo/route-map/x`. The starter lane answers `Hello from Rust! path=/lane-demo/route-map/x`.
4. Undo: delete that line from `routes` and run `php artisan laneshift:export-config`.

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
``````rust [Rust]
let cfg = laneshift::Config::load("storage/laneshift/config.json")?;
```
```go [Go]
cfg, err := laneshift.LoadConfig("storage/laneshift/config.json")
```
:::

Only the PHP file is edited. The export writes the JSON that the proxy and the Rust and Go lanes read (the lanes use it for session, Redis and cache settings; they do not route with it):

```text
Wrote /path/to/shop/storage/laneshift/config.json
```

`laneshift:dev` and `laneshift:compose` export again by themselves; with a proxy you started by hand, re-run the export after every edit (the proxy reloads the file on its own).

## Check it works

With `php artisan laneshift:dev` running:

```bash
curl -s -D - -o /dev/null "http://127.0.0.1:8080/search?q=a"
```

The response says `X-Laneshift-Lane: rust` (the `Content-Type` is whatever your lane sends; the starter lane sends `text/plain`):

```text
HTTP/1.1 200 OK
Content-Length: 30
Content-Type: text/plain
Server-Timing: lane;desc="rust"
X-Laneshift-Lane: rust
```

A path no rule matches goes to PHP and says `X-Laneshift-Lane: php`. When two rules could match, the first in the file wins.

::: warning Common mistakes
- **The route map is rejected** — a route's `lane` must be `rust` or `go` and exist under `lanes`. [Route map](#a-fuller-config) `export-config`, `dev`, `proxy` and `doctor` print the reason and stop:
  ```text
  routes.2.path: {id} is Laravel route syntax and matches literally here; use * instead
  routes.2.lane: 'node' is not a configured lane
  ```
- **Still answered by PHP after an edit** — the JSON is stale. Re-run `php artisan laneshift:export-config` (`doctor` says `✘ exported config.json in sync — stale or missing`).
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

To see which Laravel code the moved routes no longer need, run [`laneshift:retire`](/features/retire).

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
