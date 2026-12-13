# Move a route

One line in a config file says which paths your lane answers.

<div data-for-app="laravel">

<div data-for-lane="rust">

```php
// config/laneshift.php, in 'routes'; then: php artisan laneshift:export-config
['path' => '/reports/*', 'lane' => 'rust'],
```

</div>

<div data-for-lane="go">

```php
// config/laneshift.php, in 'routes'; then: php artisan laneshift:export-config
['path' => '/reports/*', 'lane' => 'go'],
```

</div>

</div>

<div data-for-app="rails">

<div data-for-lane="rust">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/reports/*", :rust
```

</div>

<div data-for-lane="go">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/reports/*", :go
```

</div>

<div data-for-lane="php">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/reports/*", :php
```

</div>

<div data-for-lane="node">

```ruby
# config/initializers/laneshift.rb; then: bin/rails laneshift:export
c.route "/reports/*", :node
```

</div>

</div>

<div data-for-app="adonis">

<div data-for-lane="rust">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/reports/*', lane: 'rust' },
```

</div>

<div data-for-lane="go">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/reports/*', lane: 'go' },
```

</div>

<div data-for-lane="php">

```ts
// config/laneshift.ts, in routes; then: node ace laneshift:export-config
{ path: '/reports/*', lane: 'php' },
```

</div>

</div>

- The first matching rule wins. A path no rule matches goes to your app.
- `*` matches anything, `/` included: `/api*` also matches `/apiary`.
- A rule with no `methods` matches every method.
- To move a route back, delete its line. Nothing else changes.

**Check:** `curl -i http://127.0.0.1:8080/reports/x` names the lane in `X-Laneshift-Lane`.

## Write the route in the lane

The proxy forwards the request unchanged, so the lane answers the same path. Your app's middleware does not run: check the user ([Login](/login)), permissions and limits ([Rate limit](/operate#rate-limit)) in the lane. Every lane should also answer [`/__laneshift/health`](/operate#health).

<div data-for-app="laravel">

## Start a lane

Create a named lane with health, maintenance mode, a feature flag and your models already wired:

<div data-for-lane="rust">

```bash
php artisan laneshift:make:lane rust reports --route='/reports/*'
```

</div>

<div data-for-lane="go">

```bash
php artisan laneshift:make:lane go reports --route='/reports/*'
```

</div>

Not sure which route to move first? This ranks the routes PHP still serves by how safe and useful they are to move. It is a rough guess, not a verdict:

```bash
php artisan laneshift:suggest --limit=10
```

</div>

## Streaming

Server-sent events and WebSockets pass through the proxy with no extra setting. Route the path like any other. A stream silent for five minutes is closed, so send a keep-alive (`--stream-idle-timeout`).
