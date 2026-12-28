<?php

namespace Laneshift;

/**
 * The one table behind `laneshift:add`: every docs page under docs/features is a row, plus `canary` and `fallback`
 * (both live in shadow.md). A row says what the command may change; anything it does not list is steps only.
 *
 *   page    docs page (slug or slug#anchor)        group  the docs sidebar group
 *   route   a routes[] entry; '{lane}' is replaced by the lane kind (rust|go), and a row that has one needs a lane project
 *   pin     the page given with --route is added to 'pins' (no default: it is the user's own page)
 *   env     .env keys to set when absent
 *   run     artisan commands to run
 *   code    the lane code `laneshift:add` writes (stubs/lane/<kind>/features/<page>.*): `lib` = it needs the laneshift
 *           crate / Go module, `starter` = it needs the starter's own helpers (laneshift.rs / laneshift.go, make:lane lanes only)
 *   try     how to see it working once the code is there; {url} as in verify
 *   steps   what to do by hand when the command cannot do it (lane code, app-specific config)
 *   verify  how to see it working; {url} is the proxy address plus the route (a `*` becomes `x`)
 */
final class Features
{
    public const LANE_STEP = 'Lane code: copy it from the Rust or Go tab of the docs page (add the laneshift crate or Go module first: Rust API, Go API)';

    public const REDIS = ['CACHE_STORE' => 'redis'];

    /** A demo path no real page uses, so a starter route never takes over something of yours. Pass --route=/your/page for the real one. */
    private static function demo(string $slug): string
    {
        return "/lane-demo/$slug/*";
    }

