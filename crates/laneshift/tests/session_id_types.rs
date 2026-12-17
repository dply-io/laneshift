//! A session whose user id is not an int or a string logs in exactly whom PHP's `retrieveById` would find, and
//! nobody without a users table to ask.
use base64::{engine::general_purpose::STANDARD as B64, Engine};
use laneshift::session::{Session, LOGIN_KEY};
use laneshift::{Config, Laneshift};
use serde_json::{json, Value};

const ID: &str = "abcdefghijabcdefghijabcdefghijabcdefghij";

async fn load(dir: &std::path::Path, users: bool, login: &str) -> Session {
    let mut session = json!({"driver": "database"});
    if users {
        session["users"] = json!({"table": "users", "id": "id", "password": "password", "deleted_at": "deleted_at"});
    }
    let config = json!({"app_key": "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
        "database": {"url": format!("sqlite://{}/db.sqlite?mode=rwc", dir.display())}, "session": session});
    let ls = Laneshift::connect(Config::from_json(&config.to_string()).unwrap()).await.unwrap();
    // as text, so that the float and `-0` spellings reach the decoder as PHP writes them
    let payload = B64.encode(format!(r#"{{"{LOGIN_KEY}":{login},"big":1.0e+25,"zero":-0}}"#));
    sqlx::query("UPDATE sessions SET payload = ?, last_activity = strftime('%s','now')").bind(payload).execute(ls.db().unwrap()).await.unwrap();
    Session::load_by_id(&ls, ID).await.unwrap()
}

#[tokio::test]
async fn odd_user_ids_are_who_php_finds() {
    sqlx::any::install_default_drivers();
    let dir = std::env::temp_dir().join(format!("laneshift-id-types-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    let pool = sqlx::AnyPool::connect(&format!("sqlite://{}/db.sqlite?mode=rwc", dir.display())).await.unwrap();
    for sql in [
        "CREATE TABLE users (id INTEGER PRIMARY KEY, password TEXT, deleted_at TEXT)".to_string(),
        "INSERT INTO users VALUES (1, 'x', NULL), (2, 'x', 'yesterday')".to_string(),
        "CREATE TABLE sessions (id TEXT PRIMARY KEY, payload TEXT, last_activity INTEGER)".to_string(),
        format!("INSERT INTO sessions VALUES ('{ID}', '', 0)"),
    ] {
        sqlx::query(sqlx::AssertSqlSafe(sql)).execute(&pool).await.unwrap();
    }

    for (login, user) in [
        ("1.0", Some("1")),
        ("true", Some("1")),
        ("[1]", Some("1")),
        (r#"[[],[1,9]]"#, Some("1")),
        ("1.5", None),
        ("2.0", None), // soft deleted
        ("false", None),
        (r#""""#, None),
        ("[]", None),
        ("[null]", None),
        ("null", None),
    ] {
        assert_eq!(load(&dir, true, login).await.user_id.as_deref(), user, "{login}");
        assert_eq!(load(&dir, false, login).await.user_id, None, "{login} without a users table");
    }

    // PHP reads its own floats back, and its "-0" as the int 0
    let session = load(&dir, false, "1").await;
    let data: Value = session.data().to_json();
    assert_eq!(data["big"].as_f64(), Some(1.0e25));
    assert_eq!(data["zero"], json!(0));
    let _ = std::fs::remove_dir_all(dir);
}
