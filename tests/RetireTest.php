<?php

use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Route;

const RETIRE_NS = 'Laneshift\\Tests\\RetireApp';

/** A tiny app on disk, written and loaded once per process: the command reads real files. */
function retireApp(): string
{
    static $base;
    if ($base) {
        return $base;
    }
    $base = realpath(sys_get_temp_dir()).'/laneshift-retire-'.getmypid();
    $controller = fn (string $name, string $body, string $head = '') => [
        "app/Http/Controllers/$name.php",
        '<?php namespace '.RETIRE_NS.";\n$head\nclass $name\n{\n$body\n}\n",
    ];
    $one = fn (string $name) => $controller($name, "    public function show()\n    {\n        return [];\n    }");
    $files = [
        ['app/Http/Requests/SearchRequest.php', '<?php namespace '.RETIRE_NS.';'."\nclass SearchRequest extends \\Illuminate\\Foundation\\Http\\FormRequest {}\n"],
        ['app/Support/Presenter.php', '<?php namespace '.RETIRE_NS.';'."\nclass Presenter {}\n"],
        ['app/Support/Money.php', '<?php namespace '.RETIRE_NS.';'."\nclass Money {}\n"],
        ['app/Support/Invoice.php', '<?php namespace '.RETIRE_NS.';'."\nclass Invoice { public function total() { return new Money; } }\n"],
        $controller('SearchController', <<<'PHP'
            public function index(SearchRequest $request)
            {
                // Money is only named in this comment
                return view('search.results', [new Presenter, new Money]);
            }
        PHP),
        $controller('ExportController', "    public function csv()\n    {\n        return [];\n    }"),
        $controller('SharedController', "    public function moved()\n    {\n        return [];\n    }\n    public function stays()\n    {\n        return [];\n    }"),
        $one('ReportController'), $one('CanaryController'), $one('CalledController'), $one('NamedController'),
        $one('MixedController'), $one('ItemController'), $one('LoneController'), $one('LoginController'),
        ['app/Http/Controllers/AttributeController.php', '<?php namespace '.RETIRE_NS.";\nclass AttributeController\n{\n    #[\\Laneshift\\Attributes\\Lane('rust')]\n    public function show()\n    {\n        return [];\n    }\n}\n"],
        ['app/Services/Caller.php', '<?php namespace '.RETIRE_NS.";\nclass Caller\n{\n    public function run(CalledController \$c)\n    {\n        return \$c->show();\n    }\n}\n"],
        ['app/Http/Controllers/BaseListController.php', '<?php namespace '.RETIRE_NS.";\nclass BaseListController\n{\n    public function index()\n    {\n        return [];\n    }\n}\n"],
        ['app/Http/Controllers/OrderListController.php', '<?php namespace '.RETIRE_NS.";\nclass OrderListController extends BaseListController {}\n"],
        ['app/Http/Controllers/UserListController.php', '<?php namespace '.RETIRE_NS.";\nclass UserListController extends BaseListController {}\n"],
        ['resources/views/search/results.blade.php', "<ul></ul>\n"],
        ['resources/views/nav.blade.php', "<a href=\"{{ route('named.show') }}\">x</a>\n"],
        ['routes/web.php', '<?php'."\nRoute::get('/search', [SearchController::class, 'index'])->name('search');\n"],
        ['tests/PresenterTest.php', "<?php\nnew Presenter;\n"],
    ];
    foreach ($files as [$path, $code]) {
        @mkdir(dirname("$base/$path"), 0775, true);
        file_put_contents("$base/$path", $code);
    }
    foreach ($files as [$path]) {
        str_starts_with($path, 'app/') && require_once "$base/$path";
    }
    register_shutdown_function(fn () => exec('rm -rf '.escapeshellarg($base)));

    return $base;
}

