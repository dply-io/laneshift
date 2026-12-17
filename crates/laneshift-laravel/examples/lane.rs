//! A small Laravel Rust app as a laneshift lane: login, logout and session routes under `/lane`, and the proxy
//! health route. Reads `LANESHIFT_CONFIG`; the framework reads its own environment (`APP_KEY`, `SESSION_DRIVER`,
//! `SERVER_PORT`). `LANE_READ_ONLY=1` for a lane marked `read_only_session`.

use std::time::Duration;

use laneshift::{Config, Laneshift};
use laneshift_laravel::{PhpSessions, Remember};
use laravel::Application;
use laravel::auth::{Auth, Authenticatable, UserProvider};
use laravel::hash::{Password, PasswordHash};
use laravel::http::Response;
use laravel::prelude::*;
use laravel::session::Session;
use serde_json::{Value, json};
use sqlx::Row;
use tokio::sync::OnceCell;

async fn shift() -> laravel::Result<Laneshift> {
    static SHIFT: OnceCell<Laneshift> = OnceCell::const_new();
    SHIFT
        .get_or_try_init(|| async {
            let config = Config::load(std::env::var("LANESHIFT_CONFIG")?)?;
            Ok::<_, laravel::Error>(Laneshift::connect(config).await?)
        })
        .await
        .cloned()
}

fn db(shift: &Laneshift) -> laravel::Result<&sqlx::AnyPool> {
    shift.db().ok_or_else(|| laravel::Error::msg("no database"))
}

/// The n-th bind parameter: PostgreSQL numbers them.
fn ph(shift: &Laneshift, n: usize) -> String {
    if shift.config().database.url.starts_with("postgres") { format!("${n}") } else { "?".into() }
}

/// A user by `id` or by `email`.
async fn user(column: &str, value: String) -> laravel::Result<Option<User>> {
    let shift = shift().await?;
    let sql = format!("select id, password from users where {column} = {} and deleted_at is null", ph(&shift, 1));
    let q = sqlx::query(sqlx::AssertSqlSafe(sql));
    let q = if column == "id" { q.bind(value.parse::<i64>().unwrap_or(0)) } else { q.bind(value) };
    let row = q.fetch_optional(db(&shift)?).await?;
    Ok(row.map(|r| User { id: r.get(0), password: r.get::<Option<String>, _>(1).map(|hash| PasswordHash::from(hash.as_str())) }))
}

async fn update(column: &str, value: &str, id: i64) -> laravel::Result<()> {
    let shift = shift().await?;
    let sql = format!("update users set {column} = {} where id = {}", ph(&shift, 1), ph(&shift, 2));
    sqlx::query(sqlx::AssertSqlSafe(sql)).bind(value.to_string()).bind(id).execute(db(&shift)?).await?;
    Ok(())
}

#[derive(Clone)]
pub struct User {
    id: i64,
    password: Option<PasswordHash>,
}

impl Authenticatable for User {
    type Id = i64;
    const LOGIN_FIELD: &'static str = "email";
    fn auth_id(&self) -> i64 {
        self.id
    }
    fn auth_password(&self) -> Option<&PasswordHash> {
        self.password.as_ref()
    }
    // No token, so the framework's own "remember me" stays off: PHP could not read or end its cookie.
    // laneshift's `Remember` sets PHP's instead. Logout still writes a new remember_token, which ends PHP's cookies.
    fn remember_token(&self) -> Option<&str> {
        None
    }
}

#[derive(Default)]
struct Users;

impl UserProvider for Users {
    type User = User;
    async fn find(&self, id: &i64) -> laravel::Result<Option<User>> {
        user("id", id.to_string()).await
    }
    async fn find_for_login(&self, email: &str) -> laravel::Result<Option<User>> {
        user("email", email.to_string()).await
    }
    async fn update_password(&self, user: &User, hash: &PasswordHash) -> laravel::Result<()> {
        update("password", hash.as_str(), user.id).await
    }
    async fn update_remember_token(&self, user: &User, token: &str) -> laravel::Result<()> {
        update("remember_token", token, user.id).await
    }
}

