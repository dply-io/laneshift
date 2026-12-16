<?php

use Symfony\Component\Yaml\Yaml;

beforeEach(function () {
    $this->dirs = [base_path('lanes'), base_path('docker'), base_path('docker-compose.laneshift.yml'), base_path('proxy')];
    foreach ($this->dirs as $d) {
        exec('rm -rf '.escapeshellarg($d));
    }
});
afterEach(function () {
    foreach ($this->dirs as $d) {
        exec('rm -rf '.escapeshellarg($d));
    }
});

it('generates compose and Dockerfiles for the lanes that exist', function () {
    $this->artisan('laneshift:make:lane rust reports')->assertSuccessful();
    config(['laneshift.dev.lanes.rust.cwd' => base_path('lanes/reports')]);
    $this->artisan('laneshift:compose')->assertSuccessful();

    $y = Yaml::parseFile(base_path('docker-compose.laneshift.yml'));
    expect(array_keys($y['services']))->toBe(['redis', 'php', 'rust', 'proxy'])   // go: no project, skipped
        ->and($y['services']['php']['environment']['LANESHIFT_RUST_URL'])->toBe('http://rust:7001')
        ->and($y['services']['rust']['environment']['LANESHIFT_DOWN_FILE'])->toBe('/laravel/storage/framework/down')
        ->and($y['services']['proxy']['command'])->toContain('/laravel/storage/laneshift/config.json')
        ->and($y['services']['proxy']['ports'])->toBe(['8080:8080'])
        // without it the proxy has no canary or live fallback switch
        ->and($y['services']['proxy']['environment']['REDIS_URL'])->toBe('redis://redis:6379/0')
        // lanes read config.json at boot, so they wait until the php service has exported it
        ->and($y['services']['rust']['depends_on']['php']['condition'])->toBe('service_healthy')
        ->and($y['services']['php']['healthcheck']['test'])->toContain('CMD')
        // with a .env, `artisan serve` drops the container's REDIS_HOST unless it does not reload
        ->and($y['services']['php']['command'])->toContain('--no-reload');
    expect(file_get_contents(base_path('docker/rust.Dockerfile')))->toContain('COPY lanes/reports .', '/out/bin/reports')
        ->and(file_get_contents(base_path('docker/proxy.Dockerfile')))->toContain('go install github.com/dply-io/laneshift/proxy@latest')
        ->and(file_get_contents(base_path('docker/php.Dockerfile')))->toContain('install-php-extensions redis')
        ->and(file_exists(base_path('docker/go.Dockerfile')))->toBeFalse();

    $this->artisan('laneshift:compose')->expectsOutputToContain('skip')->assertSuccessful();
    if (trim((string) shell_exec('docker compose version 2>/dev/null'))) {   // the real validator, no daemon needed
        exec('cd '.escapeshellarg(base_path()).' && docker compose -f docker-compose.laneshift.yml config -q 2>&1', $o, $c);
        expect($c)->toBe(0, implode("\n", $o));
    }
});

it('includes both lanes, honors configured ports, builds the proxy locally when proxy/ exists', function () {
    $this->artisan('laneshift:install')->assertSuccessful();
    @mkdir(base_path('proxy'));
    config(['laneshift.lanes.go.url' => 'http://127.0.0.1:7010']);
    $this->artisan('laneshift:compose --stdout')->expectsOutputToContain('LANESHIFT_GO_URL: http://go:7010')
        ->expectsOutputToContain('COPY proxy .')->expectsOutputToContain('FROM golang:1 AS build')->assertSuccessful();
    exec('rm -rf '.escapeshellarg(config_path('laneshift.php')));
});

it('gives lanes the session files, writable, when sessions are files', function () {
    config(['session.driver' => 'file']);
    $y = \Laneshift\Compose\Generator::generate(app(\Laneshift\RouteMap::class), ['rust' => ['dir' => 'lanes/rust', 'bin' => 'lane']], false)[\Laneshift\Compose\Generator::COMPOSE];
    expect($y)->toContain('LANESHIFT_SESSION_FILES: /laravel/storage/framework/sessions')
        ->toContain('volumes: ["./storage:/laravel/storage:ro", "./storage/framework/sessions:/laravel/storage/framework/sessions"]');
});
