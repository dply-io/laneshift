<?php

use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;
use Laneshift\Models\Generator;
use Laneshift\Tests\Golden\Product;

require_once __DIR__.'/golden/Product.php';

/*
 * One round trip, three languages: this writes the generated models, a SQLite dump of rows that Eloquent saved and
 * Eloquent's own JSON for them. crates/laneshift/tests/models.rs and go/internal/modelsgolden read the dump through
 * those models and must print the same JSON. Refresh with UPDATE_GOLDEN=1.
 */
it('keeps the golden models and rows current', function () {
    config(['app.timezone' => 'Europe/Paris']);
    $zone = date_default_timezone_get();
    date_default_timezone_set('Europe/Paris');
    Schema::create('products', function (Blueprint $t) {
        $t->id();
        $t->string('name');
        $t->decimal('price', 8, 2);
        $t->integer('stock');
        $t->boolean('published');
        $t->json('meta')->nullable();
        $t->date('released_on')->nullable();
        $t->timestamp('checked_at')->nullable();   // no cast: printed as stored
        $t->date('due_on')->nullable();
        $t->decimal('weight', 8, 3)->nullable();
        $t->string('secret')->nullable();
        $t->timestamps();
        $t->softDeletes();
    });
    $at = ['created_at' => '2026-07-01 14:30:05', 'updated_at' => '2026-01-02 03:04:05'];
    Product::forceCreate(['name' => 'Lamp', 'price' => 20, 'stock' => 3, 'published' => true, 'meta' => ['b' => 1, 'a' => [1.5, 'x']],
        'released_on' => '2026-03-04', 'checked_at' => '2026-03-04 05:06:07', 'due_on' => '2026-03-05', 'weight' => 1.25, 'secret' => 's'] + $at);
    Product::forceCreate(['name' => 'Cable', 'price' => 19.9, 'stock' => 0, 'published' => false] + $at);

    $gen = new Generator([Product::class]);
    $seed = DB::selectOne("select sql from sqlite_master where name = 'products'")->sql.";\n";
    foreach (DB::table('products')->orderBy('id')->get() as $row) {
        $values = array_map(fn ($v) => $v === null ? 'NULL' : (is_string($v) ? DB::getPdo()->quote($v) : $v), (array) $row);
        $seed .= 'INSERT INTO products VALUES ('.implode(', ', $values).");\n";
    }
    $root = dirname(__DIR__);
    $files = [
        "$root/crates/laneshift/tests/golden/models.rs" => $gen->rust(),
        "$root/crates/laneshift/tests/golden/seed.sql" => $seed,
        "$root/crates/laneshift/tests/golden/expected.json" => Product::orderBy('id')->get()->toJson()."\n",
        "$root/go/internal/modelsgolden/models.go" => $gen->go('modelsgolden'),
    ];
    date_default_timezone_set($zone);
    foreach ($files as $path => $src) {
        if (getenv('UPDATE_GOLDEN')) {
            file_put_contents($path, $src);
        }
        expect(file_get_contents($path))->toBe($src, $path);
    }
});
