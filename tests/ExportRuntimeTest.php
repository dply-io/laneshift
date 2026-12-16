<?php

use Laneshift\ExportExtras;

/** What a fresh Laravel app ships: cache on Redis database 1, everything else on 0. */
beforeEach(function () {
    config([
        'database.redis.default' => ['host' => '127.0.0.1', 'port' => 6379, 'database' => '0'],
        'database.redis.options.prefix' => '',
        'database.redis.cache' => ['host' => '127.0.0.1', 'port' => 6379, 'database' => '1'],
        'cache.default' => 'redis', 'cache.stores.redis' => ['driver' => 'redis', 'connection' => 'cache', 'lock_connection' => 'default'],
        'laneshift.flags.store' => null,
        'session.driver' => 'redis', 'session.connection' => null, 'session.store' => null,
        'session.cookie' => 'laravel-session', 'session.serialization' => 'json', 'session.lifetime' => '120', 'session.table' => 'sessions',
    ]);
});

it('exports the session cookie, serialization and driver a lane needs', function () {
    expect(ExportExtras::all()['session'])->toBe([
        'driver' => 'redis', 'cookie' => 'laravel-session', 'table' => 'sessions', 'lifetime' => 120, 'serialization' => 'json',
        'authenticate_session' => false,
    ]);
});

it('exports which Redis database holds sessions and which the cache', function () {
    expect(ExportExtras::all()['redis'])->toBe(['prefix' => '', 'default_db' => 0, 'session_db' => 0, 'cache_db' => 1, 'lock_db' => 0]);
});

// CacheManager: `lock_connection ?? connection`, so an older config/cache.php locks on the cache database
it('keeps locks with the cache when the store names no lock connection', function () {
    config(['cache.stores.redis' => ['driver' => 'redis', 'connection' => 'cache']]);
    expect(ExportExtras::all()['redis']['lock_db'])->toBe(1);
});

it('follows SESSION_CONNECTION, the flags store and a connection url', function () {
    config([
        'session.connection' => 'cache',
        'database.redis.flags' => ['url' => 'redis://10.0.0.1:6379/5', 'database' => '2'], // the url wins, as in RedisManager
        'cache.stores.flags' => ['driver' => 'redis', 'connection' => 'flags'], 'laneshift.flags.store' => 'flags',
    ]);
    expect(ExportExtras::all()['redis'])->toBe(['prefix' => '', 'default_db' => 0, 'session_db' => 1, 'cache_db' => 5, 'lock_db' => 5]);
});

it('names no database for what does not live in Redis', function () {
    config(['session.driver' => 'database', 'cache.default' => 'array', 'cache.stores.array' => ['driver' => 'array']]);
    expect(ExportExtras::all()['redis'])->toBe(['prefix' => '', 'default_db' => 0]);
});

it('exports the app timezone lanes need to read timestamps', function () {
    config(['app.timezone' => 'Asia/Tokyo']);
    expect(ExportExtras::all()['app'])->toBe(['timezone' => 'Asia/Tokyo']);
});
