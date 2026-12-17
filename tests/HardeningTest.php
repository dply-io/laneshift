<?php

use Illuminate\Database\Eloquent\SoftDeletes;
use Illuminate\Foundation\Http\Middleware\PreventRequestForgery;
use Laneshift\Compose\Generator as Compose;
use Laneshift\ExportExtras;
use Laneshift\Proxy\Generator;
use Laneshift\RouteMap;

class HardeningSoftUser extends Illuminate\Foundation\Auth\User
{
    use SoftDeletes;

    protected $table = 'users';
}

class HardeningOtherTokenUser extends Illuminate\Foundation\Auth\User
{
    protected $table = 'users';

    protected $rememberTokenName = 'api_remember';
}

class HardeningNoTokenUser extends Illuminate\Foundation\Auth\User
{
    protected $table = 'users';

    public function getRememberTokenName()
    {
        return '';
    }
}

$map =fn () => new RouteMap([
    'lanes' => ['go' => ['url' => 'http://127.0.0.1:7002']],
    'routes' => [['path' => '/items/*', 'lane' => 'go', 'methods' => ['GET']]],
    'php' => ['url' => 'http://127.0.0.1:8000'],
]);

beforeEach(fn () => config([
    'auth.guards.web' => ['driver' => 'session', 'provider' => 'users'],
    'auth.providers.users' => ['driver' => 'eloquent', 'model' => Illuminate\Foundation\Auth\User::class],
]));
afterEach(fn () => class_exists(PreventRequestForgery::class) && PreventRequestForgery::flushState());

it('exports the users table for every app, with its soft-delete column', function () {
    expect(ExportExtras::all()['session']['users'])->toBe(['table' => 'users', 'id' => 'id', 'password' => 'password', 'remember_token' => 'remember_token']);
    config(['auth.providers.users.model' => HardeningSoftUser::class]);
    expect(ExportExtras::all()['session']['users']['deleted_at'])->toBe('deleted_at');
});

it('exports the remember token column the model names, and none when it has none', function () {
    config(['auth.providers.users.model' => HardeningOtherTokenUser::class]);
    expect(ExportExtras::all()['session']['users']['remember_token'])->toBe('api_remember');
    config(['auth.providers.users.model' => HardeningNoTokenUser::class]);
    expect(ExportExtras::all()['session']['users'])->not->toHaveKey('remember_token');
});

it("exports the web group's origin check and its modes", function () {
    if (! class_exists(PreventRequestForgery::class)) {
        expect(ExportExtras::all()['session'])->not->toHaveKey('origin_check');

        return;
    }
    expect(ExportExtras::all()['session']['origin_check'])->toBe(['allow_same_site' => false, 'origin_only' => false]);
    PreventRequestForgery::allowSameSite();
    PreventRequestForgery::useOriginOnly();
    expect(ExportExtras::all()['session']['origin_check'])->toBe(['allow_same_site' => true, 'origin_only' => true]);
});

it('matches HEAD with GET routes, and newlines with *', function () use ($map) {
    expect($map()->laneFor('/items/1', 'HEAD'))->toBe('go')
        ->and($map()->laneFor("/items/a\nb"))->toBe('go')
        ->and(Generator::generate('nginx', $map(), '127.0.0.1:8080'))->toContain('"~(?s)^(GET|HEAD):/items/.*$" go;')->toContain('"~*(?s)^')
        ->and(Generator::generate('apache', $map(), '127.0.0.1:8080'))->toContain('^(GET|HEAD)$')->toContain('"(?s)^/items/.*$"')
        ->and(Generator::generate('caddy', $map(), '127.0.0.1:8080'))->toContain('method GET HEAD')->toContain('`(?is)^')
        ->and(Generator::generate('traefik', $map(), '127.0.0.1:8080'))->toContain('PathRegexp(`(?s)^/items/.*$`) && (Method(`GET`) || Method(`HEAD`))');
});

it('lets the compose lanes trust the proxy in front of them', function () use ($map) {
    $files = Compose::generate($map(), ['go' => ['dir' => 'lanes/go', 'bin' => null]], false);
    expect($files[Compose::COMPOSE])->toContain('LANESHIFT_TRUSTED_PROXIES: "*"');
});
