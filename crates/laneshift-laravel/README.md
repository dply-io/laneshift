# laneshift-laravel

A read-only session store that lets a [Laravel Rust](https://github.com/laravel/rust) lane use the sessions of the
PHP Laravel app behind the same [laneshift](https://github.com/dply-io/laneshift) proxy.

```toml
[dependencies]
laneshift-laravel = "0.6"
laravel-rust = "0.4"
```

Needs Rust 1.99 or newer.

Setup and limits: [Laravel Rust and Go lanes](https://github.com/dply-io/laneshift/blob/main/docs/features/laravel-frameworks.md).

MIT licensed.
