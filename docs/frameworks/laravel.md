# Laravel

Keep Laravel and move single routes to Rust or Go. Next: [send work between them](/send-work).

## Run everything

From an empty folder. Needs PHP 8.2+ with the `redis` extension, Composer, Go, a Rust toolchain and a Redis server
running on `127.0.0.1:6379`.

```bash
composer create-project laravel/laravel shop
cd shop
composer config repositories.laneshift git https://github.com/dply-io/laneshift
composer require dply-io/laneshift:dev-main
php artisan laneshift:install
(cd vendor/dply-io/laneshift/proxy && go build -o ../../../../bin/laneshift-proxy .)
```

In `.env`, set these (replace the lines that are already there):

```ini
SESSION_DRIVER=redis
CACHE_STORE=redis
QUEUE_CONNECTION=redis
REDIS_PREFIX=
CACHE_PREFIX=shop_cache_
REDIS_URL=redis://127.0.0.1:6379
DATABASE_URL=sqlite:///full/path/to/shop/database/database.sqlite
```

`REDIS_URL` and `DATABASE_URL` are for the lanes. Use your own full path.

In `config/laneshift.php`, add two routes:

```php
'routes' => [
    ['path' => '/rust/*', 'lane' => 'rust'],
    ['path' => '/go/*', 'lane' => 'go'],
],
```

Start PHP, both lanes and the proxy:

```bash
PATH="$PWD/bin:$PATH" php artisan laneshift:dev
```

In a second terminal, the queue worker:

```bash
php artisan queue:work
```

Check: `http://127.0.0.1:8080/rust/x` says hello from Rust, `/go/x` from Go, `/` is Laravel.

```bash
curl http://127.0.0.1:8080/__laneshift/health
```

## Next

- [Send work](/send-work): web requests, jobs, events, cache and the logged-in user.
- [Quick start](/quick-start): the same steps with more detail, for an app you already have.