/** One shadow line per request, as the proxy writes them. */
function shadowed(string $path, int $count = 3, array $with = []): void
{
    $line = json_encode($with + ['method' => 'GET', 'path' => $path, 'route' => $path, 'primary' => ['lane' => 'rust'], 'shadow' => ['lane' => 'php'], 'status_match' => true, 'body_match' => true]);
    file_put_contents(config('laneshift.shadow.report'), str_repeat("$line\n", $count), FILE_APPEND);
}

/** @return array<string,array> rows of --json keyed by URI */
function retire(array $options = []): array
{
    expect(Artisan::call('laneshift:retire', $options + ['--json' => true, '--no-live' => true, '--min-requests' => '3']))->toBe(0);
    $out = json_decode(Artisan::output(), true);

    return ['_' => $out] + array_column($out['routes'], null, 'uri');
}

function lanes(string ...$paths): void
{
    config(['laneshift.routes' => array_map(fn ($p) => ['path' => $p, 'lane' => 'rust'], $paths)]);
}

beforeEach(function () {
    $report = storage_path('laneshift/shadow.jsonl');
    app()->setBasePath(retireApp());
    config(['laneshift.shadow.report' => $report, 'laneshift.contracts.paths' => []]);
    $c = fn (string $name, string $method = 'show') => [RETIRE_NS.'\\'.$name, $method];
    Route::get('/search', $c('SearchController', 'index'))->name('search');
    Route::post('/export', $c('ExportController', 'csv'));
    Route::get('/report', $c('ReportController'));
    Route::get('/canary', $c('CanaryController'));
    Route::get('/called', $c('CalledController'));
    Route::get('/named', $c('NamedController'))->name('named.show');
    Route::match(['GET', 'POST'], '/mixed', $c('MixedController'));
    Route::get('/items/{id}', $c('ItemController'));
    Route::get('/lone', $c('LoneController'));
    Route::get('/attr', $c('AttributeController'));
    Route::get('/shared/moved', $c('SharedController', 'moved'));
    Route::get('/shared/stays', $c('SharedController', 'stays'));
    Route::view('/plain', 'nav');
    Route::get('/login', $c('LoginController'));
    lanes('/search');
});

it('calls a route SAFE once enough clean comparisons exist, and lists what dies with it', function () {
    shadowed('/search');
    $out = retire();

    expect($out['/search']['verdict'])->toBe('SAFE')
        ->and($out['/search']['file'])->toBe('app/Http/Controllers/SearchController.php')
        ->and($out['/search']['next'][0])->toContain("lines {$out['/search']['lines'][0]}-{$out['/search']['lines'][1]}");
    $dead = array_column($out['_']['dead'], null, 'file');
    expect(array_keys($dead))->toContain('app/Http/Controllers/SearchController.php', 'app/Http/Requests/SearchRequest.php', 'app/Support/Presenter.php', 'resources/views/search/results.blade.php')
        ->not->toContain('app/Support/Money.php') // Invoice still uses it
        ->and($dead['app/Support/Presenter.php']['tests'])->toBe(['tests/PresenterTest.php']);
});

it('is UNKNOWN without evidence: none, too little, not comparable, or for a sibling URL', function () {
    lanes('/search', '/items/*');
    shadowed('/search', 2);
    shadowed('/search', 5, ['body_match' => null]); // the proxy could not compare the bodies
    shadowed('/lone', 5);
    $out = retire();

    expect($out['/search']['verdict'])->toBe('UNKNOWN')
        ->and($out['/search']['reasons'][0])->toBe('no live evidence: run shadow first (2 of 3 clean comparisons)')
        ->and($out['/items/{id}']['evidence']['clean'])->toBe(0);
});

it('does not count lines compared with another lane, or another route under the same glob', function () {
    lanes('/s*');
    Route::get('/sibling', fn () => 1);
    shadowed('/sibling', 5);
    shadowed('/search', 5, ['primary' => ['lane' => 'go']]);

    expect(retire()['/search']['evidence']['clean'])->toBe(0);
});

