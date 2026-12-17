//! A UUID user keeps the login on the lane while the app uses `AuthenticateSession`, and loses it when the password
//! changes.

use laneshift::{Config, Laneshift};
use laneshift_laravel::PhpSessions;
use laravel::Application;
use laravel::auth::{Auth, Authenticatable, UserProvider};
use laravel::hash::PasswordHash;
use laravel::prelude::*;
use laravel::testing::prelude::*;
use sqlx::Row;

const ID: &str = "0f8b6c1e-2222-4f9a-9c3d-aaaaaaaaaaaa";

#[derive(Clone)]
pub struct User {
    id: String,
    password: PasswordHash,
}

impl User {
    fn new() -> Self {
        Self { id: ID.into(), password: PasswordHash::from("$2y$old") }
    }
}

impl Authenticatable for User {
    type Id = String;
    const LOGIN_FIELD: &'static str = "email";
    fn auth_id(&self) -> String {
        self.id.clone()
    }
    fn auth_password(&self) -> Option<&PasswordHash> {
        Some(&self.password)
    }
    fn remember_token(&self) -> Option<&str> {
        None
    }
}

#[derive(Default)]
struct Users;

impl UserProvider for Users {
    type User = User;
    async fn find(&self, id: &String) -> laravel::Result<Option<User>> {
        Ok((id == ID).then(User::new))
    }
    async fn find_for_login(&self, _: &str) -> laravel::Result<Option<User>> {
        Ok(Some(User::new()))
    }
    async fn update_password(&self, _: &User, _: &PasswordHash) -> laravel::Result<()> {
        Ok(())
    }
    async fn update_remember_token(&self, _: &User, _: &str) -> laravel::Result<()> {
        Ok(())
    }
}

async fn login(auth: Auth<User>) -> laravel::Result<&'static str> {
    auth.login(&User::new()).await?;
    Ok("ok")
}

async fn me(auth: Auth<User>) -> laravel::Result<String> {
    Ok(auth.user().await?.map_or_else(|| "guest".to_string(), |u| u.id.clone()))
}

#[tokio::test]
async fn a_uuid_user_stays_logged_in_with_authenticate_session() {
    sqlx::any::install_default_drivers();
    let dir = std::env::temp_dir().join(format!("laneshift-laravel-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    let url = format!("sqlite://{}?mode=rwc", dir.join("db.sqlite").display());
    let db = sqlx::AnyPool::connect(&url).await.unwrap();
    for q in [
        "CREATE TABLE users (id TEXT PRIMARY KEY, password TEXT)".to_string(),
        format!("INSERT INTO users VALUES ('{ID}', '$2y$old')"),
        "CREATE TABLE sessions (id TEXT PRIMARY KEY, user_id TEXT, ip_address TEXT, user_agent TEXT, payload TEXT, last_activity INTEGER)".to_string(),
    ] {
        sqlx::query(sqlx::AssertSqlSafe(q)).execute(&db).await.unwrap();
    }
    let key = "base64:a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s=";
    let config = serde_json::json!({
        "app_key": key,
        "session": {"driver": "database", "authenticate_session": true, "users": {"table": "users", "id": "id", "password": "password"}},
        "database": {"url": url},
    });
    let shift = Laneshift::connect(Config::from_json(&config.to_string()).unwrap()).await.unwrap();

    let store = shift.clone();
    let app = Application::configure()
        .for_testing(env!("CARGO_MANIFEST_DIR"))
        .with_envs([("APP_KEY", key), ("SESSION_DRIVER", "database"), ("SESSION_COOKIE", "s")])
        .with_auth(|auth, _| {
            auth.session::<Users>();
        })
        .with_services(move |app| {
            let store = store.clone();
            app.sessions().extend("database", move |_| {
                let shift = store.clone();
                async move {
                    let db = shift.db().unwrap().clone();
                    PhpSessions::new(shift, move |id| {
                        let db = db.clone();
                        async move {
                            let row = sqlx::query("SELECT password FROM users WHERE id = ?").bind(id).fetch_optional(&db).await;
                            Ok(row.unwrap().map(|r| r.get::<String, _>(0)))
                        }
                    })
                }
            });
            app.instance(Users);
        })
        .with_routing(|routing, _| {
            routing.web(|route: &mut Router| {
                route.get("/login", login);
                route.get("/me", me);
            });
        })
        .create();

    let response = app.get("/login").await;
    response.assert_ok();
    let next = app.get("/me").with_cookies_from(&response).await;
    next.assert_ok().assert_see(ID);
    // the row is PHP's: the user's id and the password hash AuthenticateSession checks
    let row = sqlx::query("SELECT user_id FROM sessions").fetch_one(&db).await.unwrap();
    assert_eq!(row.get::<Option<String>, _>(0).as_deref(), Some(ID));

    sqlx::query("UPDATE users SET password = '$2y$new'").execute(&db).await.unwrap();
    app.get("/me").with_cookies_from(&response).await.assert_see("guest");
    let _ = std::fs::remove_dir_all(dir);
}
