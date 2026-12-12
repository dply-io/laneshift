<?php

namespace App\Support;

/**
 * Every demo route and which lanes can serve it (ARCHITECTURE §29, demo/serve-matrix.md is generated from this).
 * mode: page   = full HTML page exported by `demo:export-pages`, served by Rust and Go from the exported shell
 *       static = file under public/, site/dist or docs dist, passed through by Rust and Go
 *       lane   = JSON/SSE/WS endpoint that a lane implements itself (its own route, already routed by the route map)
 *       pinned = PHP only, `why` says why (sent as X-Laneshift-Pinned; the header badge shows it)
 *       native = the other lanes render it themselves (/shop, /cart)
 */
class ServeMatrix
{
    public const PAGES = [
        // path => [view-producing controller action, why it can leave PHP]
        '/demo/home' => ['DemoController@home', 'static markup; the route table is config'],
        '/demo/search' => ['DemoController@search', 'static shell, JS calls /search'],
        '/demo/export' => ['DemoController@export', 'static shell, JS calls /export/*'],
        '/demo/session' => ['DemoController@session', 'static shell (guest/user variants), JS calls /lane/*/session'],
        '/demo/cache' => ['DemoController@cache', 'static shell, JS calls /lane/*/cache'],
        '/demo/queue' => ['DemoController@queue', 'static shell, JS calls /lane/*/queue and /demo/events'],
        '/demo/models' => ['DemoController@models', 'generated model files, read at export time'],
        '/demo/shadow' => ['DemoController@shadow', 'static shell; the report table is a PHP-pinned fragment (/demo/shadow/data)'],
        '/demo/edge' => ['DemoController@edge', 'static shell, JS calls /demo/edge/* and the lanes'],
        '/demo/rcache' => ['Round3Controller@rcache', 'static shell'],
        '/demo/signed' => ['view demo.signed', 'static shell, JS calls /lane/*'],
        '/demo/crypt' => ['view demo.crypt', 'static shell, JS calls /lane/*'],
        '/demo/validation' => ['view demo.validation', 'static shell, JS calls /lane/*'],
        '/demo/resources' => ['view demo.resources', 'static shell, JS calls /lane/*'],
        '/demo/storage' => ['view demo.storage', 'static shell, JS calls /lane/*; files are listed and served by the lane you pick'],
        '/demo/broadcast' => ['view demo.broadcast', 'static shell, JS calls /lane/*; the WebSocket receiver is rust or go (php has none)'],
        '/demo/sanctum' => ['view demo.sanctum', 'static shell, JS calls /lane/*/tokens'],
        '/demo/console' => ['Round3Controller@console', 'static shell'],
        '/demo/doctor' => ['DemoController@doctor', 'static shell; the artisan output is a PHP-pinned fragment (/demo/doctor/data)'],
        '/demo/ops' => ['DemoController@ops', 'static shell; maintenance and flags use /lane/*, suggest and compose are a PHP-pinned fragment (/demo/ops/data)'],
        '/demo/routes' => ['DemoController@routes', 'static shell (route table from config), lane health from /lane/*/info; proxy rules are a PHP-pinned fragment (/demo/routes/data)'],
        '/demo/bench' => ['DemoController@bench', 'static shell; every lane serves docs/bench/results.json per request (/demo/bench/results.json)'],
        '/demo/canary' => ['Round3Controller@canary', 'static shell (route from config), state read and written by /lane/*/canary/*'],
        '/demo/canary-live' => ['ProxyDemoController@canary', 'static shell, state read and written by /lane/*/canary/*'],
        '/demo/lab-rust' => ['view demo.lab-rust', 'static shell; the Rust lane also serves it as /lane/rust/lab'],
        '/demo/lab-go' => ['view demo.lab-go', 'static shell; the Go lane also serves it as /lane/go/round2'],
        '/demo/contracts' => ['ContractsDemoController@index', 'static shell; lanes serve /demo/contracts/data from PHP output captured at export time'],
        '/demo/inertia/shell' => ['view inertia', 'the layout around /demo/inertia; the lanes put their own Inertia data and Vite tags in it'],
        '/demo/livewire' => ['routes/livewire.php', 'static shell; the counter is a PHP-pinned fragment (/demo/livewire/counter) and /livewire/update'],
    ];

    public const STATIC = [
        '/' => 'marketing site (site/dist/index.html)',
        '/assets/*' => 'marketing site assets',
        '/favicon.svg' => 'marketing site',
        '/shared/*' => 'shared header, menu, lane switch (site/dist/shared); /shared/demo-pages.json is the exported copy',
        '/art/*' => 'isometric art sprites and images (site/dist/art)',
        '/build/*' => 'public/build (Inertia assets)',
        '/favicon.ico' => 'public/',
        '/robots.txt' => 'public/',
        '/demo/*.css|js' => 'public/demo (demo.css, demo.js, hero.js, tokens.css)',
        '/site/*' => 'site/dist',
        '/docs/*' => 'docs/.vitepress/dist (x, x.html, x/index.html)',
    ];

