# Send work

How to hand something from one side to another. **The app** is Laravel, Rails or AdonisJS. **A lane** is another server next to it.
First start everything: [Laravel](/frameworks/laravel), [Rails](/frameworks/rails) or [AdonisJS](/frameworks/adonis).

## What works

In a **Laravel** app, by lane:

| Send | PHP, Rust, Go, Rails | AdonisJS |
|---|---|---|
| [Web request](#web-request) | yes | yes |
| [Queued job](#queued-job) | yes | not supported |
| [Event to browsers](#event) | yes, but not Rails | not supported |
| [Cache value](#cache-value) | yes | yes |
| [Logged-in user](#logged-in-user) | yes | yes |

Jobs and cache values go from any side with a "yes" to any other.

In a Rails or AdonisJS app:

| Send | [Rails app](#rails-app) | [AdonisJS app](#adonisjs-app) |
|---|---|---|
| Web request | yes | yes |
| Cache value | yes | yes |
| Logged-in user | app to lanes | app to lanes |
| Queued job | not supported | not supported |
| Event | not supported | not supported |

Only the app logs people in. One lane cannot listen for another lane's events.

## Set up once (Laravel) {#set-up}

After [Run everything](/frameworks/laravel), add the libraries to your lanes, from the Laravel folder:

::: code-group

```bash [Rust]
cd lanes/rust
cargo add --path ../../vendor/dply-io/laneshift/crates/laneshift
cargo add axum serde_json
cargo add tokio --features rt-multi-thread,macros
cargo add reqwest --no-default-features
```

```bash [Go]
cd lanes/go
go mod edit -require=github.com/dply-io/laneshift/go@v0.0.0 \
  -replace=github.com/dply-io/laneshift/go=../../vendor/dply-io/laneshift/go
# save main.go (below), then:
go mod tidy
```

:::

The snippets below come from these files. Copy a file, then start `php artisan laneshift:dev` again.

::::: details Full lane files
::: code-group

```php [PHP]
// routes/web.php (add to the end)
use Illuminate\Http\Request;
use Illuminate\Support\Facades\{Cache, Http};

Route::get('/php/call', fn (Request $request) => Http::withHeaders(['Cookie' => $request->header('Cookie', '')])
    ->get('http://127.0.0.1:8080/go/whoami')->body());
Route::get('/php/jobs', function () {
    foreach (['rust', 'go'] as $lane) {
        dispatch(new \Laneshift\Bridge\RunLaneJob($lane, 'ping', ['from' => 'php']))->onQueue($lane);
    }
    return "queued\n";
});
Route::get('/php/cache-put', function () {
    Cache::put('from-php', 'hello from php', 600);
    return "ok\n";
});
Route::get('/php/cache-get', fn () => [Cache::get('from-rust'), Cache::get('from-go')]);
Route::get('/php/broadcast', function () {
    broadcast(new \App\Events\OrderShipped); // only after "Event" below
    return "sent\n";
});
```

```rust [Rust]
// lanes/rust/src/main.rs
use axum::{extract::State, http::HeaderMap, routing::get, Router};
use laneshift::{Config, Laneshift, Session, Value};
use serde_json::json;
use std::time::Duration;

async fn whoami(State(ls): State<Laneshift>, headers: HeaderMap) -> String {
    let session = Session::load(&ls, &headers).await.expect("session");
    format!("rust sees user {:?}\n", session.user_id)
}

// web request to a route in another lane
async fn call(headers: HeaderMap) -> String {
    let cookie = headers.get("cookie").and_then(|v| v.to_str().ok()).unwrap_or("");
    let body = reqwest::Client::new()
        .get("http://127.0.0.1:8080/go/whoami")
        .header("cookie", cookie)
        .send().await.expect("send")
        .text().await.expect("body");
    format!("rust got: {body}")
}

async fn jobs(State(ls): State<Laneshift>) -> String {
    let queue = ls.queue().expect("queue");
    queue.push_to("go", "go", "Ping", "ping", &json!({"from": "rust"}), None).await.expect("push go");
    queue.push_to("php", "default", "Ping", "ping", &json!({"from": "rust"}), None).await.expect("push php");
    "queued\n".into()
}

async fn cache_put(State(ls): State<Laneshift>) -> String {
    ls.cache().expect("cache").put("from-rust", &Value::str("hello from rust"), Duration::from_secs(600)).await.expect("put");
    "ok\n".into()
}

async fn cache_get(State(ls): State<Laneshift>) -> String {
    let cache = ls.cache().expect("cache");
    let mut out = String::new();
    for key in ["from-php", "from-go", "from-rust", "from-rails", "from-node", "number"] {
        out += &format!("{key}: {:?}\n", cache.get(key).await.expect("get"));
    }
    out
}

async fn broadcast(State(ls): State<Laneshift>) -> String {
    ls.broadcast().event(&["orders"], "shipped", &json!({"from": "rust"}), None).await.expect("broadcast");
    "sent\n".into()
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let ls = Laneshift::connect(Config::load("../../storage/laneshift/config.json")?).await?;

    let worker = ls.clone();
    tokio::spawn(async move {
        worker.queue()?.work("rust", |job| async move {
            println!("rust ran {} {}", job.handler, job.args);
            Ok(())
        }).await
    });

    let app = Router::new()
        .route("/__laneshift/health", get(|| async { r#"{"ok":true,"lane":"rust"}"# }))
        .route("/rust/whoami", get(whoami))
        .route("/rust/call", get(call))
        .route("/rust/jobs", get(jobs))
        .route("/rust/cache-put", get(cache_put))
        .route("/rust/cache-get", get(cache_get))
        .route("/rust/broadcast", get(broadcast))
        .with_state(ls);
    let port = std::env::var("PORT").unwrap_or_else(|_| "7001".into());
    let listener = tokio::net::TcpListener::bind(format!("127.0.0.1:{port}")).await?;
    Ok(axum::serve(listener, app).await?)
}
```

```go [Go]
// lanes/go/main.go
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	cfg, err := laneshift.LoadConfig("../../storage/laneshift/config.json")
	must(err)
	rdb, err := cfg.NewRedis()
	must(err)
	sessions, err := laneshift.NewSessionManager(cfg, rdb, nil)
	must(err)
	cache := laneshift.NewCacheFromConfig(rdb, cfg)
	queue := laneshift.NewQueue(cfg, rdb, nil, "go")
	events, err := laneshift.NewBroadcast(cfg)
	if err != nil {
		log.Println("broadcast:", err)
	}

	go func() {
		must(queue.Work(context.Background(), "go", func(ctx context.Context, job *laneshift.Job) error {
			log.Printf("go ran %s %s", job.Handler, job.Args)
			return nil
		}))
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"lane":"go"}`)
	})
	mux.HandleFunc("GET /go/whoami", func(w http.ResponseWriter, r *http.Request) {
		s := laneshift.FromContext(r.Context())
		if s == nil {
			fmt.Fprintln(w, "go sees a guest")
			return
		}
		fmt.Fprintln(w, "go sees user", s.UserID)
	})
	mux.HandleFunc("GET /go/call", func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequest("GET", "http://127.0.0.1:8080/rust/whoami", nil)
		must(err)
		req.Header.Set("Cookie", r.Header.Get("Cookie"))
		res, err := http.DefaultClient.Do(req)
		must(err)
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		fmt.Fprintf(w, "go got: %s", body)
	})
	mux.HandleFunc("GET /go/jobs", func(w http.ResponseWriter, r *http.Request) {
		data := map[string]any{"from": "go"}
		_, err := queue.PushTo(r.Context(), "rust", "rust", "Ping", "ping", data, 0)
		must(err)
		_, err = queue.PushTo(r.Context(), "default", "php", "Ping", "ping", data, 0)
		must(err)
		fmt.Fprintln(w, "queued")
	})
	mux.HandleFunc("GET /go/cache-put", func(w http.ResponseWriter, r *http.Request) {
		must(cache.Put(r.Context(), "from-go", "hello from go", 10*time.Minute))
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /go/cache-get", func(w http.ResponseWriter, r *http.Request) {
		for _, key := range []string{"from-php", "from-go", "from-rust", "from-rails", "from-node", "number"} {
			v, ok, err := cache.Get(r.Context(), key)
			fmt.Fprintln(w, key, v, ok, err)
		}
	})
	mux.HandleFunc("GET /go/broadcast", func(w http.ResponseWriter, r *http.Request) {
		must(events.Event(r.Context(), []string{"orders"}, "shipped", map[string]any{"from": "go"}, ""))
		fmt.Fprintln(w, "sent")
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "7002"
	}
	log.Fatal(http.ListenAndServe("127.0.0.1:"+port, sessions.Middleware(mux)))
}
```

:::
:::::

::::: details Add a Rails or AdonisJS lane to a Laravel app
The Composer download leaves these adapters out, so clone them:

```bash
git clone https://github.com/dply-io/laneshift vendor/laneshift
mkdir -p lanes/rails lanes/node
```

In `config/laneshift.php`:

```php
'lanes' => [
    // keep rust and go
    'rails' => ['url' => 'http://127.0.0.1:7004'],
    'node' => ['url' => 'http://127.0.0.1:7003'],
],
'routes' => [
    // keep /rust/* and /go/*
    ['path' => '/rails/*', 'lane' => 'rails'],
    ['path' => '/node/*', 'lane' => 'node'],
],
```

Then `php artisan laneshift:export-config`.

::: code-group

```ruby [Gemfile]
# lanes/rails/Gemfile
source "https://rubygems.org"
gem "laneshift-rails", path: "../../vendor/laneshift/adapters/rails"
gem "puma"
gem "rack"
gem "redis"
```

```ruby [Rails]
# lanes/rails/config.ru
require "json"
require "net/http"
require "active_support/all"
require "laneshift/laravel"
require "laneshift/cache"
require "laneshift/queue"

laravel = Laneshift::Laravel.open("../../storage/laneshift/config.json")
cache = Laneshift::Cache.new(laravel.cache_redis, prefix: laravel.redis_prefix + laravel.cache_prefix)
queue = Laneshift::Queue.new(laravel.redis, prefix: laravel.redis_prefix, lane: "rails")

Thread.new do
  loop do
    ran = queue.work_once("rails") { |job| $stdout.puts "rails ran #{job.handler} #{job.data}"; $stdout.flush }
    sleep 1 unless ran
  end
end

run lambda { |env|
  request = Rack::Request.new(env)
  body = case request.path_info
  when "/__laneshift/health" then '{"ok":true,"lane":"rails"}'
  when "/rails/whoami" then "rails sees user #{laravel.session(request)&.user_id || "guest"}\n"
  when "/rails/call"
    uri = URI("http://127.0.0.1:8080/go/whoami")
    "rails got: " + Net::HTTP.get(uri, { "Cookie" => env["HTTP_COOKIE"].to_s })
  when "/rails/jobs"
    queue.push("go", "ping", { from: "rails" }, lane: "go")
    queue.push("default", "ping", { from: "rails" }, lane: "php")
    "queued\n"
  when "/rails/cache-put"
    cache.put("from-rails", "hello from rails", 600)
    "ok\n"
  when "/rails/cache-get"
    %w[from-php from-go from-rust from-rails from-node number].map { |k| "#{k}: #{cache.get(k).inspect}\n" }.join
  end
  [ body ? 200 : 404, { "content-type" => "text/plain" }, [ body || "not found" ] ]
}
```

```js [AdonisJS]
// lanes/node/server.js
import { createServer } from 'node:http'
import { readFileSync } from 'node:fs'
import Redis from 'ioredis'
import { createLaravel } from 'laneshift-adonis/laravel'

const config = JSON.parse(readFileSync('../../storage/laneshift/config.json', 'utf8'))
const options = {
  appKey: process.env.APP_KEY,
  prefix: process.env.CACHE_PREFIX,
  cookie: config.session.cookie,
}
const connect = (db) => new Redis(process.env.REDIS_URL, { db })
// Laravel keeps sessions and the cache in different redis databases
const sessions = createLaravel({ ...options, redis: connect(config.redis.session_db) })
const { cache } = createLaravel({ ...options, redis: connect(config.redis.cache_db) })

createServer(async (req, res) => {
  const cookie = req.headers.cookie ?? ''
  if (req.url === '/__laneshift/health') return res.end('{"ok":true,"lane":"node"}')
  if (req.url === '/node/whoami') {
    const session = await sessions.session(cookie)
    return res.end(`node sees user ${session?.userId ?? 'guest'}\n`)
  }
  if (req.url === '/node/call') {
    const reply = await fetch('http://127.0.0.1:8080/go/whoami', { headers: { cookie } })
    return res.end(`node got: ${await reply.text()}`)
  }
  if (req.url === '/node/cache-put') {
    await cache.put('from-node', 'hello from node', 600)
    return res.end('ok\n')
  }
  if (req.url === '/node/cache-get') {
    let out = ''
    for (const key of ['from-php', 'from-go', 'from-rust', 'from-rails', 'from-node', 'number'])
      out += `${key}: ${await cache.get(key)}\n`
    return res.end(out)
  }
  res.writeHead(404).end('not found')
}).listen(process.env.PORT ?? 7003, '127.0.0.1')
```

:::

Start them, each in its own terminal:

::: code-group

```bash [Rails]
cd lanes/rails
bundle install
set -a; . ../../.env; set +a
bundle exec puma -b tcp://127.0.0.1:7004 config.ru
```

```bash [AdonisJS]
cd lanes/node
npm init -y
npm pkg set type=module
npm install --install-links file:../../vendor/laneshift/adapters/adonis/package ioredis
set -a; . ../../.env; set +a
node server.js
```

:::
:::::

## Web request

Call the **proxy**, not the lane. The route map picks who answers. Send the `Cookie` header on, or the other side sees a guest.
For a POST to a Laravel route, send the `X-XSRF-TOKEN` header on too.

::: code-group

```php [PHP]
$reply = Http::withHeaders(['Cookie' => $request->header('Cookie', '')])
    ->get('http://127.0.0.1:8080/go/whoami')->body();
```

```rust [Rust]
let cookie = headers.get("cookie").and_then(|v| v.to_str().ok()).unwrap_or("");
let body = reqwest::Client::new()
    .get("http://127.0.0.1:8080/go/whoami")
    .header("cookie", cookie)
    .send().await.expect("send")
    .text().await.expect("body");
```

```go [Go]
req, err := http.NewRequest("GET", "http://127.0.0.1:8080/rust/whoami", nil)
must(err)
req.Header.Set("Cookie", r.Header.Get("Cookie"))
res, err := http.DefaultClient.Do(req)
must(err)
defer res.Body.Close()
body, _ := io.ReadAll(res.Body)
```

```ruby [Rails]
uri = URI("http://127.0.0.1:8080/go/whoami")
body = Net::HTTP.get(uri, { "Cookie" => env["HTTP_COOKIE"].to_s })
```

```js [AdonisJS]
const reply = await fetch('http://127.0.0.1:8080/go/whoami', {
  headers: { cookie: req.headers.cookie ?? '' },
})
```

:::

## Queued job

Use one queue per lane, named like the lane: `rust`, `go`, `rails`. Jobs for PHP go on `default`, run by `php artisan queue:work`.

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

```ruby [Rails]
queue.push("go", "ping", { from: "rails" }, lane: "go")
queue.push("default", "ping", { from: "rails" }, lane: "php")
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

```ruby [Rails]
ran = queue.work_once("rails") { |job| puts "rails ran #{job.handler} #{job.data}" }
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

```ruby [Rails]
cache.put("from-rails", "hello from rails", 600)
cache.get("from-php")
```

```js [AdonisJS]
await cache.put('from-node', 'hello from node', 600)
await cache.get('from-php')
```

:::

## Logged-in user

Log in with Laravel as usual. Lanes read the same cookie. A job has no user, so put the id in its data.

::: code-group

```php [PHP]
auth()->id();
```

```rust [Rust]
let session = Session::load(&ls, &headers).await.expect("session");
session.user_id // None for a guest
```

```go [Go]
// the handler is wrapped in sessions.Middleware(mux)
s := laneshift.FromContext(r.Context()) // nil for a guest
s.UserID
```

```ruby [Rails]
laravel.session(request)&.user_id
```

```js [AdonisJS]
const session = await sessions.session(req.headers.cookie ?? '')
session?.userId
```

:::

## Rails app

The names (`app`, `rails`, `$rails`) are the ones from the [Rails lane code](/frameworks/rails#_3-write-the-lane).

For the cache, Rails must use Redis: run `bundle add redis`, and in `config/environments/development.rb` set:

```ruby
config.cache_store = :redis_cache_store, { url: "redis://127.0.0.1:6379/0" }
```

Run `bin/rails laneshift:export` again, then restart the lanes and the proxy.

### Web request

::: code-group

```ruby [Rails]
# in a controller, after require "net/http"
uri = URI("http://127.0.0.1:8080/api/whoami")
body = Net::HTTP.get(uri, { "Cookie" => request.headers["Cookie"].to_s })
```

:::

The other way, from a lane to Rails, is the same call to the proxy with a Rails path.

### Cache value

::: code-group

```ruby [Rails]
Rails.cache.write("from-rails", "hello from rails", expires_in: 10.minutes)
Rails.cache.read("from-go")
```

```rust [Rust]
rails.cache_write("from-rust", &Value::from("hello from rust"), Some(Duration::from_secs(600))).await.expect("write");
rails.cache_read("from-rails").await;
```

```go [Go]
err := app.CacheWrite(r.Context(), "from-go", "hello from go", 10*time.Minute)
v, ok, err := app.CacheRead(r.Context(), "from-rails")
```

```php [PHP]
$rails->cacheWrite('from-php', 'hello from php', 600);
$rails->cacheRead('from-rails');
```

:::

### Logged-in user

In the lane code, put this where it says "your query here" (Rails 8 authentication):

::: code-group

```rust [Rust]
// first: cargo add sqlx --no-default-features --features sqlite,runtime-tokio
// replaces the `let user = ...` lines
let user = rails.rails_user(&headers, |session_id| async move {
    let db = sqlx::SqlitePool::connect("sqlite://../../storage/development.sqlite3").await?;
    let row = sqlx::query("SELECT user_id FROM sessions WHERE id = ?")
        .bind(session_id).fetch_optional(&db).await?;
    Ok::<_, sqlx::Error>(row.map(|r| Value::from(sqlx::Row::get::<i64, _>(&r, 0))))
});
```

```go [Go]
// replaces userOfSession. Add imports "database/sql", "errors", _ "modernc.org/sqlite", then go mod tidy
func userOfSession(ctx context.Context, sessionID int64) (any, bool, error) {
	db, err := sql.Open("sqlite", "../../storage/development.sqlite3")
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	var id int64
	err = db.QueryRowContext(ctx, "SELECT user_id FROM sessions WHERE id = ?", sessionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return id, err == nil, err
}
```

```php [PHP]
// replaces the `$user = ...` line
$db = new PDO('sqlite:'.__DIR__.'/../../storage/development.sqlite3');
$user = $rails->railsUserId($_SERVER['HTTP_COOKIE'] ?? '', function ($sessionId) use ($db) {
    $q = $db->prepare('SELECT user_id FROM sessions WHERE id = ?');
    $q->execute([$sessionId]);
    return $q->fetchColumn() ?: null;
});
```

:::

## AdonisJS app

The logged-in user is already in the [AdonisJS lane code](/frameworks/adonis#_3-write-the-lane).

### Web request

```ts
// start/routes.ts
router.get('/call', async ({ request }) => {
  const reply = await fetch('http://127.0.0.1:8080/api/whoami', {
    headers: { cookie: request.header('cookie') ?? '' },
  })
  return await reply.text()
})
```

The other way, from a lane to AdonisJS, is the same call to the proxy with an AdonisJS path.

### Cache value

AdonisJS needs a Redis cache with no memory layer:

```bash
npm install @adonisjs/redis@^10 @adonisjs/cache
node ace configure @adonisjs/redis
node ace configure @adonisjs/cache   # pick redis
```

In `config/cache.ts`, delete the `.useL1Layer(drivers.memory())` line of the `default` store. The lanes below assume
Redis on `127.0.0.1:6379` with no `keyPrefix`, as that install leaves it.

::: code-group

```ts [AdonisJS]
import cache from '@adonisjs/cache/services/main'

await cache.set({ key: 'from-adonis', value: 'hello from adonis', ttl: '10m' })
await cache.get({ key: 'from-go' })
```

```rust [Rust]
use laneshift_adonis::{redis, Cache};

let client = redis::Client::open("redis://127.0.0.1:6379/0")?;
let cache = Cache::new(redis::aio::ConnectionManager::new(client).await?, "");
cache.put("from-rust", &"hello from rust".into(), Duration::from_secs(600)).await.expect("put");
cache.get("from-adonis").await;
```

```go [Go]
// import "github.com/redis/go-redis/v9", then go mod tidy
cache := adonis.NewCache(redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"}), "")
err := cache.Put(r.Context(), "from-go", "hello from go", 10*time.Minute)
var value string
ok, err := cache.Get(r.Context(), "from-adonis", &value)
```

```php [PHP]
// composer require predis/predis   (put() fails with a plain phpredis client)
require __DIR__.'/vendor/autoload.php';
$cache = new Laneshift\Adonis\Cache(new Predis\Client('tcp://127.0.0.1:6379'), '');
$cache->put('from-php', 'hello from php', 600);
$cache->get('from-adonis');
```

:::
