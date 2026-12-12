//! The demo's Rust lane: the console page, who is logged in, and a shared cache entry.
use std::{
    collections::HashMap,
    env,
    sync::{Arc, LazyLock},
    time::{Duration, Instant},
};

use axum::{
    extract::{Path, Request, State},
    http::{header, HeaderMap, Method, StatusCode},
    middleware::{self, Next},
    response::{Html, IntoResponse, Redirect, Response},
    routing::get,
    Form, Json, Router,
};
use laneshift_adonis::{redis, request_headers, Adonis, Cache, Config, Driver, Error, Session};
use serde_json::{json, Value};

// The templates in console/ are shared with AdonisJS and the Go lane.
const PAGE: &str = include_str!("../../../console/page.html");
const CSS: &str = include_str!("../../../console/console.css");

/// This process's lane name.
fn lane() -> &'static str {
    static LANE: LazyLock<String> =
        LazyLock::new(|| env::var("LANESHIFT_LANE").unwrap_or_else(|_| "rust".into()));
    &LANE
}

/// The `request` capability: echo the request id and continue the trace.
async fn trace(request: Request, next: Next) -> Response {
    let add = request_headers(request.headers());
    let mut response = next.run(request).await;
    response.headers_mut().extend(add);
    response
}

struct App {
    adonis: Adonis,
    cache: Cache,
    /// The app's sqlite file.
    database: String,
    /// `SESSION_DRIVER`
    driver: String,
}

type Reply = (StatusCode, Json<Value>);

fn ok(body: Value) -> Reply {
    (StatusCode::OK, Json(body))
}

fn server_error(e: impl std::fmt::Display) -> Reply {
    eprintln!("error: {e}");
    fail(StatusCode::INTERNAL_SERVER_ERROR, "Server Error")
}

fn fail(status: StatusCode, message: &str) -> Reply {
    (status, Json(json!({ "lane": lane(), "message": message })))
}

impl App {
    async fn session(&self, headers: &HeaderMap) -> Result<Session, Error> {
        if self.driver != "database" {
            return self.adonis.session(headers).await;
        }
        let id = self.adonis.session_id(headers)?;
        // knex stores a Date in sqlite as epoch milliseconds.
        // ponytail: a blocking one-row read per request; use a pool for real traffic.
        let data: String = rusqlite::Connection::open(&self.database)
            .and_then(|db| {
                db.query_row(
                    "SELECT data FROM sessions WHERE id = ?1 AND expires_at > unixepoch('subsec') * 1000",
                    [&id],
                    |row| row.get(0),
                )
            })
            .map_err(|_| Error::NoSession)?;
        self.adonis.decode(&id, &data)
    }

    fn email(&self, user: &str) -> Result<String, Reply> {
        rusqlite::Connection::open(&self.database)
            .and_then(|db| {
                db.query_row("SELECT email FROM users WHERE id = ?1", [user], |row| {
                    row.get(0)
                })
            })
            .map_err(server_error)
    }

    /// The logged-in user, with CSRF checked on unsafe methods.
    async fn auth(
        &self,
        method: &Method,
        headers: &HeaderMap,
        field: Option<&str>,
    ) -> Result<String, Reply> {
        let session = match self.session(headers).await {
            Ok(session) => session,
            Err(Error::NoSession) => {
                return Err(fail(StatusCode::UNAUTHORIZED, "Unauthenticated."))
            }
            Err(e) => return Err(server_error(e)),
        };
        let user = session
            .user_id()
            .ok_or_else(|| fail(StatusCode::UNAUTHORIZED, "Unauthenticated."))?;
        if !self
            .adonis
            .verify_csrf(method, headers, field, Some(&session))
        {
            return Err(fail(StatusCode::FORBIDDEN, "Invalid CSRF token."));
        }
        Ok(user)
    }
}

async fn whoami(State(app): State<Arc<App>>, headers: HeaderMap) -> Result<Reply, Reply> {
    let user = app.auth(&Method::GET, &headers, None).await?;
    let email = app.email(&user)?;
    Ok(ok(
        json!({ "lane": lane(), "userId": user, "email": email }),
    ))
}