    /** [path, methods, lane that answers, why] for what no lane can render. Order = first match in config/laneshift.php. */
    public const PINNED = [
        ['/lane/php/*', 'any', 'it IS the PHP lane API the session/cache pages compare against'],
        ['/shared/account', 'GET', 'the header account links on the static docs and site: needs the Laravel session'],
        ['/lane/boot', 'GET', 'creates the Laravel session and CSRF token a lane cannot mint'],
        ['/demo/doctor/data', 'GET', 'needs artisan: runs `php artisan laneshift:doctor`'],
        ['/demo/ops/*', 'any', 'needs artisan (`laneshift:suggest`, `laneshift:compose`) or PHP `Laneshift\\Flags` (flag writes from the rust lane, forget)'],
        ['/demo/routes/data', 'GET', 'needs artisan: `laneshift:proxy` snippets'],
        ['/demo/shadow/data', 'GET', 'needs artisan: `laneshift:shadow:report`'],
        ['/demo/contracts/matrix', 'POST', 'needs artisan: the PHP contract tester (`laneshift:contracts:test`) drives all three lanes'],
        ['/demo/contracts/break', 'POST', 'needs artisan: the PHP differ (`laneshift:contracts:diff`)'],
        ['/demo/inertia/start', 'GET', 'creates the Laravel session a lane cannot mint, then redirects back'],
        ['/demo/livewire/counter', 'GET', 'Livewire renders the component and signs its state for this origin'],
        ['/demo/events', 'GET', 'Eloquent LaneEvent list (JSON)'],
        ['/demo/edge/*', 'any', 'access-log reader and PHP RateLimiter'],
        ['/demo/canary-live/state', 'GET', 'PHP copy of the canary state; the pages use /lane/*/canary/state'],
        ['/demo/rcache/*', 'any', 'tag invalidation through Laneshift\Cache (PHP package)'],
        ['/demo/console/*', 'any', 'runs `php artisan laneshift:top`'],
        ['/demo/*-rust', 'GET', 'redirects from the old page names; the lanes export pages, not redirects'],
        ['/demo/rust-*', 'GET', 'redirects from the old page names, and the PHP file route /demo/rust-storage/file/*'],
        ['/storage/*', 'GET', 'Laravel public disk'],
        ['/_inertia/*', 'GET', 'Inertia devtools, part of the PHP adapter'],
        ['/login', 'any', 'validation, flash and auth guard'],
        ['/logout', 'POST', 'auth guard'],
        ['/checkout', 'POST', 'places the order: database, session, cache lock and a queued job'],
        ['/up', 'GET', 'Laravel health route'],
        ['/*', 'POST, PUT, PATCH, DELETE', 'no lane implements writes outside /lane/*; one catch-all pin keeps them on PHP'],
    ];

    /** Paths the cross-lane test fetches (GET, HTML) under every fallback setting. */
    public static function testPaths(): array
    {
        return array_merge(array_keys(self::PAGES), ['/demo/doctor/data', '/demo/routes/data', '/demo/ops/data', '/demo/bench/results.json', '/shop', '/cart', '/login', '/', '/demo/demo.css', '/demo/demo.js', '/docs/']);
    }

    /** Lanes that implement the exported pages and the native shop. A new runtime joins here once it does. */
    public const IMPLEMENTS = ['rust', 'go', 'node', 'rails'];

    public static function markdown(array $laneProbe = []): string
    {
        $lanes = ['php', ...self::IMPLEMENTS];
        $head = fn (string $first, string $last) => "| $first | ".implode(' | ', $lanes)." | $last |\n|".str_repeat('---|', count($lanes) + substr_count($first, '|') + 2)."\n";
        $yes = str_repeat(' yes |', count($lanes));
        $o = "# Serve matrix\n\nGenerated by `php artisan demo:serve-matrix`; do not edit. Which lanes can answer each demo route when the fallback lane is\n`php`, `rust`, `go` or `node` (AdonisJS) (ARCHITECTURE §29). \"pinned\" routes keep `lane: php` in `config/laneshift.php`, so they answer from PHP\nwhatever the visitor picked; the header badge says why.\n\n";
        $o .= "## Pages (exported shells, parity-tested against PHP)\n\n".$head('Route', 'Why a lane can serve it');
        foreach (self::PAGES as $path => [, $why]) {
            $o .= "| `$path` |$yes $why |\n";
        }
        $o .= "\n## Rendered natively by every lane\n\n".$head('Route', 'Source');
        foreach (['/shop', '/shop/{slug}', '/cart', '/checkout', '/order/{id}'] as $path) {
            $o .= "| `$path` |$yes Blade, maud, html/template (demo/render-pages.md) |\n";
        }
        $o .= "\n## Static pass-through\n\n".$head('Route', 'Source');
        foreach (self::STATIC as $path => $src) {
            $o .= "| `$path` |$yes $src |\n";
        }
        $o .= "\n## Lane-rendered pages (each lane builds them itself)\n\n`/demo/inertia`: Rust and Go serve it as the fallback lane with their own Inertia handlers; its buttons then call `/lane/{rust,go}/inertia*`.\n\n";
        $o .= "\n## Lane APIs (own routes, already mapped to their lane)\n\n`/search*`, `/export/*`, `/api/v2/*`, `/lane/rust/*`, `/lane/go/*`: routed by explicit route-map entries, unaffected by the fallback.\n";
        $o .= "\n## Pinned to PHP\n\n".$head('Route | Methods', 'Why it is pinned');
        foreach (self::PINNED as [$path, $m, $why]) {
            $o .= "| `$path` | $m | yes |".str_repeat(' no |', count(self::IMPLEMENTS))." $why |\n";
        }

        return $o;
    }
}