#[laravel::query]
#[derive(Default)]
struct Input {
    email: Option<String>,
    password: Option<String>,
    remember: Option<String>,
    id: Option<String>,
    key: Option<String>,
    value: Option<String>,
    regenerate: Option<String>,
}

async fn me(auth: Auth<User>, session: Session) -> laravel::Result<Response> {
    let user = auth.user().await?;
    let mut data = session.all();
    data.remove("_laneshift");
    Ok(Json(json!({"user": user.map(|u| u.id), "token": session.token(), "errors": session.get::<Value>("errors"), "session": data})).into_response())
}

fn ok() -> Response {
    Json(json!({"ok": true})).into_response()
}

async fn login(auth: Auth<User>, remember: Remember, Query(input): Query<Input>) -> laravel::Result<Response> {
    // no `.remember(true)`: the framework's remember cookie is one PHP cannot read
    auth.attempt(&input.email.unwrap_or_default(), &Password::from(input.password.unwrap_or_default())).await?;
    if input.remember.is_some() {
        remember.me();
    }
    Ok(ok())
}

/// A login without a password, as a magic link or social login does; this test app lets anyone ask.
async fn login_as(auth: Auth<User>, remember: Remember, Query(input): Query<Input>) -> laravel::Result<Response> {
    let user = user("id", input.id.unwrap_or_default()).await?.ok_or_else(|| laravel::Error::msg("no such user"))?;
    auth.login(&user).await?;
    if input.remember.is_some() {
        remember.me();
    }
    Ok(ok())
}

async fn logout(auth: Auth<User>) -> laravel::Result<Response> {
    auth.logout().await?;
    Ok(ok())
}

async fn logout_current(auth: Auth<User>) -> laravel::Result<Response> {
    auth.logout_current_device().await?;
    Ok(ok())
}

async fn password(auth: Auth<User>, Query(input): Query<Input>) -> laravel::Result<Response> {
    auth.update_password(&Password::from(input.password.unwrap_or_default())).await?;
    Ok(ok())
}

async fn put(session: Session, Query(input): Query<Input>) -> laravel::Result<Response> {
    session.put(&input.key.unwrap_or_default(), input.value.unwrap_or_default());
    if input.regenerate.is_some() {
        session.regenerate()?;
    }
    Ok(ok())
}

async fn forget(session: Session, Query(input): Query<Input>) -> Response {
    session.forget(&input.key.unwrap_or_default());
    ok()
}

async fn flash(session: Session) -> Response {
    session.flash("status", "from lane");
    session.flash("errors", json!({"default": {"name": ["lane says no"]}}));
    ok()
}

async fn slow(session: Session) -> Response {
    tokio::time::sleep(Duration::from_millis(1500)).await;
    session.put("slow", "done");
    ok()
}

async fn php_sessions() -> laravel::Result<PhpSessions> {
    let sessions = PhpSessions::new(shift().await?, |id| async move {
        Ok(user("id", id).await?.map(|u| u.password.map(|p| p.as_str().to_string()).unwrap_or_default()))
    })?;
    Ok(if std::env::var_os("LANE_READ_ONLY").is_some() { sessions.read_only() } else { sessions })
}

fn main() -> std::process::ExitCode {
    Application::configure()
        .with_auth(|auth, _| {
            auth.session::<Users>();
        })
        .with_services(|app| {
            app.sessions().extend("redis", |_| php_sessions());
            app.sessions().extend("database", |_| php_sessions());
            app.instance(Users);
            // what the guard middleware reads
            app.singleton(|_| php_sessions());
        })
        .with_middleware(|middleware, _| {
            middleware.web(|web| {
                web.append(laneshift_laravel::PhpGuard::<User>::default());
            });
        })
        .with_routing(|routing, _| {
            routing.web(|route: &mut Router| {
                route.get("/__laneshift/health", async || Json(json!({"ok": true, "lane": "rust"})));
                route.get("/lane/me", me);
                route.post("/lane/login", login);
                route.post("/lane/login-as", login_as);
                route.post("/lane/logout", logout);
                route.post("/lane/logout-current", logout_current);
                route.post("/lane/password", password);
                route.post("/lane/put", put);
                route.post("/lane/forget", forget);
                route.post("/lane/flash", flash);
                route.post("/lane/slow", slow);
            });
        })
        .create()
        .run()
}
