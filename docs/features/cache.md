# Cache, locks and queues

Share cached values and locks between PHP, Rust and Go, and hand slow work to a Rust or Go worker through your Redis queue.

First: [Before you start](/quick-start#before-you-start) (shared keys and the export).

::: info At a glance
- **Does:** lets PHP, Rust and Go read the same cached values and locks, and pass jobs through your Redis queue.
- **Need it when:** a lane must see what PHP cached, or slow work should leave PHP.
- **Start with:** `Cache::put('report:42', $data, 600)`, see [Cache and locks](#cache-and-locks).
:::

## Set it up in 5 minutes

1. Preview, which writes nothing: `php artisan laneshift:add cache --dry-run`. A new Laravel app has `CACHE_STORE=database` in `.env`, and the command never changes a value you set, so among the changes it would make it prints

   ```text
    ! .env has CACHE_STORE=database; it needs CACHE_STORE=redis. Left as it is (--force changes it).
   ```

   Once the route and the lane file are there, the same preview says `Nothing would change.` above that line.
2. Apply it: `php artisan laneshift:add cache --force` changes that line to `CACHE_STORE=redis` (Redis must be running). With no `CACHE_STORE` in `.env` it adds the line without `--force`.
3. The same run adds the route `/lane-demo/cache/*` and writes the lane code: `lanes/<lane>/feature_cache.go` or `lanes/<lane>/src/feature_cache.rs`, registered at the lane's `// laneshift:features` marker, plus the `laneshift` module or crate in `go.mod` / `Cargo.toml` (see [`laneshift:add`](/features/add#lane-code)). It counts hits and remembers one value in Laravel's cache. Start the proxy and the lanes with the same Redis as Laravel (`php artisan laneshift:dev` passes your `REDIS_URL`, or gives the lanes one built from `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD` and `REDIS_DB`).
4. Check it: `php artisan laneshift:doctor` warns `cache store is not Redis` while `CACHE_STORE` is anything else. `curl -s http://127.0.0.1:8080/lane-demo/cache/x` twice: on a generated Go lane and a generated Rust lane sharing one Redis, four calls in a row answered `"hits":1`, `2`, `3`, `4` (the Go lane, the Go lane, the Rust lane, the Rust lane), and `remembered_for_a_minute` stayed the same on all four. The value is whatever the lane that stored it wrote: the Go lane stores a time such as `"2026-12-28T19:12:00Z"`, the Rust lane Unix seconds such as `"1798485088"`. [Check it works](#check-it-works) shows a lane reading what PHP cached.
5. Undo: set `CACHE_STORE=database` in `.env` again, delete the lane file and the registration line the command printed, and delete the route line from `routes`.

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

Laravel's cache store must be Redis: set `CACHE_STORE=redis` (and `QUEUE_CONNECTION=redis` for the queue bridge below), and give Laravel and the lanes the same `CACHE_PREFIX` and Redis connection. [Send work](/send-work#set-up) lists the `.env` lines. Run `php artisan laneshift:export-config` (or start `laneshift:dev`) after changing them, so the lanes get the prefixes.

A lock is held until its time-to-live ends or you release it. In Rust, `guard.release().await?` frees it; dropping the guard does not. In Go `WithLock` releases it after your function returns. Whoever asks while it is held gets `None` (Rust, PHP's `get()` returns `false`) or `acquired == false` (Go).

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

The `lane` you pass to `RunLaneJob` (`'rust'` or `'go'`) must name the worker that should run it. If you run both a Rust and a Go worker, give each its own queue (`rust`, `go`, as in [Jobs, events and cache values](/send-jobs#queued-job)): when both read one queue, each puts back the jobs addressed to the other. In a test with both on `lanes`, every job ran, but one for Go ran 10 seconds after it was sent.

Lane workers follow `queue:work`: they honour the job's tries, `backoff` and `retryUntil`, and take no job while the queue is paused or the app is down. To work anyway, set `queue.Force = true` (Go) or call `.force()` (Rust).

A `put` with a ttl of zero removes the key, as in Laravel. Use `forever` (Go `Forever`) to keep a value.

:::::

## Check it works

Cache: run your lane code, then read the same key from PHP:

```bash
php artisan tinker --execute="dump(Cache::get('report:42'));"
```

You see what the lane wrote (`"payload"`, with the quotes `dump` adds). `null` usually means the prefixes differ, or `export-config` has not run. A value written by PHP reads back in a lane as the same string or number, and the reverse.

Locks: while one side holds `export:42`, the other two cannot take it. With Rust holding it:

```text
php: lock is held
go: lock is held
rust: lock is held
```

After the holder releases it (or its time-to-live ends), the next call gets `php got the lock`.

Queue: start your lane worker, then dispatch from PHP. Your handler runs once, and the worker prints it. From the Rust and Go samples above:

```text
[rust] rust ran lanes job resize_image {"id":7}
[go] 2026/12/17 07:54:12 go ran lanes job resize_image id=7
```

A job that keeps failing shows up in:

```bash
php artisan queue:failed
```

A job for a lane whose worker is not running stays in Redis (`redis-cli llen queues:lanes` counts it) and fails nothing. Start the worker and it runs.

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
