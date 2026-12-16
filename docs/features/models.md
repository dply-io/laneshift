# Model import

Generate Rust and Go structs from your Eloquent models, so you do not type them twice.

::: info At a glance
- **Does:** reads your Eloquent models and writes matching Rust and Go structs.
- **Need it when:** a lane reads the same tables and you do not want to type each model twice.
- **Start with:** `php artisan laneshift:models`
:::

## Do this

::: code-group
```bash [PHP]
# in your terminal; your models stay as they are
php artisan laneshift:models
```
<!-- not-checked: uses the generated models.rs -->
```rust [Rust]
// uses the generated lanes/rust/src/models.rs
let sql = format!("select {} from {} where published", Post::COLUMNS, Post::TABLE);
let posts = sqlx::query_as::<_, Post>(sqlx::AssertSqlSafe(sql)).fetch_all(ls.db().unwrap()).await?;
```
```go [Go]
// generated: lanes/go/models/models.go
var post models.Post
```
:::

## Check it works

The command prints `Wrote ...` for each file. Open them: there is one struct per model.

::: warning Common mistakes
- **Your edits to a generated file vanish** — generated files are overwritten on each run. Do not edit them; change the model and re-run. [Limits](/reference/limits#model-import)
:::

## Try it

Paste a `CREATE TABLE` or a migration and get Rust and Go structs.

<TryIt>

<ModelImport/>

</TryIt>

:::: details How it matches Laravel

Reads your Eloquent models and database schema and writes typed structs for the lanes:

- `lanes/rust/src/models.rs`: serde + sqlx `FromRow`
- `lanes/go/models/models.go`: struct tags `db:"" json:""`

| Cast / column | Rust | Go |
|---|---|---|
| int | `i64` | `int64` |
| bool | `bool` | `bool` |
| `datetime` cast, timestamps | `DateTime` | `DateTime` |
| `date` cast | `Date` | `Date` |
| `array` / `json` | `Json` | `JSON` |
| `boolean` | `Bool` | `bool` |
| `decimal:N` cast | `Decimal<N>` | `DecimalN` |
| date or time column without a cast | `String` | `DateTimeString` / `DateString` |

The capitalised types are written into the generated file. They scan what the database holds and print what Eloquent prints: times as `2026-01-02T03:04:05.000000Z`, converted from `app.timezone`, and `decimal:N` as a string with N places. Custom cast formats and `serializeDate` overrides are not followed. The test behind this runs on SQLite; the MySQL and Postgres column lists are not tested.

A Rust lane needs `serde` (`derive`), `serde_json` (`preserve_order`), `chrono`, `sqlx` 0.9 (`derive`, also with `default-features = false`), and `chrono-tz` when `app.timezone` is not UTC. Read through `ls.db()` with `Model::COLUMNS`, not `select *`: `sqlx::Any` refuses a result set with a `datetime` or `boolean` column. A typed pool such as `SqlitePool` accepts `select *`.

### Example output

::: code-group
```php [PHP]
class Post extends Model {
    protected $casts = ['published' => 'boolean', 'meta' => 'array', 'price' => 'decimal:2'];
}
```
<!-- not-checked: the types are declared in the generated file -->
```rust [Rust]
#[derive(Debug, Serialize, Deserialize, sqlx::FromRow)]
pub struct Post {
    pub id: i64,
    pub published: Bool,
    pub meta: Json,
    pub price: Decimal<2>,
    pub created_at: DateTime,
}
```
<!-- not-checked: the types are declared in the generated file -->
```go [Go]
type Post struct {
    ID        int64           `db:"id" json:"id"`
    Published bool            `db:"published" json:"published"`
    Meta      JSON            `db:"meta" json:"meta"`
    Price     Decimal2        `db:"price" json:"price"`
    CreatedAt DateTime        `db:"created_at" json:"created_at"`
}
```
:::

Generated files are overwritten on each run. Do not edit them.

::::