/// The console page, for browsers: a guest is sent to AdonisJS to log in.
async fn console(State(app): State<Arc<App>>, headers: HeaderMap) -> Response {
    let started = Instant::now();
    let session = match app.session(&headers).await {
        Ok(session) => session,
        Err(Error::NoSession) => return Redirect::to("/").into_response(),
        Err(e) => return server_error(e).into_response(),
    };
    let Some(user) = session.user_id() else {
        return Redirect::to("/").into_response();
    };
    let email = match app.email(&user) {
        Ok(email) => email,
        Err(reply) => return reply.into_response(),
    };
    let ms = format!("{:.1}", started.elapsed().as_secs_f64() * 1000.0);
    let values = [
        ("lane", lane()),
        ("runtime", "Rust · axum"),
        ("email", &email),
        ("userId", &user),
        ("sessionId", session.id.get(..8).unwrap_or(&session.id)),
        ("driver", &app.driver),
        ("csrf", &session.csrf_token().unwrap_or_default()),
        ("ms", &ms),
    ];
    let mut page = PAGE.replace("{{css}}", CSS);
    for (name, value) in values {
        page = page.replace(&format!("{{{{{name}}}}}"), &escape(value));
    }
    ([(header::CACHE_CONTROL, "no-store")], Html(page)).into_response()
}

/// `{` too, so a value can never look like a later placeholder.
fn escape(value: &str) -> String {
    value
        .chars()
        .map(|c| match c {
            '&' | '<' | '>' | '"' | '\'' | '{' => format!("&#{};", c as u32),
            _ => c.to_string(),
        })
        .collect()
}

async fn cache_get(
    State(app): State<Arc<App>>,
    Path(key): Path<String>,
    headers: HeaderMap,
) -> Result<Reply, Reply> {
    app.auth(&Method::GET, &headers, None).await?;
    let value = app.cache.get(&key).await.map_err(server_error)?;
    Ok(ok(json!({ "lane": lane(), "value": value })))
}

async fn cache_put(
    State(app): State<Arc<App>>,
    Path(key): Path<String>,
    headers: HeaderMap,
    Form(form): Form<HashMap<String, String>>,
) -> Result<Reply, Reply> {
    let field = form.get("_csrf").map(String::as_str);
    app.auth(&Method::POST, &headers, field).await?;
    let value = json!(form.get("value").cloned().unwrap_or_default());
    app.cache
        .put(&key, &value, Duration::from_secs(300))
        .await
        .map_err(server_error)?;
    Ok(ok(json!({ "lane": lane(), "ok": true })))
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let var = |name: &str| env::var(name).map_err(|_| format!("{name} is not set"));
    let client = redis::Client::open(format!(
        "redis://{}:{}/{}",
        var("REDIS_HOST")?,
        var("REDIS_PORT")?,
        var("REDIS_DB")?
    ))?;
    let conn = redis::aio::ConnectionManager::new(client).await?;
    let prefix = var("REDIS_KEY_PREFIX")?;
    let session_driver = var("SESSION_DRIVER")?;
    let driver = match session_driver.as_str() {
        "cookie" => Driver::Cookie,
        "redis" => Driver::Redis {
            conn: conn.clone(),
            key_prefix: prefix.clone(),
        },
        "database" => Driver::Database,
        other => return Err(format!("unsupported SESSION_DRIVER {other}").into()),
    };
    let app = Arc::new(App {
        adonis: Adonis::new(Config::new(var("APP_KEY")?, driver))?,
        cache: Cache::new(conn, &prefix),
        database: format!("../../tmp/{}", var("DB_DATABASE")?),
        driver: session_driver,
    });

    let router = Router::new()
        .route(
            "/__laneshift/health",
            get(|| async { Json(json!({ "ok": true, "lane": lane() })) }),
        )
        .route("/console", get(console))
        .route("/whoami", get(whoami))
        .route("/cache/{key}", get(cache_get).post(cache_put))
        .layer(middleware::from_fn(trace))
        .with_state(app);
    let port = env::var("RUST_PORT").unwrap_or_else(|_| "18622".into());
    let listener = tokio::net::TcpListener::bind(format!("127.0.0.1:{port}")).await?;
    axum::serve(listener, router).await?;
    Ok(())
}
