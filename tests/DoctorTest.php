<?php

use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Schema;

function goodSchema(): void
{
    Schema::create('migrations', fn (Blueprint $t) => [$t->increments('id'), $t->string('migration'), $t->integer('batch')]);
    Schema::create('failed_jobs', function (Blueprint $t) {
        $t->id(); $t->string('uuid'); $t->text('connection'); $t->text('queue'); $t->longText('payload'); $t->longText('exception'); $t->timestamp('failed_at');
    });
    Schema::create('sessions', function (Blueprint $t) {
        $t->string('id'); $t->foreignId('user_id')->nullable(); $t->longText('payload'); $t->integer('last_activity');
    });
}

function healthy(): void
{
    Http::fake([
        '127.0.0.1:7001/*' => Http::response(['ok' => true, 'lane' => 'rust']),
        '127.0.0.1:7002/*' => Http::response(['ok' => true, 'lane' => 'go']),
    ]);
}

it('passes on a healthy setup', function () {
    goodSchema();
    healthy();
    $this->artisan('laneshift:export-config')->assertSuccessful();
    $this->artisan('laneshift:doctor')->expectsOutputToContain('lane rust health')->expectsOutputToContain('All good')->assertSuccessful();
});

it('fails on wrong lane, missing columns, unsupported session driver and stale export', function () {
    goodSchema();
    Schema::table('failed_jobs', fn (Blueprint $t) => $t->dropColumn('exception'));
    Http::fake([
        '127.0.0.1:7001/*' => Http::response(['ok' => true, 'lane' => 'go']),
        '127.0.0.1:7002/*' => Http::response('boom', 500),
    ]);
    config(['session.driver' => 'memcached']);
    file_put_contents(storage_path('laneshift/config.json'), '{}');
    $this->artisan('laneshift:doctor')
        ->expectsOutputToContain("session driver 'memcached'")
        ->expectsOutputToContain('missing exception')
        ->expectsOutputToContain('lane rust health')
        ->expectsOutputToContain('stale or missing')
        ->assertFailed();
});

it('reports stale proxy rules', function () {
    goodSchema();
    healthy();
    $this->artisan('laneshift:export-config');
    $this->artisan('laneshift:proxy caddy --write');
    $this->artisan('laneshift:doctor')->expectsOutputToContain('caddy rules in sync')->assertSuccessful();
    config(['laneshift.routes' => array_slice(config('laneshift.routes'), 0, 1)]);
    app()->forgetInstance(Laneshift\RouteMap::class);
    $this->artisan('laneshift:doctor')->expectsOutputToContain('is stale')->assertFailed();
});

it('fails when a lane is unreachable', function () {
    goodSchema();
    config(['laneshift.lanes.rust.url' => 'http://127.0.0.1:1', 'laneshift.lanes.go.url' => 'http://127.0.0.1:1']);
    app()->forgetInstance(Laneshift\RouteMap::class);
    $this->artisan('laneshift:doctor')->expectsOutputToContain('unreachable')->assertFailed();
});

it('accepts file and cookie sessions, saying what each needs', function () {
    goodSchema();
    healthy();
    config(['session.driver' => 'file', 'session.files' => sys_get_temp_dir()]);
    $this->artisan('laneshift:export-config');
    $this->artisan('laneshift:doctor')->expectsOutputToContain('shared filesystem')->assertSuccessful();
    config(['session.files' => '/nonexistent']);
    $this->artisan('laneshift:doctor')->expectsOutputToContain('/nonexistent is missing')->assertFailed();
    config(['session.driver' => 'cookie']);
    $this->artisan('laneshift:export-config');
    $this->artisan('laneshift:doctor')->expectsOutputToContain('4 KB')->assertSuccessful();
});

it('warns when the cache store is not Redis', function () {
    goodSchema();
    healthy();
    $this->artisan('laneshift:export-config');
    $this->artisan('laneshift:doctor')->expectsOutputToContain('cache store is not Redis')->assertSuccessful();
});
