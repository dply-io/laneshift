# laneshift-laravel

A session store that lets a [Laravel Rust](https://github.com/laravel/rust) lane use the sessions of the PHP Laravel
app behind the same [laneshift](https://github.com/dply-io/laneshift) proxy, with PHP's "remember me" (`PhpGuard`,
`Remember`).

```toml
[dependencies]
laneshift-laravel = "0.8"
laravel-rust = "0.4"
```

Needs Rust 1.99 or newer.

Setup and limits: [Laravel Rust and Go lanes](https://github.com/dply-io/laneshift/blob/main/docs/features/laravel-frameworks.md).

MIT licensed.
