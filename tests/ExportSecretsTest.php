<?php

use Illuminate\Support\Facades\File;

beforeEach(function () {
    $this->tmp = sys_get_temp_dir().'/laneshift-secrets-'.uniqid();
    $this->app->useStoragePath($this->tmp.'/storage');
});

afterEach(fn () => File::deleteDirectory($this->tmp));

it('git-ignores the directory config.json is exported to', function () {
    $this->artisan('laneshift:export-config')->assertSuccessful();

    expect(file_get_contents(storage_path('laneshift/.gitignore')))->toBe("*\n!.gitignore\n");
});

it('leaves no ignore-everything file next to a custom --path', function () {
    $this->artisan('laneshift:export-config', ['--path' => $this->tmp.'/custom/config.json'])->assertSuccessful();

    expect(is_file($this->tmp.'/custom/.gitignore'))->toBeFalse();
});
