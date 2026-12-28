# Retire PHP code

Once a route is served by Rust or Go, its Laravel controller may be dead weight. `laneshift:retire` lists what you can delete, what you must keep, and why. It is read-only: it never deletes or writes anything.

First: [Before you start](/quick-start#before-you-start).

Also needed:

- **A route a lane serves.** See [Move a route](/move-a-route).
- **Shadow evidence.** A route is only called SAFE after [shadow](/features/shadow#shadow-requests) compared the lane with PHP on real traffic and found no difference. The command reads the report file at `laneshift.shadow.report`, so run it where that file is (or with a copy of it).

::: info At a glance
- **Does:** sorts every lane-served Laravel route into SAFE TO REMOVE, KEEP or UNKNOWN, with the file and lines.
- **Need it when:** routes have moved and you want to remove the PHP left behind.
- **Start with:** `php artisan laneshift:retire`, see [Run the report](#run-the-report).
:::

## Set it up in 5 minutes

There is nothing to install or configure: `php artisan laneshift:add retire` writes nothing and only prints the command to run.

1. Shadow the route first: `'shadow' => true` on its rule, `php artisan laneshift:export-config`, send traffic, then check `php artisan laneshift:shadow:report`.
2. When the report is clean, remove `shadow` from the rule and export again. A route that is still shadowed is KEEP, because PHP still answers it.
3. Run `php artisan laneshift:retire`.
4. Delete the SAFE code yourself, then run your tests.

Undo: there is nothing to undo, the command changes nothing.

## Do this

### Run the report

```bash
php artisan laneshift:retire
php artisan laneshift:retire --only=safe          # or keep, unknown
php artisan laneshift:retire --lane=rust
php artisan laneshift:retire --no-live            # do not ask the proxy for its stats
php artisan laneshift:retire --json               # for scripts
```

| Option | Meaning |
|---|---|
| `--lane=` | Only routes that lane serves. |
| `--only=` | `safe`, `keep` or `unknown`. The totals still count everything (within `--lane`). |
| `--no-live` | Skip the proxy stats. The shadow report file is still read. |
| `--url=` | Stats URL. Default `http://<laneshift.proxy.listen>/__laneshift/stats`, with `laneshift.console.token`. |
| `--min-requests=` | Clean comparisons needed before a route is SAFE. Default 100. |
| `--accept-failover` | You accept that `fallback_failover` will have no PHP code to retry a failed request on. |
| `--json` | `totals`, `routes[]` (with `verdict`, `reasons`, `next`, `file`, `lines`, `middleware`, `evidence`), `dead[]`, `rules_without_php_route[]`. |

### What you see on the demo app

`php artisan laneshift:retire --no-live` in `demo/`, without a running Redis. Three of the table's nine rows:

```text
Proxy stats skipped (--no-live).
| route                          | lane | PHP code                                        | verdict | reason                                                                                                   |
| GET /api/billing/invoices/{id} | rust | Closure                                         | KEEP    | shadowed against PHP (/api/billing/invoices/*)                                                           |
| GET /api/billing/invoices      | go   | Closure                                         | UNKNOWN | its action is not code in this app (vendor or package code, or a cached route): Closure                  |
| GET /shop                      | go   | app/Http/Controllers/ShopController.php:15-29   | KEEP    | its controller also serves GET /shop/routes on PHP                                                       |
```

and the end of it:

```text
SAFE 0, KEEP 8, UNKNOWN 1
...
Lane rules with no PHP route behind them: /search*, /export/*, /lane/rust/ping, /lane/rust/tagged, /lane/rust/rcache/catalog, /lane/rust/limited, /lane/rust/*, /lane/go/tagged, /lane/go/*

Read-only: nothing was changed or deleted. The reference scan is best-effort (it cannot see dynamic calls, JavaScript or other apps): read the code and run your tests before you delete anything.
```

The demo keeps its routes shadowed and in canary on purpose, so nothing there is SAFE.

### What SAFE looks like

This is from the test suite's small fixture app (`tests/RetireTest.php`), with 120 clean comparison lines written into its report file by the test, not by a proxy:

```text
| GET /search | rust | app/Http/Controllers/SearchController.php:5-9 | SAFE | only a lane serves it; 120 clean shadow comparisons |
SAFE 1, KEEP 1, UNKNOWN 0

SAFE: next steps
  GET /search
    - only a lane serves it; 120 clean shadow comparisons
      Delete app/Http/Controllers/SearchController.php lines 5-9 and the route's definition in routes/; keep the lane rule.

Would be unused after the SAFE deletions (best-effort scan)
  controller: app/Http/Controllers/SearchController.php
  form request: app/Http/Requests/SearchRequest.php
  class: app/Support/Presenter.php (tests still use it: tests/PresenterTest.php)
  view: resources/views/search/results.blade.php
```

## How to verify

1. Read each file and line range the report names before deleting it.
2. After deleting, run your tests.
3. Request the URL through the proxy and check that the lane still answers: the `X-Laneshift-Lane` response header names it.
4. Run `php artisan laneshift:retire` again.

## How it decides

It walks your Laravel routes and applies the route map (config, `#[Lane]` and contract rules), the pins and the fallback lane to each. A route that some lane serves is listed. Any one of these makes it **KEEP**:

- PHP still serves some of it: a method or URL with no rule, or a rule with `lane: php`.
- It is pinned to PHP (auth, Livewire, `#[PinnedToPhp]`, `laneshift.pins`).
- Its rule has a `canary`, at any percent, or `shadow`.
- Its lane rule is a `#[Lane]` attribute in your code. Deleting the code would delete the rule.
- A live `laneshift:fallback` override serves it, or the fallback lane serves it with `fallback_failover: php` (a GET that fails on the lane is retried on PHP).
- A shadow line for it differs (status, body or error), or the running proxy reports diffs or routes it differently.
- The method is used elsewhere in `app/`, `routes/`, `database/`, `config/`, `bootstrap/app.php` or a view, or `route('name')` builds its URL there.
- Its controller also serves a route that stays on PHP, or the same lines of code serve a route that is not SAFE (an inherited method, or one closure behind several URLs).
- The method is inherited or comes from a trait.
- The running proxy has not loaded the rule.

It is **UNKNOWN** when nothing says keep it but nothing proves it either:

- The action is not code in your app (vendor, package or a cached route).
- It accepts writes. Shadow only compares GET requests.
- Fewer than `--min-requests` clean comparisons exist. A comparison counts when PHP was the reference, the lane serves the route today, the URL matches this Laravel route and the body could be compared.

Otherwise it is **SAFE**. The "would be unused" list then names the controller, classes, form requests, middleware and views that only the SAFE code referred to.

## Limits

- The reference scan reads text. It cannot see calls built from strings, route names used in JavaScript, or other apps calling your PHP.
- The shadow report file has no expiry: lines from an older version of the lane still count, and one old difference keeps a route. Delete the file after fixing a lane, then shadow again.
- A route that accepts writes is never SAFE. Check it with [`laneshift:contracts:test`](/features/contracts) or by hand.
- After you delete the PHP route you can no longer shadow or canary it against PHP.
- Canary percent and fallback overrides are read from Redis. Without it the report shows the config values and says the live state is unreadable.
- It names route definitions but does not point at their line: remove them from `routes/` yourself.
