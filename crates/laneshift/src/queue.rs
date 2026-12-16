//! Laravel Redis queue bridge: push/pop/reserve/release/fail in Laravel's own key layout and payload JSON.
use crate::{php, Error, Laneshift, Result, Value};
use redis::aio::ConnectionManager;
use serde_json::{json, Value as J};
use sqlx::Row;
use std::{future::Future, time::Duration};

pub const RUN_LANE_JOB: &str = "Laneshift\\Bridge\\RunLaneJob";

/// A lane job popped from Redis. `args` is the handler's data as JSON.
#[derive(Debug, Clone)]
pub struct Job {
    pub id: String,
    pub uuid: String,
    pub queue: String,
    pub lane: String,
    pub handler: String,
    pub args: J,
    pub attempts: i64,
    pub payload: J,
}

#[derive(Clone)]
pub struct Queue {
    ls: Laneshift,
    conn: ConnectionManager,
    lane: String,
    force: bool,
}

const PUSH: &str = "redis.call('rpush', KEYS[1], ARGV[1]) redis.call('rpush', KEYS[2], 1)";

// From Illuminate\Queue\LuaScripts (pop; migrate).
const POP: &str = r#"
local job = redis.call('lpop', KEYS[1])
local reserved = false
if(job ~= false) then
    reserved = cjson.decode(job)
    reserved['attempts'] = reserved['attempts'] + 1
    reserved = cjson.encode(reserved)
    redis.call('zadd', KEYS[2], ARGV[1], reserved)
    redis.call('lpop', KEYS[3])
