# Cache, locks and queues

Share cached values and locks between PHP, Rust and Go, and hand slow work to a Rust or Go worker through your Redis queue.

First: [Before you start](/quick-start#before-you-start) (shared keys and the export).

::: info At a glance
- **Does:** lets PHP, Rust and Go read the same cached values and locks, and pass jobs through your Redis queue.
- **Need it when:** a lane must see what PHP cached, or slow work should leave PHP.
- **Start with:** `Cache::put('report:42', $data, 600)`, see [Cache and locks](#cache-and-locks).
:::

## Do this

### Cache and locks

::: code-group
```php [PHP]
Cache::put('report:42', $data, 600);
Cache::lock('export:42', 30)->get(function () { /* ... */ });
```
```rust [Rust]
use laneshift::{Laneshift, Lock, Value};
use std::time::Duration;

async fn demo(ls: &Laneshift) -> laneshift::Result<()> {
    let cache = ls.cache()?;   // prefix = redis.prefix + cache.prefix from the config
    cache.put("report:42", &Value::str("payload"), Duration::from_secs(600)).await?;
    let v = cache.remember("report:42", Duration::from_secs(600), || async { Value::str("computed") }).await?;

    if let Some(guard) = Lock::acquire(&cache, "export:42", Duration::from_secs(30)).await? {
        // work; release compares the owner token so it never frees someone else's lock
        guard.release().await?;
    }
    let _ = v;
    Ok(())
}
```
```go [Go]
import (
	"context"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

func demo(ctx context.Context, cache *laneshift.Cache) error {
	// cache := laneshift.NewCacheFromConfig(rdb, cfg)   // prefix from cache.prefix or CACHE_PREFIX
	if err := cache.Put(ctx, "report:42", "payload", 10*time.Minute); err != nil {
		return err
	}
	if _, err := cache.Remember(ctx, "report:42", 10*time.Minute, func() (any, error) { return "computed", nil }); err != nil {
		return err
	}
	_, err := cache.WithLock(ctx, "export:42", 30*time.Second, func() error {
		return nil // work; the lock is released afterwards, only by its owner
	})
	return err
}
```
:::

Laravel's cache store must be Redis.

::::: details Other options

### Queue bridge

<ArtHero icon="queue" />

::: code-group
```php [PHP]
// send a job to a lane; the class comes with the package
dispatch(new \Laneshift\Bridge\RunLaneJob(lane: 'rust', handler: 'resize_image', payload: ['id' => 7]))
    ->onQueue('lanes');   // lane: 'go' for a Go worker
```
```rust [Rust]
use laneshift::Laneshift;
use serde_json::json;

async fn jobs(ls: &Laneshift) -> laneshift::Result<()> {
    let queue = ls.queue()?;   // this lane is "rust"; needs database.url for failed_jobs
    queue.push("lanes", "ResizeImage", "resize_image", &json!({"id": 7}), None).await?;

    queue.work("lanes", |job| async move {
        match job.args["id"].as_i64() {
            Some(_id) => Ok(()),   // resize(_id).await
            None => Err("missing id".to_string()),
        }
    }).await
}
```
```go [Go]
import (
	"context"
	"errors"

	laneshift "github.com/dply-io/laneshift/go"
)

func jobs(ctx context.Context, q *laneshift.Queue) error {
	// q := laneshift.NewQueue(cfg, rdb, db, "go")
	if _, err := q.Push(ctx, "lanes", "ResizeImage", "resize_image", map[string]any{"id": 7}, 0); err != nil {
		return err
	}
	return q.Work(ctx, "lanes", func(ctx context.Context, job *laneshift.Job) error {
		var args struct{ ID int }
		if err := job.Decode(&args); err != nil {
			return err
		}
		if args.ID == 0 {
			return errors.New("missing id")
		}
		return nil // resize(args.ID)
	})
}
```
:::

Laravel's queue must use Redis. Give lane jobs their own queue (`lanes` here) that your PHP workers do not read. Start the worker with the same `REDIS_PREFIX` as Laravel, plus `DATABASE_URL` for `failed_jobs`.

Lane workers follow `queue:work`: they honour the job's tries, `backoff` and `retryUntil`, and take no job while the queue is paused or the app is down. To work anyway, set `queue.Force = true` (Go) or call `.force()` (Rust).

A `put` with a ttl of zero removes the key, as in Laravel. Use `forever` (Go `Forever`) to keep a value.

:::::

## Check it works

Cache: run your lane code, then read the same key from PHP:

```bash
php artisan tinker --execute="dump(Cache::get('report:42'));"
```

You see what the lane wrote. `null` usually means the prefixes differ, or `export-config` has not run.

Queue: start your lane worker, then dispatch from PHP. Your handler runs once. A job that keeps failing shows up in:

```bash
php artisan queue:failed
```

::: warning Common mistakes
- **Cache or queue calls fail from a lane** — Laravel's cache store and queue must both be Redis. Switch them. [Limits](/reference/limits#cache-locks-and-queues)
- **Lane jobs never run, or a plain `queue:work` chokes on them** — give lane jobs their own queue and run a lane worker for it. [Queue bridge](#queue-bridge)
:::

## Try it

Race three lanes for one lock and follow a job through the queue.

<TryIt>

<CacheLockRace/>

<QueueBridgeFlow/>

</TryIt>

:::: details How it matches Laravel

### Cache keys and locks

Lanes use the same Redis keys as Laravel: `<cache_prefix><key>`. Values are PHP-serialized (or raw integers), so PHP can read what a lane wrote and the reverse.

Locks follow Laravel's `RedisLock`: key `<prefix><name>` holding an owner token, acquired with `SET NX PX`, released by a compare-and-delete Lua script so one holder can never release another's lock.

Set the prefix to your Laravel `cache.prefix` value (default is `<app-name>-cache-`).

### Queue keys and payloads

Lanes push and consume jobs in Laravel's Redis queue format:

| Key | Contents |
|---|---|
| `queues:<name>` | list of ready jobs |
| `queues:<name>:delayed` | zset of delayed jobs |
| `queues:<name>:reserved` | zset of reserved jobs |

Payloads are Laravel's JSON (`uuid`, `displayName`, `job`, `maxTries`, `data{commandName, command}`, `attempts`, `id`). A job created in a lane uses the handler class `Laneshift\Bridge\RunLaneJob` and carries `data.lane = "rust" | "go"`, so the lane worker picks up its own jobs. Failures are written to `failed_jobs` (`uuid, connection, queue, payload, exception, failed_at`).

#### The job class

`Laneshift\Bridge\RunLaneJob` ships in the package; it is the class name the lanes serialize. A job addressed to `php` fires the event `lane-job.<handler>` with its data, and fails if nothing listens. The set-up is in [Jobs, events and cache values](/send-jobs#queued-job).

If a PHP worker does pick up a lane job, `handle()` releases it. That release counts as an attempt, so a job with one try can then fail in the lane.

::::
