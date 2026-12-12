# Shadow requests

Compare your Rust or Go route with PHP on real traffic, to find differences before they matter.

## Do this

::: code-group
```php [PHP]
// config/laneshift.php
['path' => '/api/v2/*', 'lane' => 'rust', 'shadow' => true],   // in 'routes'
'shadow' => ['sample' => 0.1, 'report' => storage_path('laneshift/shadow.jsonl')],

// then: php artisan laneshift:export-config
```
```rust [Rust]
// Nothing to add: respond deterministically. Avoid timestamps/random ids
// in JSON, or the diff will flag them.
```
```go [Go]
// Same: keep output deterministic so mismatches mean something.
```
:::

## Check it works

Send a few `GET` requests (set `sample` to `1.0` while testing, then export again), then:

```bash
php artisan laneshift:shadow:report
```

It shows each route's mismatches and timings.

## Try it

<ShadowDiffLab/>

:::: details How it matches Laravel

Before cutting a route over, run the new lane and PHP side by side and compare. PHP's answer is the reference; no PHP code changes.

For a route with `shadow: true`, the proxy answers from the configured lane as usual. For a sampled fraction of requests (default `0.1`), **GET and HEAD only**, it also replays the request to PHP and compares:

- status code
- body, after normalization (gzip decoded, JSON keys sorted); bodies over 1 MiB are not diffed
- latency of both sides

Each comparison appends one JSON line to the report file with timestamp, request id, method, path, route, both sides' status and ms, `status_match` and `body_match`.

The user never sees the shadow response. Because only safe methods are replayed, there are no duplicated writes.

```bash
php artisan laneshift:shadow:report              # summary: match rate, slow routes, mismatches
```

::::
