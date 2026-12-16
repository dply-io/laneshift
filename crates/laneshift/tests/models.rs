//! Generated models against a SQLite database Laravel made: the crate's own pool and a typed one read the rows, and
//! serialize them as Eloquent did. The files in golden/ come from tests/ModelsGoldenTest.php.
#[path = "golden/models.rs"]
mod models;

use laneshift::{Config, Laneshift};
use models::Product;

#[tokio::test]
async fn generated_models_round_trip_sqlite() {
    let file = std::env::temp_dir().join(format!("laneshift-models-{}.sqlite", std::process::id()));
    std::fs::write(&file, "").unwrap();
    let url = format!("sqlite://{}", file.display());
    let config: Config = serde_json::from_value(serde_json::json!({
        "app_key": "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
        "cipher": "AES-256-CBC",
        "database": {"url": url},
    }))
    .unwrap();
    let ls = Laneshift::connect(config).await.unwrap();
    let db = ls.db().unwrap();
    for statement in include_str!("golden/seed.sql").split(";\n").filter(|s| !s.trim().is_empty()) {
        sqlx::query(statement).execute(db).await.unwrap();
    }
    let expected: serde_json::Value = serde_json::from_str(include_str!("golden/expected.json")).unwrap();

    let sql = format!("select {} from {} order by id", Product::COLUMNS, Product::TABLE);
    let rows = sqlx::query_as::<_, Product>(sqlx::AssertSqlSafe(sql.clone())).fetch_all(db).await.unwrap();
    assert_eq!(serde_json::to_value(&rows).unwrap(), expected);

    let typed = sqlx::SqlitePool::connect(&url).await.unwrap();
    let rows = sqlx::query_as::<_, Product>("select * from products order by id").fetch_all(&typed).await.unwrap();
    assert_eq!(serde_json::to_value(&rows).unwrap(), expected);
    let _ = std::fs::remove_file(file);
}
