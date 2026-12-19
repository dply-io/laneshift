<?php

// The shop's path -> lane table; the strip every shop page shows renders from the same file (App\Support\ShopFlow).
$shop = json_decode(file_get_contents(__DIR__.'/shop-flow.json'), true);

return [
    'lanes' => [
        'rust' => ['url' => env('LANE_RUST_URL', 'http://127.0.0.1:7001')],
        'go' => ['url' => env('LANE_GO_URL', 'http://127.0.0.1:7002')],
    ],

    // First match wins; PHP is the fallback.
    'routes' => [
        // The mixed-lane shop: /shop go, /cart rust, the rest php; /search rust, /export go (config/shop-flow.json).
        ...array_map(fn ($s) => ['path' => $s['rule'], 'lane' => $s['lane'], 'methods' => in_array('GET', $s['methods']) ? [...$s['methods'], 'HEAD'] : $s['methods']], $shop), // HEAD follows GET: the status bar asks the page's own URL with HEAD
        // Edge rate limit, enforced by the proxy against the same Redis keys Laravel's RateLimiter uses
        // (5 requests per 20 s per client IP). See the "Edge" demo page.
        // Sticky options: 'none' (random per request, used below so the split is visible), 'session', 'ip', or a request value:
        // 'sticky' => 'header:X-Tenant-Id' / 'cookie:tenant' moves a share of tenants, every request of one tenant on the same lane.
        // Canary (§21): PHP is stable, Go is the canary (one side of a canary must be php). The percent is changed live from the Canary demo page
        // (Redis wins over this value); the proxy rolls back by itself when Go's error rate crosses the limit.
        ['path' => '/demo/canary-live/hit', 'lane' => 'php', 'methods' => ['GET'], 'canary' => [
            'percent' => 20, 'lane' => 'go', 'sticky' => 'none',
            'rollback' => ['max_error_rate' => 0.3, 'min_requests' => 10, 'window_seconds' => 60],
        ]],
        // The same canary with Rust on trial (the Canary pages' lane switcher picks which pair to drive).
        ['path' => '/demo/canary-live/hit-rust', 'lane' => 'php', 'methods' => ['GET'], 'canary' => [
            'percent' => 20, 'lane' => 'rust', 'sticky' => 'none',
            'rollback' => ['max_error_rate' => 0.3, 'min_requests' => 10, 'window_seconds' => 60],
        ]],
        ['path' => '/lane/rust/ping', 'lane' => 'rust', 'rate_limit' => ['max' => 5, 'window' => 20]],
        ['path' => '/lane/rust/tagged', 'lane' => 'rust', 'methods' => ['GET'], 'cache' => ['ttl' => 60]],
        ['path' => '/lane/rust/rcache/catalog', 'lane' => 'rust', 'methods' => ['GET'], 'cache' => ['ttl' => 60, 'tags' => ['products']]],
        ['path' => '/lane/rust/limited', 'lane' => 'rust', 'methods' => ['DELETE']], // the Rust lab's Reset button
        ['path' => '/lane/rust/*', 'lane' => 'rust', 'methods' => ['GET', 'HEAD', 'POST']],
        // Canary (feature 21): 30% of /lane/go/ping goes to PHP instead, per request; the proxy rolls it back on errors.
        ['path' => '/lane/go/ping', 'lane' => 'go', 'canary' => ['percent' => 30, 'lane' => 'php', 'sticky' => 'none',
            'rollback' => ['max_error_rate' => 0.5, 'min_requests' => 20, 'window_seconds' => 30]]],
        // Response cache (feature 22): the proxy caches this PHP route; /demo/rcache/product calls Laneshift\Cache::forgetTag('products').
        ['path' => '/demo/rcache/catalog', 'lane' => 'php', 'cache' => ['ttl' => 60, 'tags' => ['products']]],
        // Response cache (feature 22): the Go lane tags this response; ForgetTag on the Storage page invalidates it.
        ['path' => '/lane/go/tagged', 'lane' => 'go', 'methods' => ['GET'], 'cache' => ['ttl' => 60]],
        // Same for the Rust lane (parity): /lane/rust/tagged is tagged demo-tagged, /lane/rust/rcache/catalog is tagged products.
        ['path' => '/lane/php/tagged', 'lane' => 'php', 'methods' => ['GET'], 'cache' => ['ttl' => 60]],
        ['path' => '/lane/go/*', 'lane' => 'go', 'methods' => ['GET', 'HEAD', 'POST']],
        // Shadowed: Rust answers, the proxy replays to PHP and diffs.
        ['path' => '/api/v2/*', 'lane' => 'rust', 'shadow' => true],
        // Shadowed: Go answers, the proxy replays to PHP and diffs (the Shadow page's second primary lane).
        ['path' => '/api/v3/*', 'lane' => 'go', 'shadow' => true],
        // Livewire renders the counter fragment and signs its state for this domain, so it stays on PHP even if the fallback lane moves.
        ['path' => '/demo/livewire/counter', 'lane' => 'php', 'methods' => ['GET'], 'pinned' => 'Livewire renders the component and signs its state for this domain'],
    ],

    // Every request no route above matches goes to this lane. Pages the shop table (config/shop-flow.json) does not name stay on PHP.
    'fallback_lane' => env('LANESHIFT_FALLBACK_LANE', 'php'),
    'fallback_failover' => 'php', // GET/HEAD that the fallback (or a forced) lane fails are retried once on PHP: X-Laneshift-Failover names the lane, and it counts as an error for it

    // Contracts (§31B): PHP serves the #[Handles] classes of app/Contracts like any other lane; contracts/ is committed.
    'contracts' => [
        'paths' => [app_path('Contracts')],
        'out' => base_path('contracts'),
        'rust' => base_path('lanes/rust/src/contracts.rs'),
        'go' => base_path('lanes/go/contracts/contracts.go'),
        'go_package' => 'contracts',
        'php' => app_path('Http/Requests/Contracts'),
        'php_namespace' => 'App\\Http\\Requests\\Contracts',
        'serve' => true,
    ],

    // Dev/test only: lets the contract tests pick the lane with X-Laneshift-Force-Lane (loopback peers only).
    'allow_force_lane' => true,

    // Read by the proxy (ARCHITECTURE.md §11). Redis URL and cache prefix default to $REDIS_URL / $CACHE_PREFIX.
    'rate_limit' => [
        'redis' => 'redis://127.0.0.1:'.env('REDIS_PORT', 6379).'/'.env('REDIS_CACHE_DB', 0),
        'prefix' => env('CACHE_PREFIX', 'laneshift_demo_cache_'),
    ],

    'shadow' => [
        'sample' => 1.0, // demo: shadow every GET
        'report' => storage_path('laneshift/shadow.jsonl'),
    ],

    // Live console (feature 23): the well-known `demo` token is for a local stack only. Anywhere else set DEMO_CONSOLE_TOKEN
    // (behind a TLS terminator every visitor carries forwarding headers, so without a token the console is refused).
    'console' => ['token' => env('DEMO_CONSOLE_TOKEN', env('APP_ENV') === 'local' ? 'demo' : null)],

    // laneshift:suggest: don't suggest the demo's own showcase pages and lane endpoints.
    'suggest' => ['ignore' => ['#^(demo|lane|docs|login|logout)(/|$)#']],
];