    public static function all(): array
    {
        $routes = 'php artisan laneshift:routes';
        $urlStep = 'php artisan laneshift:dev, then open {url}  (the starter lane answers "{hello}")';
        $lane = self::LANE_STEP;

        return [
            'route-map' => ['group' => 'Move a route', 'desc' => 'Send chosen paths to a Rust or Go lane; PHP keeps the rest.', 'page' => 'route-map',
                'route' => ['path' => self::demo('route-map'), 'lane' => '{lane}'], 'verify' => [$routes, $urlStep]],
            'make-lane' => ['group' => 'Move a route', 'desc' => 'Write config/laneshift.php and the starter Rust and Go lanes.', 'page' => 'make-lane',
                'run' => ['laneshift:install'], 'verify' => ['ls lanes config/laneshift.php', 'php artisan laneshift:make:lane go reports --dry-run  (a named lane, for a few routes)']],
            'dev' => ['group' => 'Move a route', 'desc' => 'Start PHP, the lanes and the proxy with one command.', 'page' => 'dev',
                'steps' => ['php artisan laneshift:dev'], 'verify' => ['open http://127.0.0.1:8080/__laneshift/health']],
            'proxy' => ['group' => 'Move a route', 'desc' => 'One address in front of PHP, Rust and Go.', 'page' => 'proxy',
                'steps' => ['cd vendor/dply-io/laneshift/proxy && go build -o ~/.local/bin/laneshift-proxy .', 'php artisan laneshift:export-config'],
                'verify' => ['command -v laneshift-proxy', 'php artisan laneshift:proxy caddy']],
            'validation' => ['group' => 'Move a route', 'desc' => 'Run Laravel-style validation rules in a lane.', 'page' => 'validation',
                'route' => ['path' => self::demo('validation'), 'lane' => '{lane}'], 'code' => ['lib' => true], 'steps' => [$lane], 'verify' => [$routes, $urlStep],
                'try' => ['curl -s -X POST -H \'Content-Type: application/json\' -d \'{"name":"ab"}\' {url}   (422 with errors for name and email)',
                    'curl -s -X POST -H \'Content-Type: application/json\' -d \'{"name":"Ada","email":"ada@example.com"}\' {url}   (valid)']],
            'resources' => ['group' => 'Move a route', 'desc' => 'Laravel-shaped JSON lists and pages from a lane.', 'page' => 'resources', 'steps' => [$lane], 'verify' => ['php artisan laneshift:doctor']],
            'inertia' => ['group' => 'Move a route', 'desc' => 'Serve Inertia pages from a lane.', 'page' => 'inertia', 'steps' => [$lane], 'verify' => ['php artisan laneshift:doctor']],
            'livewire' => ['group' => 'Move a route', 'desc' => 'Keep a Blade page with a Livewire component on PHP.', 'page' => 'livewire',
                'pin' => true, 'steps' => ['Name the page: php artisan laneshift:add livewire --route=/dashboard'], 'verify' => ['grep -A4 \'"pins"\' storage/laneshift/config.json']],
            'contracts' => ['group' => 'Move a route', 'desc' => 'Describe an endpoint once in PHP; get Rust and Go code and parity tests.', 'page' => 'contracts',
                'steps' => ['write a #[Contract] class (see the page), then php artisan laneshift:contracts:generate'], 'verify' => ['php artisan laneshift:contracts:test']],
            'streaming' => ['group' => 'Move a route', 'desc' => 'Stream exports and events from a lane.', 'page' => 'streaming',
                'route' => ['path' => self::demo('streaming'), 'lane' => '{lane}'], 'code' => [], 'verify' => [$routes, $urlStep],
                'try' => ['curl -N {url}   (five "data: event N" lines, 200 ms apart)']],

            'sessions' => ['group' => 'Share data', 'desc' => 'Lanes read the login and CSRF token PHP created.', 'page' => 'sessions',
                'route' => ['path' => self::demo('sessions'), 'lane' => '{lane}'], 'code' => ['lib' => true, 'needs' => ['APP_KEY', 'REDIS_URL']], 'steps' => [$lane], 'verify' => [$routes, 'php artisan laneshift:doctor', $urlStep],
                'try' => ['curl -s {url}   (a guest: "authenticated":false; send a browser\'s session cookie with -H \'Cookie: ...\' to see its user)']],
            'sanctum' => ['group' => 'Share data', 'desc' => 'Lanes accept the Sanctum tokens your API clients already hold.', 'page' => 'sanctum',
                'route' => ['path' => self::demo('sanctum'), 'lane' => '{lane}'], 'steps' => ['Sanctum itself: php artisan install:api, then the HasApiTokens trait on User', $lane], 'verify' => [$routes, $urlStep]],
            'cache' => ['group' => 'Share data', 'desc' => 'Share cached values, locks and queues between PHP and the lanes.', 'page' => 'cache',
                'env' => self::REDIS, 'route' => ['path' => self::demo('cache'), 'lane' => '{lane}'], 'code' => ['lib' => true, 'needs' => ['APP_KEY', 'REDIS_URL']],
                'steps' => ['Start the proxy and the lanes with the same REDIS_URL as Laravel', $lane], 'verify' => [$routes, 'php artisan laneshift:doctor', $urlStep],
                'try' => ['curl -s {url}   (twice: "hits" goes up by one, "remembered_for_a_minute" stays the same)']],
            'models' => ['group' => 'Share data', 'desc' => 'Rust and Go structs from your Eloquent models.', 'page' => 'models',
                'steps' => ['php artisan migrate', 'php artisan laneshift:models'], 'verify' => ['php artisan laneshift:models --stdout']],
            'storage' => ['group' => 'Share data', 'desc' => 'Lanes use Laravel disks and send the same live events.', 'page' => 'storage',
                'steps' => ['php artisan laneshift:export-config  (disks and broadcasting come from your own config/filesystems.php)'], 'verify' => ['php artisan laneshift:doctor']],
            'signed-urls' => ['group' => 'Share data', 'desc' => 'Signed links, Crypt and Hash that every lane can check.', 'page' => 'signed-urls',
                'route' => ['path' => self::demo('signed-urls'), 'lane' => '{lane}'], 'code' => ['lib' => true, 'needs' => ['APP_KEY']], 'steps' => ['Give every lane the same APP_KEY', $lane], 'verify' => [$routes, 'php artisan laneshift:doctor', $urlStep],
                'try' => ['curl -s {url}   (answers a "signed_url" good for ten minutes)', 'curl -s "<that signed_url>"   ("valid":true; change one character and it answers 403)']],
            'laravel-frameworks' => ['group' => 'Share data', 'desc' => 'A Laravel Rust or Laravel Go app as a lane, with PHP sessions.', 'page' => 'laravel-frameworks',
                'steps' => ['Follow "Set up" on the page: the adapter needs your APP_KEY, session settings and one password-hash function'], 'verify' => ['php artisan laneshift:doctor']],
            'rate-limit' => ['group' => 'Share data', 'desc' => 'One shared rate limit for PHP and the lanes.', 'page' => 'rate-limit',
                'env' => self::REDIS, 'route' => ['path' => self::demo('rate-limit'), 'lane' => '{lane}'], 'code' => ['lib' => true, 'needs' => ['APP_KEY', 'REDIS_URL']], 'steps' => [$lane], 'verify' => [$routes, $urlStep],
                'try' => ['for i in 1 2 3 4 5 6; do curl -s -o /dev/null -w "%{http_code}\n" {url}; done   (five 200, then 429)']],

            'shadow' => ['group' => 'Roll out', 'desc' => 'Compare a lane with PHP on real traffic, without users seeing it.', 'page' => 'shadow#shadow-requests',
                'route' => ['path' => self::demo('shadow'), 'lane' => '{lane}', 'shadow' => true], 'steps' => ['PHP must still answer the same path: keep your Laravel route next to the lane\'s'],
                'verify' => [$routes, 'php artisan laneshift:shadow:report']],
            'canary' => ['group' => 'Roll out', 'desc' => 'Send a small share of one route to a lane; roll back on errors.', 'page' => 'shadow#canary-rollout',
                'env' => self::REDIS, 'route' => ['path' => self::demo('canary'), 'lane' => 'php', 'methods' => ['GET'], 'canary' => ['percent' => 10, 'lane' => '{lane}', 'sticky' => 'session']],
                'verify' => [$routes, 'php artisan laneshift:canary list  (needs Redis)']],
            'fallback' => ['group' => 'Roll out', 'desc' => 'Choose which lane answers every route you did not list.', 'page' => 'shadow#fallback-lane',
                'env' => self::REDIS, 'steps' => ['php artisan laneshift:fallback rust  (flips the whole app live: not done for you)'], 'verify' => ['php artisan laneshift:fallback status']],
            'retire' => ['group' => 'Roll out', 'desc' => 'List the PHP code a moved route no longer needs (read-only).', 'page' => 'retire',
                'steps' => ['php artisan laneshift:retire  (read-only: it deletes nothing)'], 'verify' => ['php artisan laneshift:retire --only=safe']],
            'flags-maintenance' => ['group' => 'Roll out', 'desc' => 'php artisan down and feature flags apply to the lanes too.', 'page' => 'flags-maintenance',
                'env' => self::REDIS, 'route' => ['path' => self::demo('flags-maintenance'), 'lane' => '{lane}'], 'code' => ['starter' => true],
                'steps' => ['php artisan laneshift:flags set example on  (the starter lanes read the flag "example")'], 'verify' => [$routes, 'php artisan laneshift:flags list'],
                'try' => ['php artisan laneshift:flags set new-checkout on', 'curl -s "{url}?flag=new-checkout"   ("enabled":true, and "enabled":false until the flag is on)']],

            'doctor' => ['group' => 'Operate', 'desc' => 'Check config, tables, lane health and proxy sync.', 'page' => 'doctor', 'steps' => ['php artisan laneshift:doctor'], 'verify' => ['php artisan laneshift:doctor']],
            'tracing' => ['group' => 'Operate', 'desc' => 'One request id through PHP, the proxy and the lanes.', 'page' => 'tracing',
                'route' => ['path' => self::demo('tracing'), 'lane' => '{lane}'], 'code' => ['lib' => true],
                'steps' => ['Add the LaneshiftContext middleware in PHP (see the page); the lane side is generated'], 'verify' => [$routes, 'php artisan laneshift:doctor', $urlStep],
                'try' => ['curl -si -H \'X-Laneshift-Request-Id: demo-1\' {url}   (the body and the lane\'s JSON log line carry "demo-1")']],
            'console' => ['group' => 'Operate', 'desc' => 'A live view of each lane\'s traffic, speed and errors.', 'page' => 'console', 'steps' => ['php artisan laneshift:dev'], 'verify' => ['php artisan laneshift:top --once', 'open http://127.0.0.1:8080/__laneshift/console']],
            'compose' => ['group' => 'Operate', 'desc' => 'Run PHP, the lanes, Redis and the proxy in Docker.', 'page' => 'compose', 'steps' => ['php artisan laneshift:compose'], 'verify' => ['docker compose -f docker-compose.laneshift.yml config -q']],
            'bench' => ['group' => 'Operate', 'desc' => 'Time one endpoint in PHP, Rust and Go on your machine.', 'page' => 'bench', 'steps' => ['cd vendor/dply-io/laneshift/proxy && go build -o laneshift-bench ./cmd/bench'], 'verify' => ['./laneshift-bench -h']],
            'response-cache' => ['group' => 'Operate', 'desc' => 'The proxy keeps a copy of a public page and answers without calling the app.', 'page' => 'response-cache',
                'env' => self::REDIS, 'route' => ['path' => self::demo('response-cache'), 'lane' => 'php', 'cache' => ['ttl' => 60, 'tags' => ['demo']]],
                'steps' => ['The page itself must be public: no cookie, no Cache-Control private (see the page)'], 'verify' => [$routes]],
        ];
    }

