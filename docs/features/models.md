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
```rust [Rust]
// uses the generated lanes/rust/src/models.rs
let posts = sqlx::query_as::<_, Post>("select * from posts where published").fetch_all(&pool).await?;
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
| datetime | `chrono::DateTime<Utc>` | `time.Time` |
| json / array | `serde_json::Value` | `json.RawMessage` |
| decimal | `String` | `string` |

Decimals are strings on purpose, to avoid float rounding.

### Example output

::: code-group
```php [PHP]
class Post extends Model {
    protected $casts = ['published' => 'boolean', 'meta' => 'array', 'price' => 'decimal:2'];
}
```
```rust [Rust]
#[derive(Debug, Serialize, Deserialize, sqlx::FromRow)]
pub struct Post {
    pub id: i64,
    pub published: bool,
    pub meta: serde_json::Value,
    pub price: String,
    pub created_at: chrono::DateTime<chrono::Utc>,
}
let posts = sqlx::query_as::<_, Post>("select * from posts where published").fetch_all(&pool).await?;
```
```go [Go]
type Post struct {
    ID        int64           `db:"id" json:"id"`
    Published bool            `db:"published" json:"published"`
    Meta      json.RawMessage `db:"meta" json:"meta"`
    Price     string          `db:"price" json:"price"`
    CreatedAt time.Time       `db:"created_at" json:"created_at"`
}
```
:::

Generated files are overwritten on each run. Do not edit them.

::::
