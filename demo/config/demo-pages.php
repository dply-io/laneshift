<?php

/*
 * THE list of demo pages. The DEMO mega-menu (site/public/shared/demo-menu.js), the breadcrumb, the /demo/home hub and
 * the exported site/public/shared/demo-pages.json all read this file: a new demo page is ONE entry below.
 *
 *   key      unique id (also the icon symbol: dmi-<key> in site/public/art/demo-iso.svg, built by scripts/art/demo-iso.mjs)
 *   group    one of 'groups'
 *   href     the page; variants = ['go' => href, 'rust' => href] when one idea has a page per lane
 *   lanes    lane badges ('php','rust','go'); the first one is the icon's main block
 *   see      the hub's "what you will see" line     desc: the menu's one-liner
 *   docs     path under /docs/                       glyph: icon-sprite name (scripts/art/demo-iso.mjs knows extras)
 *   guard    ['route' => name] | ['class' => FQCN]: listed only when it exists (pages that land later)
 *   match    extra path prefixes that count as "this page" (shop product pages, lane-prefixed urls)
 */
return [
    // the feature groups (shared with the header's Features menu and the docs sidebar) plus the demo-only Tools
    'groups' => [
        ...array_column(array_map(fn ($g) => [$g['key'], [$g['label'], $g['blurb']]], json_decode(file_get_contents(__DIR__.'/../../site/public/shared/features.json'), true)['groups']), 1, 0),
        'tools' => ['Tools', 'Operate and diagnose'],
    ],

    // the 5-step "start here" path on the hub
    'start' => ['routes', 'search', 'session', 'shadow', 'canary'],

    'pages' => [
        ['key' => 'routes', 'group' => 'routing', 'title' => 'Route map', 'desc' => 'The config that picks a lane per path, with live health.', 'see' => 'Type a path and watch the table pick a lane, then a real request confirms it.', 'href' => '/demo/routes', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/route-map', 'glyph' => 'route-map'],
        ['key' => 'search', 'group' => 'routing', 'title' => 'Search', 'desc' => 'Product search in Rust, next to the same query in PHP.', 'see' => 'The same query answered by PHP and by Rust, with both timings side by side.', 'href' => '/demo/search', 'lanes' => ['rust'], 'docs' => 'reference/rust', 'glyph' => 'search'],
        ['key' => 'export', 'group' => 'routing', 'title' => 'Export', 'desc' => 'CSV and JSON streamed by the Go lane.', 'see' => 'A large export streaming row by row from Go while PHP stays free.', 'href' => '/demo/export', 'lanes' => ['go'], 'docs' => 'features/streaming', 'glyph' => 'export'],
        ['key' => 'shop', 'group' => 'routing', 'title' => 'Shop', 'desc' => 'Plain PHP pages any lane can render.', 'see' => 'Browse, add to cart, check out; flip the footer pills to render it in php, rust or go.', 'href' => '/shop', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'move-a-route', 'glyph' => 'shop', 'match' => ['/shop', '/cart', '/lane/php/shop', '/lane/php/cart', '/lane/rust/shop', '/lane/rust/cart', '/lane/go/shop', '/lane/go/cart']],

        ['key' => 'session', 'group' => 'state', 'title' => 'Session and CSRF', 'desc' => 'Log in once in PHP; Rust and Go see you.', 'see' => 'One cookie, three lanes: each reads your session and verifies the CSRF token.', 'href' => '/demo/session', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/sessions', 'glyph' => 'sessions'],
        ['key' => 'cache', 'group' => 'state', 'title' => 'Cache and locks', 'desc' => 'Same Redis keys, one lock, three contenders.', 'see' => 'Three lanes race for one lock on the same Redis key; exactly one wins.', 'href' => '/demo/cache', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/cache', 'glyph' => 'cache'],
        ['key' => 'queue', 'group' => 'state', 'title' => 'Queues', 'desc' => 'Push from any lane, run in any lane.', 'see' => 'A job pushed from Rust, picked up and run by Laravel (or the other way round).', 'href' => '/demo/queue', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/cache#queue-bridge', 'glyph' => 'queue'],
        ['key' => 'models', 'group' => 'state', 'title' => 'Models', 'desc' => 'Eloquent to Rust and Go structs, used live.', 'see' => 'Structs generated from your Eloquent models, reading the same rows.', 'href' => '/demo/models', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/models', 'glyph' => 'models'],
        ['key' => 'sanctum', 'group' => 'state', 'title' => 'Sanctum tokens', 'desc' => 'Mint a token, call a protected route.', 'see' => 'A personal access token with abilities, minted and checked in PHP, Rust or Go.', 'href' => '/demo/sanctum', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/sanctum', 'glyph' => 'sanctum'],

        ['key' => 'shadow', 'group' => 'safety', 'title' => 'Shadow', 'desc' => 'Rust answers; PHP is replayed and diffed.', 'see' => 'The Rust answer goes out; PHP replays it in the background and any diff shows up.', 'href' => '/demo/shadow', 'lanes' => ['rust', 'php'], 'docs' => 'features/shadow#shadow-requests', 'glyph' => 'shadow'],
        ['key' => 'canary', 'group' => 'safety', 'title' => 'Canary', 'desc' => 'Send a share of one route to another lane.', 'see' => 'A slider moves 10% of a route to Go; watch the split, then roll it back.', 'href' => '/demo/canary', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/shadow#canary-rollout', 'glyph' => 'canary'],
        ['key' => 'canary-live', 'group' => 'safety', 'title' => 'Live canary', 'desc' => 'Break the canary lane; the proxy rolls back.', 'see' => 'Move the slider, break the lane on purpose, watch the automatic rollback.', 'href' => '/demo/canary-live', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/shadow#canary-rollout', 'glyph' => 'health'],
        ['key' => 'fallback', 'group' => 'safety', 'title' => 'Fallback lane', 'desc' => 'Serve everything with php, rust or go.', 'see' => 'Pick your lane in the header: every unmatched route follows, for you only; failover to PHP is automatic.', 'href' => '/demo/routes', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/shadow#fallback-lane', 'glyph' => 'fallback', 'nomatch' => true],

        ['key' => 'rcache', 'group' => 'perf', 'title' => 'Response cache', 'desc' => 'The proxy caches a route; one action busts it.', 'see' => 'Hits served by the proxy in microseconds until a tag invalidates them.', 'href' => '/demo/rcache', 'lanes' => ['php'], 'docs' => 'features/response-cache', 'glyph' => 'response-cache'],
        ['key' => 'bench', 'group' => 'perf', 'title' => 'Bench', 'desc' => 'PHP, Rust and Go on one endpoint, measured here.', 'see' => 'The same endpoint through the proxy in three lanes: req/s and latency, on this machine.', 'href' => '/demo/bench', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/bench', 'glyph' => 'bench'],
        ['key' => 'console', 'group' => 'perf', 'title' => 'Console', 'desc' => 'Lane latency, route hits, canary and cache, live.', 'see' => 'A live board of lane latency and route hits; the same data as laneshift:top.', 'href' => '/demo/console', 'lanes' => ['php'], 'docs' => 'features/console', 'glyph' => 'console'],
        ['key' => 'edge', 'group' => 'perf', 'title' => 'Edge', 'desc' => 'Streams, tracing and a rate limit at the proxy.', 'see' => 'SSE and WebSocket through the proxy, request ids, an access log and a rate limiter.', 'href' => '/demo/edge', 'lanes' => ['go', 'php'], 'docs' => 'features/rate-limit', 'glyph' => 'rate-limit'],

        ['key' => 'signed', 'group' => 'security', 'title' => 'Signed URLs', 'desc' => 'Same HMAC and expiry rules in every lane.', 'see' => 'A temporary signed URL made in PHP and verified by Go or Rust, and back.', 'href' => '/demo/signed', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/signed-urls', 'glyph' => 'signed-urls'],
        ['key' => 'crypt', 'group' => 'security', 'title' => 'Crypt and Hash', 'desc' => 'Encrypt in one lane, decrypt in another.', 'see' => 'Crypt payloads and bcrypt hashes that every lane can open.', 'href' => '/demo/crypt', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/signed-urls#crypt', 'glyph' => 'crypt'],
        ['key' => 'validation', 'group' => 'security', 'title' => 'Validation', 'desc' => "Laravel's rules, messages and 422 JSON.", 'see' => 'The same form checked by PHP and by the lane; identical 422 bodies.', 'href' => '/demo/validation', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/validation', 'glyph' => 'validation'],
        ['key' => 'contracts', 'group' => 'safety', 'title' => 'Typed endpoints', 'desc' => 'One PHP description, three lanes, one test matrix.', 'see' => 'The billing endpoints, their generated Rust/Go/Schema, a live cross-lane matrix and a button that makes a breaking change.', 'href' => '/demo/contracts', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/contracts', 'glyph' => 'export-config'],
        ['key' => 'resources', 'group' => 'security', 'title' => 'Resources', 'desc' => 'Length, simple and cursor pagination.', 'see' => 'Paginated products from a lane, diffed against Eloquent.', 'href' => '/demo/resources', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/resources', 'glyph' => 'resources'],
        ['key' => 'storage', 'group' => 'security', 'title' => 'Storage', 'desc' => 'Uploads, signed links and S3 from a lane.', 'see' => 'Upload an image through a lane; PHP lists and serves the same file.', 'href' => '/demo/storage', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/storage', 'glyph' => 'storage'],
        ['key' => 'broadcast', 'group' => 'security', 'title' => 'Broadcasting', 'desc' => 'Pusher and Reverb events sent from any lane.', 'see' => 'A lane signs and sends an event; your browser gets it over a WebSocket.', 'href' => '/demo/broadcast', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/storage', 'glyph' => 'broadcasting'],

        ['key' => 'inertia', 'group' => 'frameworks', 'title' => 'Inertia', 'desc' => 'One page served by PHP, Rust or Go.', 'see' => 'The same Inertia page rendered by each lane, with a form that posts back.', 'href' => '/demo/inertia', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/inertia', 'glyph' => 'inertia', 'guard' => ['route' => 'demo.inertia']],
        ['key' => 'livewire', 'group' => 'frameworks', 'title' => 'Livewire', 'desc' => 'Livewire components beside the lanes.', 'see' => 'A Livewire component working while its siblings are served by other lanes.', 'href' => '/demo/livewire', 'lanes' => ['php'], 'docs' => 'features/livewire', 'glyph' => 'livewire', 'guard' => ['route' => 'demo.livewire']],

        ['key' => 'ops', 'group' => 'tools', 'title' => 'Ops', 'desc' => 'Maintenance, flags, suggest and compose.', 'see' => 'artisan down hits every lane; feature flags shared with them; which routes to move next.', 'href' => '/demo/ops', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/flags-maintenance', 'glyph' => 'flags'],
        ['key' => 'doctor', 'group' => 'tools', 'title' => 'Doctor', 'desc' => 'Preflight checks for config, tables and lanes.', 'see' => 'Green and red checks for config, sessions, tables, lanes and proxy rules.', 'href' => '/demo/doctor', 'lanes' => ['php', 'rust', 'go'], 'docs' => 'features/doctor', 'glyph' => 'doctor'],
    ],
];
