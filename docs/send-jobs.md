# Jobs, events and cache values

Do the [set-up](/send-work#set-up) first. The snippets come from the [full lane files](/send-work#set-up).

## Queued job

Use one queue per lane, named like the lane: `rust`, `go`. Jobs for PHP go on `default`, run by `php artisan queue:work`.

**1.** Laravel needs this class. Save it as `app/Bridge/RunLaneJob.php`:

```php [PHP]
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

Reverb wants port 8080, which the proxy has. In `.env`, set `REVERB_PORT=8081` and `REVERB_SERVER_PORT=8081`.
Then start `php artisan reverb:start`, and start `php artisan laneshift:dev` again.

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
