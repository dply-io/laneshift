# Model import

Generate Rust and Go structs from your Eloquent models, so you do not type them twice.

::: info At a glance
- **Does:** reads your Eloquent models and writes matching Rust and Go structs.
- **Need it when:** a lane reads the same tables and you do not want to type each model twice.
- **Start with:** `php artisan laneshift:models`
:::

## Do this

You need: the tables migrated (the command reads the database, so `php artisan migrate` first), your models under `app/Models`, and a Rust and a Go lane (`laneshift:install` makes `lanes/rust` and `lanes/go`). The lane reads the database through `DATABASE_URL` (see [Send work](/send-work#set-up)).

1. Run the command. It writes the two files:

   ```bash
   php artisan laneshift:models              # every model in laneshift.models.paths (app/Models)
   php artisan laneshift:models --model='App\Models\Post'   # only some
   php artisan laneshift:models --stdout     # print instead of writing
   ```

2. In the Rust lane, add the crates the generated file uses, then `mod models;` in `main.rs` (the Cargo.toml of a lane made by `laneshift:install` has none of them):

   ```bash
   cd lanes/rust
   cargo add serde --features derive
   cargo add serde_json --features preserve_order
   cargo add chrono
   cargo add sqlx --no-default-features --features derive
   ```

3. Use the structs. The Go lane imports the generated package by its module path (the `module` line in `lanes/go/go.mod`, `lane-go` for a lane made by `laneshift:install`) and needs a `database/sql` handle (see [Sanctum](/features/sanctum#do-this) for opening one).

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
<!-- not-checked: uses the generated models.go and a real database -->
```go [Go]
// generated: lanes/go/models/models.go
rows, err := db.QueryContext(ctx, "select id, title, published, meta, price, created_at, updated_at from posts where published")
must(err)
defer rows.Close()
var posts []models.Post
for rows.Next() {
	var p models.Post
	must(rows.Scan(&p.ID, &p.Title, &p.Published, &p.Meta, &p.Price, &p.CreatedAt, &p.UpdatedAt))
	posts = append(posts, p)
}
json.NewEncoder(w).Encode(posts) // the same JSON as Eloquent's toJson()
```
:::

## Check it works

The command prints `Wrote <path>` for each file:

```text
Wrote /home/me/shop/lanes/rust/src/models.rs
Wrote /home/me/shop/lanes/go/models/models.go
```

Open them: there is one struct per model (and one for `User`, which every app has). With a `posts` table and one published post, a lane route that returns `posts` as JSON prints what Eloquent prints, in both lanes:

```json
[{"id":1,"title":"First","published":true,"meta":{"a":1},"price":"9.50","created_at":"2026-12-17T14:56:22.000000Z","updated_at":"2026-12-17T14:56:22.000000Z"}]
```

::: warning Common mistakes
- **`unresolved import serde` or `cannot find module or crate sqlx` in `models.rs`** — the lane's Cargo.toml lacks the crates. Run the `cargo add` lines above.
- **Go: `undefined: models`, or a wrong import path** — import `<module>/models`, with `<module>` from `lanes/go/go.mod`.
- **`Model class App\Models\Nope not found; pass the full class name, such as App\Models\User.`** — `--model` needs the full class name. Where the files go (`rust`, `go`, `go_package`) is in the `models` section of `config/laneshift.php`.
- **A new column is missing** — run the command again after the migration. It reads the schema, not the migration files.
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
    pub title: String,
    pub published: Bool,
    pub meta: Option<Json>,         // a nullable column is an Option
    pub price: Decimal<2>,
    pub created_at: Option<DateTime>,
    pub updated_at: Option<DateTime>,
}
```
<!-- not-checked: the types are declared in the generated file -->
```go [Go]
type Post struct {
    ID        int64     `db:"id" json:"id"`
    Title     string    `db:"title" json:"title"`
    Published bool      `db:"published" json:"published"`
    Meta      JSON      `db:"meta" json:"meta"`
    Price     Decimal2  `db:"price" json:"price"`
    CreatedAt *DateTime `db:"created_at" json:"created_at"`
    UpdatedAt *DateTime `db:"updated_at" json:"updated_at"`
}
```
:::

Generated files are overwritten on each run. Do not edit them.

::::
