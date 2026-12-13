# Queue bridge

Hand slow work to a background worker written in Rust or Go, through your Redis queue.

## Do this

::: code-group
```php [PHP]
// copy demo/app/Bridge/RunLaneJob.php to app/Bridge/ (see below), then send a job to a lane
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

Laravel's queue must use Redis. Give lane jobs their own queue (`lanes` here) that your PHP workers do not read. Start the worker with the same `REDIS_PREFIX` as Laravel, plus `DATABASE_URL` for `failed_jobs`; for the rest see [Before you start](/quick-start#before-you-start).

## Check it works

Start your lane worker, then dispatch from PHP. Your handler runs once. A job that keeps failing shows up in:

```bash
php artisan queue:failed
```

## Try it

<QueueBridgeFlow/>

:::: details How it matches Laravel

Lanes push and consume jobs in Laravel's Redis queue format:

| Key | Contents |
|---|---|
| `queues:<name>` | list of ready jobs |
| `queues:<name>:delayed` | zset of delayed jobs |
| `queues:<name>:reserved` | zset of reserved jobs |

Payloads are Laravel's JSON (`uuid`, `displayName`, `job`, `maxTries`, `data{commandName, command}`, `attempts`, `id`). A job created in a lane uses the handler class `Laneshift\Bridge\RunLaneJob` and carries `data.lane = "rust" | "go"`, so the lane worker picks up its own jobs. Failures are written to `failed_jobs` (`uuid, connection, queue, payload, exception, failed_at`).

### The job class

`RunLaneJob` ships in the demo app (`demo/app/Bridge/RunLaneJob.php`). `Laneshift\Bridge\RunLaneJob` is the class name the lanes serialize, so keep that name and map it in your `composer.json` (`"Laneshift\\Bridge\\": "app/Bridge/"`, then `composer dump-autoload`). Its `handle()` is demo code: keep the `lane` check, replace the rest.

If a PHP worker does pick up a lane job, `handle()` releases it. That release counts as an attempt, so a job with one try can then fail in the lane.

::::
