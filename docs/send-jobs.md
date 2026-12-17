# Jobs, events and cache values

Do the [set-up](/send-work#set-up) first. The snippets come from the [full lane files](/send-lane-files). Use this page to run work on another side without waiting for it (a job), to tell browsers something happened (an event), or to share a value (the cache).

## Queued job

Use one queue per lane, named like the lane: `rust`, `go`. Jobs for PHP go on `default`, run by `php artisan queue:work`. Each lane starts its own worker (step 4); a lane only runs jobs addressed to it.

**1.** The job class, `Laneshift\Bridge\RunLaneJob`, comes with the package. A job sent to `php` fires an event you listen for, in `AppServiceProvider::boot` (add `use Illuminate\Support\Facades\Event;`). Without a listener the job fails. After adding it, run `php artisan queue:restart` and start `queue:work` again:

```php [PHP]
Event::listen('lane-job.ping', fn (array $data) => logger('php ran ping', $data));
```

**2.** If you saved your own copy as `app/Bridge/RunLaneJob.php` earlier, it still wins over the packaged class.

**3.** Send. To reach another lane, change the lane and queue name.

::: code-group

```php [PHP]
dispatch(new \Laneshift\Bridge\RunLaneJob('rust', 'ping', ['from' => 'php']))->onQueue('rust');
```

```rust [Rust]
let queue = ls.queue().expect("queue");
// lane, then queue
queue.push_to("go", "go", "Ping", "ping", &json!({"from": "rust"}), None).await.expect("push");
queue.push_to("php", "default", "Ping", "ping", &json!({"from": "rust"}), None).await.expect("push");
```

```go [Go]
data := map[string]any{"from": "go"}
// queue, then lane
_, err := queue.PushTo(r.Context(), "rust", "rust", "Ping", "ping", data, 0)
must(err)
_, err = queue.PushTo(r.Context(), "default", "php", "Ping", "ping", data, 0)
must(err)
```

:::

**4.** Run them in the lane (the PHP side is step 1):

::: code-group

```rust [Rust]
ls.queue()?.work("rust", |job| async move {
    println!("rust ran {} {}", job.handler, job.args);
    Ok(())
}).await
```

```go [Go]
must(queue.Work(context.Background(), "go", func(ctx context.Context, job *laneshift.Job) error {
    log.Printf("go ran %s %s", job.Handler, job.Args)
    return nil
}))
```

:::

## Event

PHP, Rust and Go can send an event to **browsers**, through Laravel Reverb. Install it once:

```bash
php artisan install:broadcasting --reverb --without-node --no-interaction
```

It sets `BROADCAST_CONNECTION=reverb` and adds the `REVERB_*` keys to `.env`. Reverb wants port 8080, which the proxy has. In `.env`, change `REVERB_PORT=8080` to `REVERB_PORT=8081` and add `REVERB_SERVER_PORT=8081`.
Then start `php artisan reverb:start`, and start `php artisan laneshift:dev` again (the lanes get the Reverb keys from the export). Until the keys are there, the Go lane logs `broadcast: laneshift: broadcast needs app_id, key and secret` at start, and its `/go/broadcast` answers 503.

Laravel also needs the event. Run `php artisan make:event OrderShipped` and make `app/Events/OrderShipped.php` this:

```php [PHP]
<?php

namespace App\Events;

use Illuminate\Broadcasting\Channel;
use Illuminate\Contracts\Broadcasting\ShouldBroadcastNow;

class OrderShipped implements ShouldBroadcastNow
{
    public function __construct(public string $from = 'php') {}

    public function broadcastOn(): array
    {
        return [new Channel('orders')];
    }

    public function broadcastAs(): string
    {
        return 'shipped';
    }
}
```

::: code-group

```php [PHP]
broadcast(new \App\Events\OrderShipped);
```

```rust [Rust]
ls.broadcast().event(&["orders"], "shipped", &json!({"from": "rust"}), None).await.expect("broadcast");
```

```go [Go]
events, err := laneshift.NewBroadcast(cfg)
must(err)
must(events.Event(r.Context(), []string{"orders"}, "shipped", map[string]any{"from": "go"}, ""))
```

:::

A browser listening on the `orders` channel gets `shipped`.

## Cache value

Everyone reads everyone's keys. Stick to strings and numbers.

::: code-group

```php [PHP]
Cache::put('from-php', 'hello from php', 600);
Cache::get('from-rust');
```

```rust [Rust]
let cache = ls.cache().expect("cache");
cache.put("from-rust", &Value::str("hello from rust"), Duration::from_secs(600)).await.expect("put");
cache.get("from-php").await.expect("get");
```

```go [Go]
must(cache.Put(r.Context(), "from-go", "hello from go", 10*time.Minute))
v, ok, err := cache.Get(r.Context(), "from-php")
```

:::

A number written by PHP (`Cache::put('number', 42, 600)`) reads back as a number in both lanes. Rust's `Value` prints as bytes with `{:?}`: use `.to_json()`, or `.as_str()` for text.

## Check it works {#check-it-works}

With the [lane files](/send-lane-files) running (`laneshift:dev` and `queue:work`), log in first (`curl -s -c jar http://127.0.0.1:8080/php/login`), then:

```bash
curl -s -b jar http://127.0.0.1:8080/php/jobs      # PHP sends one job to the rust queue and one to the go queue
curl -s -b jar http://127.0.0.1:8080/rust/jobs     # Rust sends to Go and to PHP
curl -s -b jar http://127.0.0.1:8080/go/jobs       # Go sends to Rust and to PHP
```

Each prints `queued`. The lane workers print in the `laneshift:dev` log, and the PHP worker in its own terminal:

```text
[go] 2026/12/17 07:43:03 go ran ping {"from":"php"}
[rust] rust ran ping {"from":"php"}
 2026-12-17 14:43:35 Ping .. RUNNING
 2026-12-17 14:43:35 Ping .. 12.48ms DONE
```

The PHP listener writes `php ran ping {"from":"rust"}` to `storage/logs/laravel.log`.

Events: install Reverb and start it, then watch the `orders` channel the way a browser does. Save this as `listen.mjs` and run `node listen.mjs <REVERB_APP_KEY from .env> orders`. It uses Node's built-in `WebSocket` (Node 22 or newer):

```js
const [key, channel] = process.argv.slice(2)
const ws = new WebSocket(`ws://127.0.0.1:8081/app/${key}?protocol=7&client=js&version=8.0.0`)
ws.onmessage = (m) => {
  const d = JSON.parse(m.data)
  if (d.event === 'pusher:connection_established') ws.send(JSON.stringify({ event: 'pusher:subscribe', data: { channel } }))
  else console.log(d.event, d.channel ?? '', d.data)
}
```

Then call `/php/broadcast`, `/rust/broadcast` and `/go/broadcast`. The listener prints:

```text
pusher_internal:subscription_succeeded orders {}
shipped orders {"from":"php"}
shipped orders {"from":"rust"}
shipped orders {"from":"go"}
```

Cache: `curl -s http://127.0.0.1:8080/php/cache-put`, then `/rust/cache-put`, `/go/cache-put`, then `/php/cache-get` (`["hello from rust","hello from go"]`), `/rust/cache-get` and `/go/cache-get`:

```text
from-php: "hello from php"
from-go: "hello from go"
from-rust: "hello from rust"
number: 42
```

::: warning Common mistakes
- **A job sent to `php` shows in `php artisan queue:failed`** — the log says `RunLaneJob: nothing listens for lane-job.ping`. Add the listener from step 1, run `php artisan queue:restart`, start `queue:work` again, and send it again (`php artisan queue:retry all`).
- **A job to a lane stays in Redis** — that lane's worker is not running. A job sent to a queue nobody reads fails nothing and waits.
- **`/go/broadcast` answers 503, or the Go lane logged `broadcast: laneshift: broadcast needs app_id, key and secret`** — Reverb is not installed, or the export is older than the Reverb keys. Run `php artisan laneshift:export-config` and restart the lane.
- **The event never reaches the browser** — Reverb is not running (`php artisan reverb:start`), it shares port 8080 with the proxy, or the channel name or event name differs: the lane's name must equal `broadcastAs()` in PHP.
- **A cache value is `none`/null from the other side** — the prefixes differ. Set `CACHE_PREFIX` and `REDIS_PREFIX` as in the [set-up](/send-work#set-up) and run `php artisan laneshift:export-config`.
- Limits: [Limits](/reference/limits#send-work).
:::