it('keeps a route whose shadow lines differ', function (array $bad) {
    shadowed('/search');
    shadowed('/search', 1, $bad);

    expect(retire()['/search']['verdict'])->toBe('KEEP')
        ->and(retire()['/search']['reasons'][0])->toBe('1 of 4 shadow comparisons differ');
})->with([[['body_match' => false]], [['status_match' => false]], [['error' => 'timeout', 'body_match' => null]]]);

it('keeps everything PHP can still reach, and says why', function () {
    config(['laneshift.routes' => [
        ['path' => '/report', 'lane' => 'rust', 'shadow' => true],
        ['path' => '/canary', 'lane' => 'php', 'canary' => ['percent' => 100, 'lane' => 'rust']],
        ['path' => '/mixed', 'lane' => 'rust', 'methods' => ['GET']],
        ['path' => '/items/7', 'lane' => 'php'],
        ['path' => '/items/*', 'lane' => 'rust'],
        ['path' => '/called', 'lane' => 'rust'],
        ['path' => '/named', 'lane' => 'rust'],
        ['path' => '/shared/moved', 'lane' => 'rust'],
        ['path' => '/login', 'lane' => 'rust'],
        ['path' => '/gone/*', 'lane' => 'go'],
    ]]);
    foreach (['/report', '/called', '/named', '/shared/moved'] as $path) {
        shadowed($path);
    }
    $out = retire();
    $why = fn (string $uri) => implode('; ', $out[$uri]['reasons']);

    expect(array_unique(array_column($out['_']['routes'], 'verdict')))->toBe(['KEEP'])
        ->and($why('/report'))->toContain('shadowed against PHP')
        ->and($why('/canary'))->toContain('canary on /canary')
        ->and($why('/mixed'))->toContain('PHP still serves some of it: POST (no rule)')
        ->and($why('/items/{id}'))->toContain('GET (rule /items/7)')
        ->and($why('/called'))->toContain('CalledController::show is also used in app/Services/Caller.php')
        ->and($why('/named'))->toContain("route('named.show') builds its URL in resources/views/nav.blade.php")
        ->and($why('/shared/moved'))->toContain('its controller also serves GET /shared/stays on PHP')
        ->and($why('/login'))->toContain('pinned to PHP')
        ->and($why('/attr'))->toContain('#[Lane] attribute in this code')
        ->and($out)->not->toHaveKey('/search')
        ->and($out['_']['rules_without_php_route'])->toBe(['/gone/*'])
        ->and($out['_']['dead'])->toBe([]);
});

it('keeps code that another route on PHP runs: inherited methods and one closure behind several URIs', function () {
    Route::get('/orders', [RETIRE_NS.'\\OrderListController', 'index']);
    Route::get('/users', [RETIRE_NS.'\\UserListController', 'index']);
    Route::get('/base', [RETIRE_NS.'\\BaseListController', 'index']);
    foreach (['/a', '/b'] as $uri) {
        Route::get($uri, function () {
            return [];
        });
    }
    app()->setBasePath(dirname(__DIR__)); // the closures live in this file
    lanes('/orders', '/base', '/a');
    shadowed('/orders');
    shadowed('/base');
    shadowed('/a');
    $inClosure = retire()['/a'];
    app()->setBasePath(retireApp());
    $out = retire();
    $inherited = $out['/orders'];

    expect($inClosure['verdict'])->toBe('KEEP')
        ->and($inClosure['reasons'][0])->toBe('the same code also serves GET /b')
        ->and($inherited['verdict'])->toBe('KEEP')
        ->and(implode('; ', $inherited['reasons']))->toContain('inherited or from a trait')
        ->and(implode('; ', $out['/base']['reasons']))->toContain('the same code also serves GET /users');
});

