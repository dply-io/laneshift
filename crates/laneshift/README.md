# laneshift

Serve selected routes of an existing Laravel app from Rust, behind one domain. PHP keeps serving everything else.

This crate is the Rust side of [laneshift](https://github.com/dply-io/laneshift): it shares sessions, auth, CSRF,
cache, locks and queues with Laravel by reading and writing the same formats in Redis and SQL.

```toml
[dependencies]
laneshift = { version = "0.4", features = ["axum"] }
```

```rust
let cfg = laneshift::Config::load_from_root("/var/www/app")?;   // storage/laneshift/config.json + env fallbacks
let ls = laneshift::Laneshift::connect(cfg).await?;             // Redis and the database, if the config names them
```

The Laravel app needs the matching package and the proxy:
[add it to your app](https://github.com/dply-io/laneshift#add-it-to-your-app).

- [Rust API reference](https://github.com/dply-io/laneshift/blob/main/docs/reference/rust.md)
- [Compatibility](https://github.com/dply-io/laneshift/blob/main/docs/compatibility.md)

Early (0.x): test it before putting it in front of production traffic.

MIT licensed.
