# Data

Your app and your lane share one cache. A lane reads your database with its own queries.

## Cache and locks

<div data-for-app="laravel">

Your cache store must be Redis. [Set up the lane](/frameworks/laravel#share-your-app-s-state), then:

```php
Cache::put('report:42', $data, 600);
Cache::lock('export:42', 30)->get(function () { /* ... */ });
```

<div data-for-lane="rust">

```rust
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

</div>

<div data-for-lane="go">

```go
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

</div>

Stick to strings, numbers and arrays: a lane cannot read a cached PHP object.

**Check:** write a key in the lane, then run `php artisan tinker --execute="dump(Cache::get('report:42'));"`. `null` means the prefixes differ or `laneshift:export-config` has not run.

</div>

<div data-for-app="rails">

Rails must use Redis: run `bundle add redis`, set the store, then export again and restart the lane and the proxy.

```ruby
config.cache_store = :redis_cache_store, { url: "redis://127.0.0.1:6379/0" }
```

```ruby
Rails.cache.write("from-rails", "hello from rails", expires_in: 10.minutes)
```

<div data-for-lane="rust">

```rust
rails.cache_write("from-rust", &Value::from("hello from rust"), Some(Duration::from_secs(600))).await.expect("write");
rails.cache_read("from-rails").await;
```

</div>

<div data-for-lane="go">

```go
err := app.CacheWrite(r.Context(), "from-go", "hello from go", 10*time.Minute)
v, ok, err := app.CacheRead(r.Context(), "from-rails")
```

</div>

<div data-for-lane="php">

```php
$rails->cacheWrite('from-php', 'hello from php', 600);
$rails->cacheRead('from-rails');
```

</div>

<div data-for-lane="node">

```js
await rails.cacheWrite('from-node', 'hello from node', 600)
await rails.cacheRead('from-rails')
```

</div>

Locks are not shared.

**Check:** write a key in the lane and read it in `bin/rails runner 'p Rails.cache.read("from-your-lane")'`, with your lane's name.

</div>

<div data-for-app="adonis">

AdonisJS needs a Redis cache with no memory layer:

```bash
npm install @adonisjs/redis@^10 @adonisjs/cache
node ace configure @adonisjs/redis
node ace configure @adonisjs/cache   # pick redis
```

In `config/cache.ts`, delete the `.useL1Layer(drivers.memory())` line of the `default` store. The code below assumes Redis on `127.0.0.1:6379` with no `keyPrefix`.

```ts
import cache from '@adonisjs/cache/services/main'

await cache.set({ key: 'from-adonis', value: 'hello from adonis', ttl: '10m' })
```

<div data-for-lane="rust">

```rust
use laneshift_adonis::{redis, Cache};

let client = redis::Client::open("redis://127.0.0.1:6379/0")?;
let cache = Cache::new(redis::aio::ConnectionManager::new(client).await?, "");
cache.put("from-rust", &"hello from rust".into(), Duration::from_secs(600)).await.expect("put");
cache.get("from-adonis").await;
```

</div>

<div data-for-lane="go">

```go
// import "github.com/redis/go-redis/v9", then go mod tidy
cache := adonis.NewCache(redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"}), "")
err := cache.Put(r.Context(), "from-go", "hello from go", 10*time.Minute)
var value string
ok, err := cache.Get(r.Context(), "from-adonis", &value)
```

</div>

<div data-for-lane="php">

```php
// composer require predis/predis    (or pass a phpredis \Redis client)
require __DIR__.'/vendor/autoload.php';
$cache = new Laneshift\Adonis\Cache(new Predis\Client('tcp://127.0.0.1:6379'), '');
$cache->put('from-php', 'hello from php', 600);
$cache->get('from-adonis');
```

</div>

Locks are not shared.

**Check:** write a key in the lane and read it with `cache.get` in AdonisJS.

</div>

## Database

<div data-for-app="laravel">

Lanes use the same database (`DATABASE_URL`). Generate Rust and Go structs from your Eloquent models, so you do not type them twice:

```bash
php artisan laneshift:models
```

<div data-for-lane="rust">

It writes `lanes/rust/src/models.rs`:

```rust
let posts = sqlx::query_as::<_, Post>("select * from posts where published").fetch_all(&pool).await?;
```

</div>

<div data-for-lane="go">

It writes `lanes/go/models/models.go`:

```go
var post models.Post
```

</div>

The files are overwritten on each run.

**Check:** the command prints `Wrote ...` for each file, with one struct per model.

</div>

<div data-for-app="rails adonis">

laneshift does not wrap the database for this app. Connect from your lane with your usual library.

</div>

<div data-for-app="laravel">

## Storage

A lane reads and writes the same disks as Laravel (local and S3). Run `php artisan laneshift:export-config` first. It writes your disk settings, secrets included, to `storage/laneshift/config.json` (mode `0600`).

```php
Storage::disk('uploads')->put('reports/q3.csv', $csv);
```

<div data-for-lane="rust">

```rust
ls.disk("uploads")?.put("reports/q3.csv", csv.as_bytes(), Default::default()).await?;
```

</div>

<div data-for-lane="go">

```go
disk, _ := laneshift.NewStorage(cfg).Disk("uploads")
disk.Put(ctx, "reports/q3.csv", csv, nil)
```

</div>

**Check:** `Storage::disk('uploads')->exists('reports/q3.csv')` is `true` in PHP after the lane saved the file.

</div>

To hand a job or an event to the other side, see [Send work](/send-work).