it('is UNKNOWN for writes and for actions that are not the app\'s code', function () {
    lanes('/export', '/plain');
    $out = retire();

    expect($out['/export']['verdict'])->toBe('UNKNOWN')
        ->and($out['/export']['reasons'][0])->toContain('writes cannot be shadowed')
        ->and($out['/plain']['verdict'])->toBe('UNKNOWN')
        ->and($out['/plain']['reasons'][0])->toContain('not code in this app');
});

it('keeps a fallback-served route that fails over to PHP unless you accept that', function () {
    lanes('/report');
    config(['laneshift.fallback_lane' => 'rust', 'laneshift.fallback_failover' => 'php']);
    shadowed('/search');

    expect(retire()['/search']['reasons'][0])->toContain('fallback_failover: php')
        ->and(retire(['--accept-failover' => true])['/search']['verdict'])->toBe('SAFE');
});

it('lets the running proxy veto a SAFE, and works without it', function () {
    shadowed('/search');
    Http::fake(['*' => Http::response(['routes' => [['route' => '/search', 'lane' => 'php']]])]);
    expect(retire(['--no-live' => false])['/search']['reasons'][0])->toContain('running proxy routes /search differently');
    Http::assertSentCount(1);

    expect(retire()['/search']['verdict'])->toBe('SAFE');
    Http::assertSentCount(1); // --no-live did not ask
});

it('matches the proxy stats to a rule by path and methods', function (array $stats, string $verdict) {
    config(['laneshift.routes' => [['path' => '/search', 'lane' => 'rust', 'methods' => ['HEAD', 'GET']]]]);
    shadowed('/search');
    Http::fake(['*' => Http::response(['routes' => $stats])]);

    expect(retire(['--no-live' => false])['/search']['verdict'])->toBe($verdict);
})->with([
    'agrees' => [[['route' => '/search', 'methods' => ['GET', 'HEAD'], 'lane' => 'rust', 'shadow_diff_rate' => null]], 'SAFE'],
    'reports diffs' => [[['route' => '/search', 'methods' => ['GET', 'HEAD'], 'lane' => 'rust', 'shadow_diff_rate' => 0.25]], 'KEEP'],
    'never loaded the rule' => [[], 'KEEP'],
]);

it('filters by --only and --lane and rejects bad values', function () {
    lanes('/search', '/export');
    shadowed('/search');

    expect(array_column(retire(['--only' => 'safe'])['_']['routes'], 'uri'))->toBe(['/search'])
        ->and(array_column(retire(['--only' => 'unknown'])['_']['routes'], 'uri'))->toBe(['/export'])
        ->and(retire(['--only' => 'keep'])['_']['totals'])->toBe(['safe' => 1, 'keep' => 1, 'unknown' => 1])
        ->and(retire(['--lane' => 'go'])['_']['routes'])->toBe([])
        ->and(Artisan::call('laneshift:retire', ['--only' => 'all']))->toBe(1)
        ->and(Artisan::call('laneshift:retire', ['--lane' => 'zig']))->toBe(1)
        ->and(Artisan::call('laneshift:retire', ['--min-requests' => '0']))->toBe(1);
});

it('prints a table with next steps and never writes a file', function () {
    shadowed('/search');
    $snapshot = function () {
        $out = [];
        foreach ([retireApp(), dirname(config('laneshift.shadow.report'))] as $dir) {
            foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator($dir, FilesystemIterator::SKIP_DOTS)) as $f) {
                $out[$f->getPathname()] = hash_file('sha256', $f->getPathname());
            }
        }

        return $out;
    };
    $before = $snapshot();

    expect(Artisan::call('laneshift:retire', ['--no-live' => true, '--min-requests' => '3']))->toBe(0);
    expect(Artisan::output())->toContain('SAFE: next steps', 'GET /search', 'Would be unused', 'Read-only: nothing was changed or deleted.', 'SAFE 1, KEEP 1, UNKNOWN 0');
    retire();
    expect($snapshot())->toBe($before);
});
