# Cache and locks

Share cached values and locks between PHP, Rust and Go.

## Do this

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

Laravel's cache store must be Redis. Start each lane with the same `APP_KEY` and `REDIS_URL` as Laravel. Nothing exports them for you. `export-config` writes which Redis database holds what (by default sessions, locks and queues on 0, the cache on 1), so `REDIS_URL` only has to name the server. Re-run it after changing `REDIS_DB`, `REDIS_CACHE_DB` or a connection. For Redis key names, Rust reads `REDIS_PREFIX` and `CACHE_PREFIX`. Go's cache takes the whole prefix (connection prefix plus cache prefix) in `CACHE_PREFIX`.

## Check it works

Run your lane code, then read the same key from PHP:

```bash
php artisan tinker --execute="dump(Cache::get('report:42'));"
```

You see what the lane wrote. `null` usually means the prefixes differ, or `export-config` has not run.

## Try it

<CacheLockRace/>

:::: details How it matches Laravel

Lanes use the same Redis keys as Laravel: `<cache_prefix><key>`. Values are PHP-serialized (or raw integers), so PHP can read what a lane wrote and the reverse.

Locks follow Laravel's `RedisLock`: key `<prefix><name>` holding an owner token, acquired with `SET NX PX`, released by a compare-and-delete Lua script so one holder can never release another's lock.

Set the prefix to your Laravel `cache.prefix` value (default is `<app-name>-cache-`).

::::
