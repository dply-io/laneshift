<?php

return [
    // `'read_only_session' => true` on a lane: the proxy drops the session and XSRF-TOKEN cookies that lane sets.
    // For a lane that must never change PHP's sessions; leave it off for lanes that write them (login, logout).
    // The generated nginx, Apache, Caddy and Traefik rules drop every cookie of such a lane.
    'lanes' => [
        'rust' => ['url' => env('LANESHIFT_RUST_URL', 'http://127.0.0.1:7001')],
        'go' => ['url' => env('LANESHIFT_GO_URL', 'http://127.0.0.1:7002')],
    ],

    // First match wins; PHP is the fallback. `*` matches any chars including `/`.
    'routes' => [
        // ['path' => '/search*', 'lane' => 'rust'],
        // ['path' => '/export/*', 'lane' => 'go', 'methods' => ['GET', 'POST']],
        // ['path' => '/api/v2/*', 'lane' => 'rust', 'shadow' => true],
    ],

    // Lane that serves every request no route matches: php (default) | rust | go. Routes with an explicit lane keep it,
    // so pin PHP-only routes with ['path' => '/admin*', 'lane' => 'php']. `php artisan laneshift:fallback rust` flips it live.
    'fallback_lane' => env('LANESHIFT_FALLBACK_LANE', 'php'),
    // 'php': retry a GET/HEAD once on PHP when the fallback lane answers 5xx or is unreachable.
    'fallback_failover' => env('LANESHIFT_FALLBACK_FAILOVER'),
    // Opt-in: name a cookie and each visitor may pick their own fallback lane with it. Leave null in production unless
    // every unmatched route is safe to serve from any lane.
    'fallback_cookie' => null,

    // Read #[Lane] / #[PinnedToPhp] attributes from controllers. Explicit `routes` above win.
    'attributes' => true,

    // Dev/test only: let `X-Laneshift-Force-Lane: php|rust|go` from a loopback peer pick the lane. Never on in production.
    'allow_force_lane' => (bool) env('LANESHIFT_ALLOW_FORCE_LANE', false),

    'shadow' => [
        'sample' => 0.1,
        'report' => storage_path('laneshift/shadow.jsonl'),
    ],

    // --- PHP-side only (not read by lanes) ---
    // Register GET /__laneshift/health for the PHP lane (the proxy health check needs it). false = define your own.
    'health_route' => true,

    'php' => ['url' => env('LANESHIFT_PHP_URL', 'http://127.0.0.1:8000')],

    // Where the proxy listens in `laneshift:dev` and in generated snippets.
    'proxy' => [
        'listen' => env('LANESHIFT_LISTEN', '127.0.0.1:8080'),
        // `laneshift:proxy` snippets: host names a TLS front serves, so lanes are told X-Forwarded-Proto https
        'https_hosts' => array_values(array_filter(explode(',', (string) env('LANESHIFT_HTTPS_HOSTS')))),
    ],

    // `laneshift:dev` runs these (name => [command, cwd]) next to `artisan serve`.
    'dev' => [
        'lanes' => [
            'rust' => ['command' => 'cargo run', 'cwd' => base_path('lanes/rust')],
            'go' => ['command' => 'go run .', 'cwd' => base_path('lanes/go')],
        ],
        'proxy' => ['command' => 'laneshift-proxy -config {config} -listen {listen} -php {php}', 'cwd' => base_path()],
        // seconds the proxy waits for PHP and the lanes to accept connections before it starts anyway
        'wait' => 60,
    ],

    // Feature flags shared with the lanes live in this Laravel cache store (null = default); must be Redis for lanes to see them.
    'flags' => ['store' => env('LANESHIFT_FLAGS_STORE')],

    // Proxy console. `token` is exported for the proxy and used by laneshift:top; null = closed, except local requests under laneshift:dev.
    'console' => ['token' => env('LANESHIFT_CONSOLE_TOKEN')],

    // Middleware your lane code does itself (class names, with or without :params); laneshift:middleware stops warning.
    'middleware_handled' => [],

    // laneshift:suggest skips routes whose path (no leading /) matches any of these regexes, such as '#^admin/#'.
    'suggest' => ['ignore' => []],

    'models' => [
        'paths' => [app_path('Models')],
        'rust' => base_path('lanes/rust/src/models.rs'),
        'go' => base_path('lanes/go/models/models.go'),
        'go_package' => 'models',
    ],

    // Typed contracts: laneshift:contracts:generate|diff|test.
    'contracts' => [
        'paths' => [app_path('Contracts')],          // directories scanned for #[Contract] classes
        'out' => base_path('contracts'),             // openapi.json + fixtures/
        'rust' => base_path('lanes/rust/src/contracts.rs'),
        'go' => base_path('lanes/go/contracts/contracts.go'),
        'go_package' => 'contracts',
        'php' => app_path('Http/Requests/Contracts'), // generated FormRequests
        'php_namespace' => 'App\\Http\\Requests\\Contracts',
        'serve' => false,                            // register routes for #[Handles] classes (PHP as a lane)
    ],
];
