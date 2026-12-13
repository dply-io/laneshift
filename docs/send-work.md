# Send work

Hand something from your app to your lane, or back.

## Web request

Call the **proxy**, not the other server: the route map picks who answers. Send the `Cookie` header on, or the other side sees a guest.

From your app to the lane:

<div data-for-app="laravel">

```php
$reply = Http::withHeaders(['Cookie' => $request->header('Cookie', '')])
    ->get('http://127.0.0.1:8080/hello')->body();
```

</div>

<div data-for-app="rails">

```ruby
# in a controller, after require "net/http"
body = Net::HTTP.get(URI("http://127.0.0.1:8080/hello"), { "Cookie" => request.headers["Cookie"].to_s })
```

</div>

<div data-for-app="adonis">

```ts
const reply = await fetch('http://127.0.0.1:8080/hello', {
  headers: { cookie: request.header('cookie') ?? '' },
})
```

</div>

From the lane to your app:

<div data-for-lane="rust">

```rust
// cargo add reqwest --no-default-features
let cookie = headers.get("cookie").and_then(|v| v.to_str().ok()).unwrap_or("");
let body = reqwest::Client::new()
    .get("http://127.0.0.1:8080/")
    .header("cookie", cookie)
    .send().await.expect("send")
    .text().await.expect("body");
```

</div>

<div data-for-lane="go">

```go
req, err := http.NewRequest("GET", "http://127.0.0.1:8080/", nil)
must(err)
req.Header.Set("Cookie", r.Header.Get("Cookie"))
res, err := http.DefaultClient.Do(req)
must(err)
defer res.Body.Close()
body, _ := io.ReadAll(res.Body)
```

</div>

<div data-for-lane="php">

```php
$body = file_get_contents('http://127.0.0.1:8080/', false, stream_context_create([
    'http' => ['header' => 'Cookie: '.($_SERVER['HTTP_COOKIE'] ?? '')],
]));
```

</div>

<div data-for-lane="node">

```js
const reply = await fetch('http://127.0.0.1:8080/', {
  headers: { cookie: req.headers.cookie ?? '' },
})
```

</div>

**Check:** the response header `X-Laneshift-Lane` of each call names who answered.

<div data-for-app="rails adonis">

## Jobs and events

Queued jobs and browser events are not shared between this app and a lane. Use a web request, or the [shared cache](/data#cache-and-locks).

</div>

<div data-for-app="laravel">

## Queued job

Your queue must use Redis. Give the lane its own queue, named like the lane.

**1.** Laravel needs this class, as `app/Bridge/RunLaneJob.php`. The lanes look for exactly this name:

```php
<?php

namespace Laneshift\Bridge;

use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

class RunLaneJob implements ShouldQueue
{
    use Queueable;

    public array $args;

    public function __construct(public string $lane, public string $handler, public array $payload = [])
    {
        $this->args = $payload;
    }

    public function handle(): void
    {
        if ($this->lane !== 'php') {
            $this->release(5);

            return;
        }
        // Go fills $payload, Rust fills $args
        logger("php ran {$this->handler}", $this->payload ?? $this->args);
    }
}
```

**2.** Add `"Laneshift\\Bridge\\": "app/Bridge/"` to `autoload.psr-4` in `composer.json`, then run `composer dump-autoload`.

**3.** Send a job to the lane:

<div data-for-lane="rust">

```php
dispatch(new \Laneshift\Bridge\RunLaneJob('rust', 'ping', ['from' => 'php']))->onQueue('rust');
```

</div>

<div data-for-lane="go">

```php
dispatch(new \Laneshift\Bridge\RunLaneJob('go', 'ping', ['from' => 'php']))->onQueue('go');
```

</div>

**4.** Run it in the lane:

<div data-for-lane="rust">

```rust
ls.queue()?.work("rust", |job| async move {
    println!("rust ran {} {}", job.handler, job.args);
    Ok(())
}).await
```

</div>

<div data-for-lane="go">

```go
must(queue.Work(context.Background(), "go", func(ctx context.Context, job *laneshift.Job) error {
    log.Printf("go ran %s %s", job.Handler, job.Args)
    return nil
}))
```

</div>

To send from the lane back to PHP, push to the `default` queue and run `php artisan queue:work`:

<div data-for-lane="rust">

```rust
ls.queue()?.push_to("php", "default", "Ping", "ping", &json!({"from": "rust"}), None).await?;
```

</div>

<div data-for-lane="go">

```go
_, err := queue.PushTo(ctx, "default", "php", "Ping", "ping", data, 0)
```

</div>

**Check:** your handler logs the job once. A job that keeps failing shows up in `php artisan queue:failed`.

</div>

<div data-for-app="laravel">

## Event

A lane can send an event to **browsers** through Laravel Reverb or Pusher.

```bash
php artisan install:broadcasting --reverb --without-node --no-interaction
```

Reverb wants port 8080, which the proxy has: set `REVERB_PORT=8081` and `REVERB_SERVER_PORT=8081` in `.env`. Run `php artisan reverb:start`, then start `php artisan laneshift:dev` again.

<div data-for-lane="rust">

```rust
ls.broadcast().event(&["orders"], "shipped", &json!({"id": 7}), None).await?;
```

</div>

<div data-for-lane="go">

```go
events, err := laneshift.NewBroadcast(cfg)
must(err)
must(events.Event(ctx, []string{"orders"}, "shipped", map[string]any{"id": 7}, ""))
```

</div>

**Check:** a browser listening with `Echo.channel('orders').listen('.shipped', ...)` receives it. For private channels, see [`auth` in the APIs](/reference/rust).

</div>

For cache values, see [Data](/data#cache-and-locks). For the logged-in user, see [Login](/login).