end
return {job, reserved}"#;
const MIGRATE: &str = r#"
local val = redis.call('zrangebyscore', KEYS[1], '-inf', ARGV[1])
if(next(val) ~= nil) then
    redis.call('zremrangebyscore', KEYS[1], '-inf', ARGV[1])
    for i = 1, #val, 100 do
        redis.call('rpush', KEYS[2], unpack(val, i, math.min(i+99, #val)))
        for j = i, math.min(i+99, #val) do
            redis.call('rpush', KEYS[3], 1)
        end
    end
end
return val"#;

fn now() -> i64 {
    chrono::Utc::now().timestamp()
}

impl Queue {
    pub(crate) fn new(ls: &Laneshift, lane: &str) -> Result<Self> {
        Ok(Self { ls: ls.clone(), conn: ls.redis()?, lane: lane.into(), force: false })
    }

    /// Work even in maintenance mode (`queue:work --force`).
    pub fn force(mut self) -> Self {
        self.force = true;
        self
    }

    /// No job may be taken: the app is down or the queue is paused (`Worker::daemonShouldRun`, `getPausedQueues`).
    async fn idle(&self, queue: &str) -> Result<bool> {
        let cache = self.ls.cache()?;
        let m = &self.ls.config().maintenance;
        // as Laravel's active(): the down file or key exists, readable or not
        if !self.force && if m.driver == "cache" { cache.get(&m.key).await?.is_some() } else { std::path::Path::new(&m.file).exists() } {
            return Ok(true);
        }
        for key in ["illuminate:queues:paused".into(), format!("illuminate:queue:paused:redis:{queue}")] {
            if cache.get(&key).await?.is_some_and(|v| crate::flags::truthy(&v.to_json())) {
                return Ok(true);
            }
        }
        Ok(false)
    }

    fn key(&self, queue: &str, suffix: &str) -> String {
        format!("{}queues:{queue}{suffix}", self.ls.config().redis.prefix)
    }

    /// Push a job for this lane. Returns the job id.
    pub async fn push(&self, queue: &str, display_name: &str, handler: &str, data: &J, delay: Option<Duration>) -> Result<String> {
        self.push_to(&self.lane, queue, display_name, handler, data, delay).await
    }

    /// Push a job addressed to any lane (`rust`, `go`, ...). Laravel can also push these via `RunLaneJob`.
    pub async fn push_to(&self, lane: &str, queue: &str, display_name: &str, handler: &str, data: &J, delay: Option<Duration>) -> Result<String> {
        let id = uuid::Uuid::new_v4().to_string();
        let command = php::serialize(&Value::Object {
            class: RUN_LANE_JOB.into(),
            props: vec![
                ("lane".into(), Value::str(lane)),
                ("handler".into(), Value::str(handler)),
                ("args".into(), data.into()),
                ("connection".into(), Value::Null),
                ("queue".into(), Value::str(queue)),
                ("delay".into(), delay.map_or(Value::Null, |d| Value::Int(d.as_secs() as i64))),
                ("middleware".into(), Value::Array(vec![])),
                ("chained".into(), Value::Array(vec![])),
            ],
        });
        let payload = json!({
            "uuid": id, "displayName": display_name,
            "job": "Illuminate\\Queue\\CallQueuedHandler@call",
            "maxTries": null, "maxExceptions": null, "failOnTimeout": false, "backoff": null, "timeout": null, "retryUntil": null,
            "data": {"commandName": RUN_LANE_JOB, "command": String::from_utf8_lossy(&command), "batchId": null,
                     "lane": lane, "handler": handler, "args": data,
                     // the pop script re-encodes the payload with cjson ([] becomes {}, big integers lose digits); a
                     // string comes through byte for byte
                     "argsJson": serde_json::to_string(data)?},
            "createdAt": now(), "id": id, "attempts": 0, "delay": delay.map(|d| d.as_secs()),
        });
        let body = serde_json::to_string(&payload)?;
        let mut c = self.conn.clone();
        match delay {
            Some(d) => redis::cmd("ZADD").arg(self.key(queue, ":delayed")).arg(now() + d.as_secs() as i64).arg(body).query_async::<()>(&mut c).await?,
            // with the `:notify` entry, as Laravel pushes, so a blocking PHP worker wakes
            None => redis::Script::new(PUSH).key(self.key(queue, "")).key(self.key(queue, ":notify")).arg(body).invoke_async::<()>(&mut c).await?,
        }
        Ok(id)
    }

    async fn migrate(&self, from: &str, queue: &str) -> Result<()> {
        redis::Script::new(MIGRATE)
            .key(self.key(queue, from))
            .key(self.key(queue, ""))
            .key(self.key(queue, ":notify"))
            .arg(now())
            .invoke_async::<Vec<String>>(&mut self.conn.clone())
            .await?;
        Ok(())
    }

    /// Run until the future is dropped; poll every second when idle. Wrap in `tokio::select!` to stop.
    pub async fn work<F, Fut>(&self, queue: &str, handler: F) -> Result<()>
    where
        F: Fn(Job) -> Fut,
        Fut: Future<Output = std::result::Result<(), String>>,
    {
        loop {
            if !self.work_once(queue, &handler).await? {
                tokio::time::sleep(Duration::from_secs(1)).await;
            }
        }
    }

    /// Process at most one job. Returns whether a job was popped.
    pub async fn work_once<F, Fut>(&self, queue: &str, handler: F) -> Result<bool>
    where
        F: Fn(Job) -> Fut,
        Fut: Future<Output = std::result::Result<(), String>>,
    {
        if self.ls.db().is_none() {
            return Err(Error::Config("database.url (or DATABASE_URL) required for failed_jobs".into()));
        }
        if self.idle(queue).await? {
            return Ok(false);
        }
        let mut c = self.conn.clone();
        self.migrate(":delayed", queue).await?;
        self.migrate(":reserved", queue).await?;
        let (raw, reserved): (Option<String>, Option<String>) = redis::Script::new(POP)
            .key(self.key(queue, ""))
            .key(self.key(queue, ":reserved"))
            .key(self.key(queue, ":notify"))
            .arg(now() + self.ls.config().queue.retry_after)
            .invoke_async(&mut c)
            .await
            .or_else(|e| if e.kind() == redis::ErrorKind::TypeError { Ok((None, None)) } else { Err(e) })?;
        let (Some(raw), Some(reserved)) = (raw, reserved) else { return Ok(false) };
        let payload: J = serde_json::from_str(&reserved)?;
        let job = parse_job(queue, &payload);
        let rk = self.key(queue, ":reserved");
        if job.lane != self.lane {
            // Not ours: hand it back untouched in a second so its own lane (or PHP) can take it.
            redis::cmd("ZREM").arg(&rk).arg(&reserved).query_async::<()>(&mut c).await?;
            redis::cmd("ZADD").arg(self.key(queue, ":delayed")).arg(now() + 1).arg(raw).query_async::<()>(&mut c).await?;
            return Ok(true);
        }
        let ran = attempts_left(&payload, job.attempts, false);
        let outcome = if ran { handler(job.clone()).await } else { Err("MaxAttemptsExceededException: job has been attempted too many times".to_string()) };
        match outcome {
            Ok(()) => {
                redis::cmd("ZREM").arg(&rk).arg(&reserved).query_async::<()>(&mut c).await?;
            }
            Err(_) if ran && attempts_left(&payload, job.attempts, true) => {
                let backoff = backoff(&payload, job.attempts);
                redis::cmd("ZREM").arg(&rk).arg(&reserved).query_async::<()>(&mut c).await?;
                redis::cmd("ZADD").arg(self.key(queue, ":delayed")).arg(now() + backoff).arg(&reserved).query_async::<()>(&mut c).await?;
            }
            Err(e) => {
                self.fail(queue, &job.uuid, &reserved, &e).await?;
                redis::cmd("ZREM").arg(&rk).arg(&reserved).query_async::<()>(&mut c).await?;
            }
        }
        Ok(true)
    }

    async fn fail(&self, queue: &str, uuid: &str, payload: &str, exception: &str) -> Result<()> {
        let t = &self.ls.config().queue.failed_table;
        if !t.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_') {
            return Err(Error::Config("bad failed_jobs table name".into()));
        }
        let ph: Vec<String> = (1..=6).map(|n| self.ls.ph(n)).collect();
        let sql = format!("INSERT INTO {t} (uuid, connection, queue, payload, exception, failed_at) VALUES ({})", ph.join(", "));
        sqlx::query(sqlx::AssertSqlSafe(sql.clone()))
            .bind(uuid.to_string())
            .bind("redis".to_string())
            .bind(queue.to_string())
            .bind(payload.to_string())
            .bind(exception.to_string())
            .bind(chrono::Utc::now().format("%Y-%m-%d %H:%M:%S").to_string())
            .execute(self.ls.db().unwrap())
            .await?;
        Ok(())
    }

    /// Number of failed job rows for a uuid (handy for callers/tests).
    pub async fn failed_count(&self, uuid: &str) -> Result<i64> {
        let sql = format!("SELECT COUNT(*) FROM {} WHERE uuid = {}", self.ls.config().queue.failed_table, self.ls.ph(1));
        let row = sqlx::query(sqlx::AssertSqlSafe(sql.clone())).bind(uuid.to_string()).fetch_one(self.ls.db().ok_or_else(|| Error::Config("no database".into()))?).await?;
        Ok(row.try_get::<i64, _>(0).or_else(|_| row.try_get::<i32, _>(0).map(i64::from))?)
    }
}

/// How Laravel decides between trying a job and failing it: `retryUntil` when set, else `maxTries` (default 1,
/// 0: unlimited). `after` is the check made once an attempt has failed.
fn attempts_left(p: &J, attempts: i64, after: bool) -> bool {
    // cjson may write a timestamp back as 1.8e+09
    if let Some(until) = p["retryUntil"].as_f64().map(|t| t as i64).filter(|&t| t != 0) {
        return if after { now() < until } else { now() <= until };
    }
    let max = p["maxTries"].as_i64().unwrap_or(1);
    if after { max <= 0 || attempts < max } else { max == 0 || attempts <= max }
}

/// `Worker::calculateBackoff`: the payload's `"10,20,30"` (or else its delay) by attempt, the last repeating.
fn backoff(p: &J, attempts: i64) -> i64 {
    let v = if p["backoff"].is_null() { &p["delay"] } else { &p["backoff"] };
    let Some(s) = v.as_str() else { return v.as_f64().unwrap_or(0.0) as i64 };
    let steps: Vec<&str> = s.split(',').collect();
    let step = usize::try_from(attempts - 1).ok().and_then(|i| steps.get(i)).or(steps.last());
    step.and_then(|s| s.trim().parse().ok()).unwrap_or(0)
}

fn parse_job(queue: &str, p: &J) -> Job {
    let data = &p["data"];
    let command = data["command"].as_str().and_then(|c| php::unserialize(c.as_bytes()).ok());
    let from_cmd = |k: &str| command.as_ref().and_then(|c| c.get(k));
    let s = |k: &str| {
        data[k].as_str().map(String::from).or_else(|| from_cmd(k).and_then(|v| v.as_str()).map(String::from)).unwrap_or_default()
    };
    Job {
        id: p["id"].as_str().unwrap_or_default().into(),
        uuid: p["uuid"].as_str().unwrap_or_default().into(),
        queue: queue.into(),
        lane: s("lane"),
        handler: s("handler"),
        args: data["argsJson"].as_str().and_then(|a| serde_json::from_str(a).ok()).unwrap_or_else(|| {
            if data.get("args").is_some_and(|a| !a.is_null()) { data["args"].clone() } else { from_cmd("args").map(Value::to_json).unwrap_or(J::Null) }
        }),
        attempts: p["attempts"].as_i64().unwrap_or(0),
        payload: p.clone(),
    }
}
