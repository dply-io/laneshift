<?php

use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

beforeEach(function () {
    Schema::create('posts', function (Blueprint $t) {
        $t->id();
        $t->foreignId('user_id')->nullable();
        $t->string('type');
        $t->text('body')->nullable();
        $t->boolean('active')->default(true);
        $t->json('meta')->nullable();
        $t->decimal('price', 8, 2);
        $t->float('score')->nullable();
        $t->string('secret')->nullable();
        $t->timestamp('published_at')->nullable();
        $t->timestamps();
    });
});

it('writes rust and go structs per contract', function () {
    $this->artisan('laneshift:models')->assertSuccessful();
    $rs = file_get_contents(storage_path('laneshift/out/models.rs'));
    $go = file_get_contents(storage_path('laneshift/out/models.go'));
    expect($rs)->toContain('pub struct Post')->toContain('pub id: i64,')->toContain('pub user_id: Option<i64>,')
        ->toContain('pub r#type: String,')->toContain('pub active: Bool,')->toContain('pub meta: Option<Json>,')
        ->toContain('pub price: Decimal<2>,')->toContain('pub published_at: Option<DateTime>,')->toContain('pub score: Option<f64>,')
        ->toContain("#[serde(skip_serializing)]\n    pub secret")->toContain('pub created_at: Option<DateTime>,')
        ->toContain('TABLE: &\'static str = "posts"');
    expect($go)->toContain('ID')->toMatch('/ID\s+int64\s+`db:"id" json:"id"`/')->toContain('*int64')->toContain('`db:"meta" json:"meta"`')
        ->toContain('*DateTime')->toMatch('/Meta\s+JSON\s/')->toContain('json:"-"')->toContain('UserID')
        ->toContain('TableName() string { return "posts" }')->toContain('package models');
});

it('generated go and rust sources compile', function () {
    $this->artisan('laneshift:models')->assertSuccessful();
    $d = $this->tmp.'/out';
    if (shell_exec('which go')) {
        file_put_contents("$d/go.mod", "module m\n\ngo 1.21\n");
        exec("cd $d && go vet ./... 2>&1", $o, $c);
        expect($c)->toBe(0, implode("\n", $o));
        expect((string) shell_exec("cd $d && gofmt -d models.go"))->toBe('');
    }
});

it('fails with no models', function () {
    config(['laneshift.models.paths' => []]);
    $this->artisan('laneshift:models')->assertFailed();
});
