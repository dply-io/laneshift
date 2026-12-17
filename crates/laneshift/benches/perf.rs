//! Request-path benchmarks. Needs Redis at $LANESHIFT_TEST_REDIS.
//! `cargo bench --bench perf`
use criterion::{criterion_group, criterion_main, Criterion};
use laneshift::{php, Config, Laneshift, Value};
use std::time::Duration;

fn bench(c: &mut Criterion) {
    let rt = tokio::runtime::Runtime::new().unwrap();
    let url = std::env::var("LANESHIFT_TEST_REDIS").expect("LANESHIFT_TEST_REDIS");
    let cfg = serde_json::json!({"app_key": "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=", "redis": {"url": url}, "cache": {"prefix": "perf_"}});
    let ls = rt.block_on(Laneshift::connect(Config::from_json(&cfg.to_string()).unwrap())).unwrap();

    let session: Value = (&serde_json::json!({"_token": "t".repeat(40), "_flash": {"old": [], "new": []},
        "login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d": 42, "cart": [1, 2, 3, 9.5, true, null]}))
        .into();
    c.bench_function("serialize", |b| b.iter(|| php::serialize(std::hint::black_box(&session))));

    let limiter = ls.rate_limiter().unwrap();
    let key = "0123456789abcdef0123456789abcdef";
    c.bench_function("throttle", |b| b.to_async(&rt).iter(|| async { limiter.throttle(key, i64::MAX, Duration::from_secs(60)).await.unwrap() }));
}

criterion_group!(benches, bench);
criterion_main!(benches);
