//! The worker rules of Illuminate\Queue\Worker: backoff, retryUntil, tries, queue:pause, maintenance mode.
mod common;
use common::*;
use laneshift::{Laneshift, Value};
use serde_json::{json, Value as J};

struct Env {
    l: Laneshift,
    q: String,
    down: std::path::PathBuf,
    conn: redis::aio::MultiplexedConnection,
}

async fn env() -> Env {
    let db = std::env::temp_dir().join(format!("laneshift-qw-{}.sqlite", rid()));
    std::fs::File::create(&db).unwrap();
    let down = db.with_extension("down");
    let l = ls(json!({"redis": {"url": redis_url(), "prefix": "qw:"}, "database": {"url": format!("sqlite://{}", db.display())},
        "maintenance": {"driver": "file", "file": down}}))
    .await;
    sqlx::query("CREATE TABLE failed_jobs (id INTEGER PRIMARY KEY AUTOINCREMENT, uuid VARCHAR NOT NULL, connection TEXT NOT NULL, queue TEXT NOT NULL, payload TEXT NOT NULL, exception TEXT NOT NULL, failed_at DATETIME)")
        .execute(l.db().unwrap())
        .await
        .unwrap();
    let conn = redis::Client::open(redis_url()).unwrap().get_multiplexed_async_connection().await.unwrap();
    Env { l, q: format!("w{}", rid()), down, conn }
}

impl Env {
    /// Queue a payload shaped like Laravel's `createObjectPayload`, with `over` replacing fields.
    async fn push(&mut self, over: J) {
        let mut p = json!({"uuid": "u1", "id": "u1", "displayName": "x", "maxTries": null, "backoff": null, "retryUntil": null,
            "attempts": 0, "data": {"lane": "rust", "handler": "h", "args": 1}});
        for (k, v) in over.as_object().unwrap() {
            p[k] = v.clone();
        }
        redis::cmd("RPUSH").arg(format!("qw:queues:{}", self.q)).arg(p.to_string()).query_async::<()>(&mut self.conn).await.unwrap();
    }

    /// Work once; did the handler run?
    async fn worked(&self, queue: laneshift::Queue, fail: bool) -> bool {
        let ran = std::sync::atomic::AtomicBool::new(false);
        queue
            .work_once(&self.q, |_| {
                ran.store(true, std::sync::atomic::Ordering::SeqCst);
                async move { if fail { Err("no".to_string()) } else { Ok(()) } }
            })
            .await
            .unwrap();
        ran.into_inner()
    }
}

#[tokio::test]
async fn follows_the_jobs_backoff_tries_and_retry_until() {
    let now = chrono::Utc::now().timestamp();
    // name, payload, handler runs, release delay (-1: not released), failed
    for (name, over, ran, delay, failed) in [
        ("backoff string", json!({"maxTries": 3, "backoff": "30"}), true, 30, 0),
        ("backoff list, second attempt", json!({"maxTries": 9, "backoff": "10,20", "attempts": 1}), true, 20, 0),
        ("backoff list, past its end", json!({"maxTries": 9, "backoff": "10,20", "attempts": 5}), true, 20, 0),
        ("no backoff: the delay", json!({"maxTries": 3, "delay": 7}), true, 7, 0),
        ("retryUntil, no tries", json!({"retryUntil": now + 600, "attempts": 4}), true, 0, 0),
        ("retryUntil beats maxTries", json!({"retryUntil": now + 600, "maxTries": 1, "attempts": 4}), true, 0, 0),
        ("retryUntil passed", json!({"retryUntil": now - 5, "maxTries": 9}), false, -1, 1),
        ("maxTries 0 is unlimited", json!({"maxTries": 0, "attempts": 50}), true, 0, 0),
        ("over maxTries is not run", json!({"maxTries": 2, "attempts": 2}), false, -1, 1),
        ("one try by default", json!({}), true, -1, 1),
    ] {
        let mut e = env().await;
        e.push(over).await;
        let at = chrono::Utc::now().timestamp();
        assert_eq!(e.worked(e.l.queue().unwrap(), true).await, ran, "{name}: ran");
        let z: Vec<(String, i64)> =
            redis::cmd("ZRANGE").arg(format!("qw:queues:{}:delayed", e.q)).arg(0).arg(-1).arg("WITHSCORES").query_async(&mut e.conn).await.unwrap();
        let got = z.first().map_or(-1, |x| x.1 - at);
        assert!((delay - 1..=delay + 1).contains(&got), "{name}: delay {got}");
        assert_eq!(e.l.queue().unwrap().failed_count("u1").await.unwrap(), failed, "{name}: failed");
    }
}

#[tokio::test]
async fn pop_takes_the_notify_entry() {
    let e = env().await;
    e.l.queue().unwrap().push(&e.q, "x", "h", &json!(1), None).await.unwrap();
    assert!(e.worked(e.l.queue().unwrap(), false).await);
    let n: i64 = redis::cmd("LLEN").arg(format!("qw:queues:{}:notify", e.q)).query_async(&mut e.conn.clone()).await.unwrap();
    assert_eq!(n, 0);
}

#[tokio::test]
async fn a_paused_queue_is_left_alone() {
    let mut e = env().await;
    e.push(json!({})).await;
    let cache = e.l.cache().unwrap();
    for key in [format!("illuminate:queue:paused:redis:{}", e.q), "illuminate:queues:paused".into()] {
        cache.forever(&key, &Value::Bool(true)).await.unwrap();
        assert!(!e.worked(e.l.queue().unwrap(), false).await, "{key}");
        cache.forget(&key).await.unwrap();
    }
    assert!(e.worked(e.l.queue().unwrap(), false).await, "resumed");
}

#[tokio::test]
async fn waits_during_maintenance_unless_forced() {
    let mut e = env().await;
    e.push(json!({})).await;
    for body in [r#"{"status":503}"#, "{corrupt"] {
        std::fs::write(&e.down, body).unwrap();
        assert!(!e.worked(e.l.queue().unwrap(), false).await, "{body}");
    }
    assert!(e.worked(e.l.queue().unwrap().force(), false).await, "--force");
}
