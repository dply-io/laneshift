<?php

require_once __DIR__.'/Fixtures/Attrs/Controllers.php';

use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Route;
use Laneshift\RouteMap;
use Laneshift\Tests\Fixtures\Attrs\InvokableReport;
use Laneshift\Tests\Fixtures\Attrs\PageController;
use Laneshift\Tests\Fixtures\Attrs\ProductController;

beforeEach(function () {
    Route::prefix('shop')->group(function () {
        Route::resource('products', ProductController::class)->only(['index', 'show', 'store']);
        Route::get('stats/{period?}', [ProductController::class, 'stats']);
        Route::get('report', InvokableReport::class);
        Route::get('home', [PageController::class, 'home']);
        Route::get('both', [PageController::class, 'both']);
        Route::get('bad', [PageController::class, 'bad']);
        Route::post('shadow', [PageController::class, 'shadowPost']);
    });
});

function rules(): array
{
    $r = [];
    foreach (RouteMap::fromConfig()->routes() as $x) {
        $r[$x['path'].' '.implode(',', $x['methods'] ?? [])] = $x;
    }

    return $r;
}

it('reflects class and method attributes through groups and resource controllers', function () {
    $r = rules();
    expect($r['/shop/products GET']['lane'])->toBe('rust')
        ->and($r['/shop/products GET']['cache'])->toBe(['ttl' => 60, 'tags' => ['products']])
        ->and($r['/shop/products/* GET']['lane'])->toBe('rust')
        ->and($r['/shop/stats/* GET']['lane'])->toBe('go')           // method attribute replaces the class one
        ->and($r['/shop/stats GET']['rate_limit'])->toBe(['max' => 60, 'window' => 60])
        ->and($r['/shop/stats/* GET']['canary']['percent'])->toBe(10)
        ->and($r['/shop/report GET']['shadow'])->toBeTrue()          // invokable class
        ->and($r['/shop/products POST']['lane'])->toBe('php')        // #[PinnedToPhp]
        ->and($r['/shop/products GET']['source']['file'])->toEndWith('Controllers.php');
});

it('exports attribute rules exactly like config entries (no source)', function () {
    $e = RouteMap::fromConfig()->export();
    $p = collect($e['routes'])->firstWhere('path', '/shop/products');
    expect($p)->toBe(['path' => '/shop/products', 'lane' => 'rust', 'methods' => ['GET'], 'cache' => ['ttl' => 60, 'tags' => ['products']]]);
    expect(collect($e['routes'])->every(fn ($r) => ! array_key_exists('source', $r)))->toBeTrue();
    expect(RouteMap::fromConfig()->validate())->toBe([]);
});

it('lets explicit config override attributes and reports it', function () {
    config()->set('laneshift.routes', [['path' => '/shop/products*', 'lane' => 'go', 'methods' => ['GET']]]);
    $m = RouteMap::fromConfig();
    expect($m->laneFor('/shop/products/3'))->toBe('go')
        ->and(collect($m->overridden)->pluck('path')->all())->toContain('/shop/products', '/shop/products/*');
    $this->artisan('laneshift:routes')->expectsOutputToContain('overridden by config /shop/products*')->assertSuccessful();
});

it('shows the source of every rule in laneshift:routes', function () {
    $this->artisan('laneshift:routes')->expectsOutputToContain('Controllers.php')->expectsOutputToContain('config')->assertSuccessful();
});

it('warns on conflicts and on controllers a lane cannot serve', function () {
    $m = RouteMap::fromConfig();
    expect(implode("\n", $m->warnings))
        ->toContain('2 lane attributes')
        ->toContain("lane 'ruby' is not a configured lane")
        ->toContain('shadow is GET/HEAD only');
    $this->artisan('laneshift:doctor')
        ->expectsOutputToContain('PageController::home is on lane')
        ->doesntExpectOutputToContain('InvokableReport is on lane');
});

it('does not reflect when given an explicit config array', function () {
    expect(RouteMap::fromConfig(['lanes' => [], 'routes' => []])->routes())->toBe([]);
});

it('suggests attribute lines', function () {
    Route::get('feed/search', [ProductController::class, 'index']);
    config()->set('laneshift.routes', []);
    config()->set('laneshift.attributes', false);
    expect(Artisan::call('laneshift:suggest', ['--attributes' => true]))->toBe(0)
        ->and(Artisan::output())->toContain("#[Lane('rust', shadow: true)]")->toContain('Controllers.php:');
});

it('exports a pin for #[PinnedToPhp], so a broader lane rule cannot move the action', function () {
    config()->set('laneshift.routes', [['path' => '/shop/*', 'lane' => 'go']]);
    $pins = json_decode(\Laneshift\ExportExtras::json(RouteMap::fromConfig()), true)['pins'] ?? [];
    expect($pins)->toContain(['path' => '/shop/products', 'methods' => ['POST'], 'reason' => 'attribute']);

    Artisan::call('laneshift:doctor');
    expect(Artisan::output())->toContain('#[PinnedToPhp] path /shop/products');

    // the generated static proxies match first, so the pin goes in front of the config rule
    $nginx = \Laneshift\Proxy\Generator::generate('nginx', RouteMap::fromConfig(), '127.0.0.1:8080');
    $pin = strpos($nginx, '"~(?s)^(POST):/shop/products$" php;');
    expect($pin)->not->toBeFalse()->and($pin)->toBeLessThan(strpos($nginx, ':/shop/.*$" go;'));
});

it('pins HEAD with GET, and every method for Route::any', function () {
    Route::get('pin/get', [ProductController::class, 'store']);
    Route::any('pin/any', [ProductController::class, 'store']);
    $pins = array_column(\Laneshift\Attributes\Routes::pins(), null, 'path');
    expect($pins['/pin/get']['methods'])->toBe(['GET', 'HEAD'])
        ->and($pins['/pin/any'])->not->toHaveKey('methods');
});
