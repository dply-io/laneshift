# Doctor

Run one command to catch setup mistakes before your users do.

## Do this

::: code-group
```bash [PHP]
# in your terminal
php artisan laneshift:doctor
```
```rust [Rust]
// only the health route: GET /__laneshift/health -> {"ok":true,"lane":"rust"}
```
```go [Go]
// only the health route: GET /__laneshift/health -> {"ok":true,"lane":"go"}
```
:::

## Check it works

A healthy setup ends with `All good`. Stop a lane and run it again: that lane gets a `✘` and the command exits non-zero.

## Try it

<DoctorLab/>

:::: details How it matches Laravel

Checks:

1. `config/laneshift.php` is valid
2. `APP_KEY` is present
3. the session driver is supported (`redis` or `database`)
4. columns of `failed_jobs`, `jobs`, `sessions`, `migrations`
5. every lane URL answers `GET /__laneshift/health` with `{"ok":true,"lane":"…"}`
6. generated proxy rules match the route map

The exit code is non-zero if any check fails, so it works in CI and deploy scripts:

```bash
php artisan laneshift:doctor || exit 1
```

See [Troubleshooting](/troubleshooting) for what each failure means.

::::
