<?php

namespace Laneshift;

use Illuminate\Cache\RedisStore;

/** The Redis connection and key prefix of the Laravel cache store the proxy and lanes share (ARCHITECTURE §21-22). */
class Redis
{
    public static function connection(): object
    {
        self::assertStore();

        return app('cache')->store(config('laneshift.flags.store'))->getStore()->connection();
    }

    public static function isStore(): bool
    {
        return app('cache')->store(config('laneshift.flags.store'))->getStore() instanceof RedisStore;
    }

    /** The lanes and the proxy read the Laravel cache in Redis; any other store is written where they never look. */
    public static function assertStore(string $what = 'canary/response cache'): void
    {
        if (! self::isStore()) {
            throw new \RuntimeException("laneshift $what need the Redis cache store (set laneshift.flags.store or CACHE_STORE=redis).");
        }
    }

    public static function prefix(): string
    {
        return app('cache')->store(config('laneshift.flags.store'))->getStore()->getPrefix();
    }

    /** Prefix the Redis client adds to every key argument (database.redis.options.prefix); names built inside Lua don't get it. */
    public static function clientPrefix(): string
    {
        return (string) config('database.redis.options.prefix', '');
    }
}
