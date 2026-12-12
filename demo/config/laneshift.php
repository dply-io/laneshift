<?php

// Optional lane: demo/run.sh sets this empty on a machine without Ruby, which leaves Rails out of the route map and the header switch.
$rails = env('LANE_RAILS_URL', 'http://127.0.0.1:7004');

return [
    'lanes' => [
        'rust' => ['url' => env('LANE_RUST_URL', 'http://127.0.0.1:7001')],
        'go' => ['url' => env('LANE_GO_URL', 'http://127.0.0.1:7002')],
        ...($rails ? ['rails' => ['url' => $rails]] : []),
        // AdonisJS (lanes/node): only when demo/run.sh could start it, so nobody can pick a lane that is not there.
        ...(env('LANE_NODE_URL') ? ['node' => ['url' => env('LANE_NODE_URL')]] : []),
    ],

    // First match wins; PHP is the fallback.
    'routes' => [
        ['path' => '/search*', 'lane' => 'rust'],
        // Edge rate limit, enforced by the proxy against the same Redis keys Laravel's RateLimiter uses
        // (5 requests per 20 s per client IP). See the "Edge" demo page.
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
        ['path' => '/export/*', 'lane' => 'go', 'methods' => ['GET', 'POST']],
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
        ...($rails ? [['path' => '/lane/rails/tagged', 'lane' => 'rails', 'methods' => ['GET'], 'cache' => ['ttl' => 60]]] : []),
        ...($rails ? [['path' => '/lane/rails/rcache/catalog', 'lane' => 'rails', 'methods' => ['GET'], 'cache' => ['ttl' => 60, 'tags' => ['products']]]] : []),
        ...($rails ? [['path' => '/lane/rails/*', 'lane' => 'rails', 'methods' => ['GET', 'HEAD', 'POST', 'DELETE']]] : []),
        ...(env('LANE_NODE_URL') ? [
            ['path' => '/demo/canary-live/hit-node', 'lane' => 'php', 'methods' => ['GET'], 'canary' => [
                'percent' => 20, 'lane' => 'node', 'sticky' => 'none',
                'rollback' => ['max_error_rate' => 0.3, 'min_requests' => 10, 'window_seconds' => 60],
            ]],
            ['path' => '/lane/node/tagged', 'lane' => 'node', 'methods' => ['GET'], 'cache' => ['ttl' => 60]],
            ['path' => '/lane/node/rcache/catalog', 'lane' => 'node', 'methods' => ['GET'], 'cache' => ['ttl' => 60, 'tags' => ['products']]],
            ['path' => '/lane/node/*', 'lane' => 'node', 'methods' => ['GET', 'HEAD', 'POST', 'DELETE']],
        ] : []),
        // Shadowed: Rust answers, the proxy replays to PHP and diffs.
        ['path' => '/api/v2/*', 'lane' => 'rust', 'shadow' => true],
        // Shadowed: Go answers, the proxy replays to PHP and diffs (the Shadow page's second primary lane).
        ['path' => '/api/v3/*', 'lane' => 'go', 'shadow' => true],
        // Pinned to PHP (feature 29): what no lane can render. One list, shared with demo/serve-matrix.md.
        ...array_map(fn ($p) => array_filter(['path' => $p[0], 'lane' => 'php', 'pinned' => $p[2], 'methods' => match ($p[1]) {
            'any' => null, 'POST, PUT, PATCH, DELETE' => ['POST', 'PUT', 'PATCH', 'DELETE'], default => [$p[1]],
        }]), \App\Support\ServeMatrix::PINNED),
    ],

    // Feature 29: the lane that serves every request no route above matches. The footer switch flips it live (Redis override).
    'fallback_lane' => env('LANESHIFT_FALLBACK_LANE', 'php'),
    'fallback_failover' => 'php', // GET/HEAD that the fallback lane fails are retried once on PHP
    // Each visitor picks their own lane (the header switch sets this cookie); nobody else is affected.
    'fallback_cookie' => 'laneshift_lane',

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

    // Live console (feature 23): a demo token, since behind a TLS terminator (Paddock) every visitor carries forwarding headers and loopback alone is refused.
    'console' => ['token' => env('DEMO_CONSOLE_TOKEN', 'demo')],

    // laneshift:suggest: don't suggest the demo's own showcase pages and lane endpoints.
    'suggest' => ['ignore' => ['#^(demo|lane|docs|login|logout)(/|$)#']],
];
