# Introduction

laneshift lets an existing Laravel application serve **selected routes from Rust or Go** while PHP keeps
serving everything else, behind one domain. The lanes can share sessions, auth, CSRF, cache, locks and
queues with Laravel.

<RouteHero />

Type a path above to see which lane answers it. The first matching rule wins.

## Start in three steps

**1. Install.** The package is not on Packagist yet, so point Composer at the repository.

```bash
composer config repositories.laneshift vcs https://github.com/dply-io/laneshift
composer require dply-io/laneshift:dev-main
php artisan laneshift:install
(cd vendor/dply-io/laneshift/proxy && go build -o ~/.local/bin/laneshift-proxy .)   # any directory on your PATH
```

**2. Add one rule per lane** to the `routes` array in `config/laneshift.php`.

```php
['path' => '/search*',  'lane' => 'rust'],
['path' => '/export/*', 'lane' => 'go'],
```

**3. Run it** and open `http://127.0.0.1:8080`.

```bash
php artisan laneshift:dev
```

The [Quick start](/quick-start) has the requirements and how to check that it works.

## Before you rely on it

- It is early: nothing is published to Packagist or crates.io. Test it yourself before production traffic.
- Laravel middleware does not run on lane routes. Auth, throttling, policies and logging have to be done in the lane.
- Lanes read sessions from `redis` or `database` only, with PHP serialization. See [Compatibility](/compatibility).

## Where to go next

| You want to | Read |
|---|---|
| Understand how it works | [Concepts](/concepts) |
| Move your first route | [Migration guide](/migration) |
| Use the logged-in user in a lane | [Sessions, auth, CSRF](/features/sessions) |
| Compare a lane with PHP before switching | [Shadow requests](/features/shadow) |
| Find out what is misconfigured | [Doctor](/features/doctor) and [Troubleshooting](/troubleshooting) |
| Try things in the browser | [Playground](/playground) |

Not on Laravel? There are adapters for [Rails](https://github.com/dply-io/laneshift/blob/main/adapters/rails/README.md)
and [AdonisJS](https://github.com/dply-io/laneshift/blob/main/adapters/adonis/README.md).
