<?php

use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Route;
use Laneshift\Livewire;
use Laneshift\RouteMap;
use Livewire\Component;

// Real Livewire v3 (livewire/livewire, dev dependency) registers its own routes and full-page components.
class LwCounter extends Component
{
    public function render()
    {
        return '<div>0</div>';
    }
}

beforeEach(function () {
    app()->register(\Livewire\LivewireServiceProvider::class);
    Route::get('/counter', LwCounter::class);
    Route::get('/posts/{post}/edit', LwCounter::class);
    Route::get('/shop/{cat?}', LwCounter::class);
    Route::get('/plain', fn () => 'x');
    Route::get('/lw-json', [LwController::class, 'json']);
});

class LwController
{
    public function json()
    {
        return [];
    }
}

function lwMap(array $routes): RouteMap
{
    config(['laneshift.routes' => $routes]);
    app()->forgetInstance(RouteMap::class);

    return RouteMap::fromConfig(config('laneshift'));
}

function pinPaths(): array
{
    return array_column(Livewire::pins(), 'path');
}

it('pins Livewire own routes and page components from the real router, nothing else', function () {
    $paths = pinPaths();
    expect($paths)->toContain('/livewire/update', '/livewire/upload-file', '/livewire/preview-file/*', '/livewire/livewire.min.js', '/livewire/livewire.min.js.map')
        ->and($paths)->toContain('/counter', '/posts/*/edit', '/shop/*', '/shop')
        ->and($paths)->not->toContain('/plain')->not->toContain('/lw-json');
    $update = collect(Livewire::pins())->firstWhere('path', '/livewire/update');
    expect($update['methods'])->toBe(['POST'])->and($update['reason'])->toBe('livewire');
});

it('pins Livewire 4 component js and css routes (unnamed closures under the hashed prefix)', function () {
    foreach (['js/{component}.js', 'css/{component}.css', 'css/{component}.global.css', 'update', 'livewire.js'] as $p) {
        Route::get("livewire-3aaab266/$p", fn () => 'x');
    }
    expect(pinPaths())->toContain('/livewire-3aaab266/js/*.js', '/livewire-3aaab266/css/*.css', '/livewire-3aaab266/css/*.global.css')
        ->and(Livewire::isLivewire('livewire-3aaab266/js/{component}.js', null, 'Closure'))->toBeTrue()
        ->and(Livewire::isLivewire('livewire-docs', null, 'Closure'))->toBeFalse();
});

it('static proxy configs keep Livewire routes on php ahead of a catch-all rule', function () {
    Route::get('livewire-3aaab266/js/{component}.js', fn () => 'x');
    $map = lwMap([['path' => '/*', 'lane' => 'rust']]);
    foreach (array_keys(Laneshift\Proxy\Generator::FILES) as $target) {
        $out = Laneshift\Proxy\Generator::generate($target, $map, '127.0.0.1:8080');
        expect($out)->toMatch('#livewire\\\\?-3aaab266/js/\.\*#'); // preg_quote may escape the dash
    }
});

it('exports pins in config.json and keeps the file in sync for doctor', function () {
    lwMap([]);
    $this->artisan('laneshift:export-config')->assertSuccessful();
    $cfg = json_decode(file_get_contents(storage_path('laneshift/config.json')), true);
    expect(array_column($cfg['pins'], 'path'))->toContain('/livewire/update', '/counter');
});

it('doctor fails a non-php rule over a Livewire route, with the fix, and passes a narrowed one', function () {
    lwMap([['path' => '/counter*', 'lane' => 'rust']]);
    Artisan::call('laneshift:doctor', [], $buf = new Symfony\Component\Console\Output\BufferedOutput);
    $out = $buf->fetch();
    expect($out)->toContain("route '/counter*' → rust matches Livewire route /counter")->toContain('narrow the rule');

    lwMap([['path' => '/counter/api/*', 'lane' => 'rust'], ['path' => '/lane/*', 'lane' => 'go']]);
    Artisan::call('laneshift:doctor', [], $buf = new Symfony\Component\Console\Output\BufferedOutput);
    expect($buf->fetch())->toContain('Livewire routes stay on php')->not->toContain('matches Livewire route');
});

it('conflict detection honours methods and catch-all rules', function () {
    $pins = Livewire::pins();
    expect(Livewire::conflicts(lwMap([['path' => '/livewire/*', 'lane' => 'rust', 'methods' => ['GET']]]), $pins))->not->toBeEmpty() // js assets are GET
        ->and(Livewire::conflicts(lwMap([['path' => '/counter', 'lane' => 'go', 'methods' => ['POST']]]), $pins))->toBeEmpty()   // page is GET/HEAD
        ->and(Livewire::conflicts(lwMap([['path' => '/*', 'lane' => 'rust']]), $pins))->not->toBeEmpty()
        ->and(Livewire::conflicts(lwMap([['path' => '/posts/7/edit', 'lane' => 'rust']]), $pins))->not->toBeEmpty()
        ->and(Livewire::conflicts(lwMap([['path' => '/counter*', 'lane' => 'php']]), $pins))->toBeEmpty();
});

it('suggest labels Livewire routes pinned instead of ranking them', function () {
    Artisan::call('laneshift:suggest', ['--json' => true], $out = new Symfony\Component\Console\Output\BufferedOutput);
    $rows = collect(json_decode($out->fetch(), true))->keyBy('route');
    expect($rows['/counter']['pinned'])->toBe('Livewire')->and($rows['/counter'])->not->toHaveKey('score')
        ->and($rows['/posts/{post}/edit']['pinned'])->toBe('Livewire')
        ->and($rows['/plain'])->toHaveKey('score')->and($rows['/plain'])->not->toHaveKey('pinned');
    expect(array_key_last($rows->all()))->toBeIn(['/counter', '/posts/{post}/edit', '/shop/{cat?}']); // pinned come last
});

it('a make:lane-style route is checked against pins (the command prints the first conflict)', function () {
    $clash = Livewire::conflicts(new RouteMap(['routes' => [['path' => '/counter/*', 'lane' => 'rust']]]), Livewire::pins());
    expect($clash)->toBeEmpty(); // /counter/* does not cover /counter itself
    expect(Livewire::conflicts(new RouteMap(['routes' => [['path' => '/livewire/*', 'lane' => 'rust']]]), Livewire::pins()))->not->toBeEmpty();
});

it('no pins when the app has no Livewire routes', function () {
    expect(Livewire::pins())->not->toBeEmpty();
    $this->app->make('router')->setRoutes(new Illuminate\Routing\RouteCollection);
    expect(Livewire::pins())->toBe([]);
});
