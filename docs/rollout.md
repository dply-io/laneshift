# Roll out

Move a route in steps: compare the answers, send a small share, then all of it.

Start with a read-only `GET` route. Move writes last, and check CSRF on them ([Login](/login#writes-need-a-csrf-check)).

## Shadow

Shadow runs your lane on real traffic and sends a sample of `GET` and `HEAD` requests to your app too, then compares status and body. Visitors only see the lane's answer.

<div data-for-app="laravel">

<div data-for-lane="rust">

```php
// config/laneshift.php, in 'routes'; then: php artisan laneshift:export-config
['path' => '/reports/*', 'lane' => 'rust', 'shadow' => true],
```

</div>

<div data-for-lane="go">

```php
// config/laneshift.php, in 'routes'; then: php artisan laneshift:export-config
['path' => '/reports/*', 'lane' => 'go', 'shadow' => true],
```

</div>

</div>

<div data-for-app="rails">

<div data-for-lane="rust">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/reports/*", :rust, shadow: true
```

</div>

<div data-for-lane="go">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/reports/*", :go, shadow: true
```

</div>

<div data-for-lane="php">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/reports/*", :php, shadow: true
```

</div>

<div data-for-lane="node">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/reports/*", :node, shadow: true
```

</div>

</div>

<div data-for-app="adonis">

<div data-for-lane="rust">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/reports/*', lane: 'rust', shadow: true },
```

</div>

<div data-for-lane="go">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/reports/*', lane: 'go', shadow: true },
```

</div>

<div data-for-lane="php">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/reports/*', lane: 'php', shadow: true },
```

</div>

</div>

Say where to write the results (set `sample` to `1.0` while testing):

<div data-for-app="laravel">

```php
// config/laneshift.php
'shadow' => ['sample' => 0.1, 'report' => storage_path('laneshift/shadow.jsonl')],
```

**Check:** send a few requests, then run `php artisan laneshift:shadow:report`.

</div>

<div data-for-app="rails">

```ruby
# inside Laneshift.configure
c.shadow = { sample: 0.1, report: Rails.root.join("storage/laneshift/shadow.jsonl").to_s }
```

**Check:** send a few requests. Each line of `storage/laneshift/shadow.jsonl` has `status_match` and `body_match`.

</div>

<div data-for-app="adonis">

```ts
// config/laneshift.ts; the path is relative to where the proxy runs
shadow: { sample: 0.1, report: 'tmp/laneshift/shadow.jsonl' },
```

**Check:** send a few requests. Each line of `tmp/laneshift/shadow.jsonl` has `status_match` and `body_match`.

</div>

## Canary

A canary keeps the route on your app and sends a percentage of requests to the lane. If the lane's error rate passes the limit, the proxy sets the percentage back to 0.

<div data-for-app="laravel">

<div data-for-lane="rust">

```php
['path' => '/reports/*', 'lane' => 'php', 'canary' => [
    'percent' => 10, 'lane' => 'rust', 'sticky' => 'session',   // session | ip | none
    'rollback' => ['max_error_rate' => 0.05, 'min_requests' => 50, 'window_seconds' => 60],
]],
```

</div>

<div data-for-lane="go">

```php
['path' => '/reports/*', 'lane' => 'php', 'canary' => [
    'percent' => 10, 'lane' => 'go', 'sticky' => 'session',   // session | ip | none
    'rollback' => ['max_error_rate' => 0.05, 'min_requests' => 50, 'window_seconds' => 60],
]],
```

</div>

Export, and start the proxy with the same `REDIS_URL` as Laravel to change the share live:

```bash
php artisan laneshift:canary set '/reports/*' 50
php artisan laneshift:canary list
php artisan laneshift:canary promote '/reports/*'    # 100%; then change the route's lane
php artisan laneshift:canary rollback '/reports/*'   # 0% now
```

</div>

<div data-for-app="rails">

<div data-for-lane="rust">

```ruby
c.route "/reports/*", :rails, canary: { percent: 10, lane: "rust", sticky: "ip",
  rollback: { max_error_rate: 0.05, min_requests: 50, window_seconds: 60 } }
```

</div>

<div data-for-lane="go">

```ruby
c.route "/reports/*", :rails, canary: { percent: 10, lane: "go", sticky: "ip",
  rollback: { max_error_rate: 0.05, min_requests: 50, window_seconds: 60 } }
```

</div>

<div data-for-lane="php">

```ruby
c.route "/reports/*", :rails, canary: { percent: 10, lane: "php", sticky: "ip",
  rollback: { max_error_rate: 0.05, min_requests: 50, window_seconds: 60 } }
```

</div>

<div data-for-lane="node">

```ruby
c.route "/reports/*", :rails, canary: { percent: 10, lane: "node", sticky: "ip",
  rollback: { max_error_rate: 0.05, min_requests: 50, window_seconds: 60 } }
```

</div>

To change the share, edit `percent` and export again.

</div>

<div data-for-app="adonis">

<div data-for-lane="rust">

```ts
{ path: '/reports/*', lane: 'node', canary: { percent: 10, lane: 'rust', sticky: 'session',
  rollback: { max_error_rate: 0.05, min_requests: 50, window_seconds: 60 } } },
```

</div>

<div data-for-lane="go">

```ts
{ path: '/reports/*', lane: 'node', canary: { percent: 10, lane: 'go', sticky: 'session',
  rollback: { max_error_rate: 0.05, min_requests: 50, window_seconds: 60 } } },
```

</div>

<div data-for-lane="php">

```ts
{ path: '/reports/*', lane: 'node', canary: { percent: 10, lane: 'php', sticky: 'session',
  rollback: { max_error_rate: 0.05, min_requests: 50, window_seconds: 60 } } },
```

</div>

To change the share, edit `percent` and export again.

</div>

**Check:** set the percentage to 100 and call the route. The response says `X-Laneshift-Canary: canary`.

<div data-for-app="laravel adonis">

## Send everything else to a lane

By default an unlisted path goes to your app. `fallback_lane` sends it to a lane instead. Pin what only your app can answer. A lane answers 404 for a path it does not know, so move this only when the lane covers your pages.

<div data-for-app="laravel">

<div data-for-lane="rust">

```php
// config/laneshift.php
'fallback_lane'     => 'rust',
'fallback_failover' => 'php',   // optional: retry a failed GET or HEAD on PHP
'routes' => [
    ['path' => '/admin*', 'lane' => 'php'],
    ['path' => '/*', 'lane' => 'php', 'methods' => ['POST', 'PUT', 'PATCH', 'DELETE']],
],
```

</div>

<div data-for-lane="go">

```php
// config/laneshift.php
'fallback_lane'     => 'go',
'fallback_failover' => 'php',   // optional: retry a failed GET or HEAD on PHP
'routes' => [
    ['path' => '/admin*', 'lane' => 'php'],
    ['path' => '/*', 'lane' => 'php', 'methods' => ['POST', 'PUT', 'PATCH', 'DELETE']],
],
```

</div>

Change it live with `php artisan laneshift:fallback rust|go|php`, or `--clear` to go back to the config. **Check:** `php artisan laneshift:fallback status`.

</div>

<div data-for-app="adonis">

<div data-for-lane="rust">

```ts
fallback_lane: 'rust',
routes: [{ path: '/admin*', lane: 'node' }],
```

</div>

<div data-for-lane="go">

```ts
fallback_lane: 'go',
routes: [{ path: '/admin*', lane: 'node' }],
```

</div>

<div data-for-lane="php">

```ts
fallback_lane: 'php',
routes: [{ path: '/admin*', lane: 'node' }],
```

</div>

**Check:** an unlisted path answers with your lane in `X-Laneshift-Lane`.

</div>

</div>

<div data-for-app="laravel">

## Feature flags

One flag, read by PHP and the lane. Flags need a Redis cache store.

```bash
php artisan laneshift:flags set new-checkout 25    # on, off or a percentage
php artisan laneshift:flags list
```

```php
app(\Laneshift\Flags::class)->enabled('new-checkout', user: $request->user()?->id);
```

<div data-for-lane="rust">

In a `make:lane` project:

```rust
let on = laneshift::flag_enabled(&cfg, "new-checkout", "42").unwrap_or(false);
```

</div>

<div data-for-lane="go">

```go
features := laneshift.NewFeatures(cache, "go")
on := features.Enabled(r.Context(), "new-checkout", laneshift.Who{UserID: "42"})
```

</div>

**Check:** `php artisan laneshift:flags set new-checkout on` turns it on in both.

</div>