    // ---- config/laneshift.php editing (shared with laneshift:make:lane) ----

    /** The line number of a live (not commented-out) `'path' => '$path'` in the config source, or null. */
    public static function routeLine(string $src, string $path): ?int
    {
        if (! preg_match('#^(?![ \t]*(?://|\#|\*)).*'.preg_quote("'path' => '$path'", '#').'#m', $src, $m, PREG_OFFSET_CAPTURE)) {
            return null;
        }

        return substr_count($src, "\n", 0, $m[0][1]) + 1;
    }

    /** The source with $entry added first in routes, or null when the file is not the published default shape. */
    public static function addRoute(string $src, string $entry): ?string
    {
        return preg_match('/^\s*\'routes\' => \[\s*\n/m', $src) ? preg_replace('/^(\s*\'routes\' => \[\s*\n)/m', "\$1        $entry,\n", $src, 1) : null;
    }

    /** The source with $path in 'pins' (the key is added when the config has none), or null when there is no `];` to hang it on. */
    public static function addPin(string $src, string $path): ?string
    {
        if (preg_match('/^\s*\'pins\' => \[\s*\n/m', $src)) {
            return preg_replace('/^(\s*\'pins\' => \[\s*\n)/m', "\$1        '$path',\n", $src, 1);
        }
        if (preg_match('/^\s*\'pins\' => \[/m', $src)) {
            return preg_replace('/^(\s*\'pins\' => \[)/m', "\$1'$path', ", $src, 1);
        }
        $i = strrpos($src, "\n];");

        return $i === false ? null : substr($src, 0, $i)."\n\n    // Pages that stay on PHP whatever the route rules say.\n    'pins' => ['$path'],".substr($src, $i);
    }

    /** A PHP short-array literal for a route entry, e.g. ['path' => '/x', 'lane' => 'rust']. */
    public static function literal(mixed $v): string
    {
        if (! is_array($v)) {
            return var_export($v, true);
        }
        $list = array_is_list($v);

        return '['.implode(', ', array_map(fn ($k, $x) => ($list ? '' : var_export($k, true).' => ').self::literal($x), array_keys($v), $v)).']';
    }

    /** Replaces '{lane}' in every string of $v. */
    public static function fill(mixed $v, string $lane): mixed
    {
        return is_array($v) ? array_map(fn ($x) => self::fill($x, $lane), $v) : (is_string($v) ? str_replace('{lane}', $lane, $v) : $v);
    }
}
