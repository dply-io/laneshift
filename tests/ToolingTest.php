<?php

use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Schema;
use Laneshift\Canary;
use Laneshift\Proxy\Generator;
use Laneshift\RouteMap;

function run(string $cmd, array $args = []): array
{
    $code = Artisan::call($cmd, $args);

    return [$code, Artisan::output()];
}

function useConfig(array $config): void
{
    config()->set($config);
    app()->forgetInstance(RouteMap::class);
}

afterEach(fn () => exec('rm -rf '.escapeshellarg(base_path('lanes')).' '.escapeshellarg(config_path('laneshift.php'))));

it('contracts:test refuses an unknown --op instead of passing with no cases', function () {
    [$code, $out] = run('laneshift:contracts:test', ['--op' => 'shop.widget.fnd', '--lanes' => 'php']);
    expect($code)->toBe(1)->and($out)->toContain('shop.widget.fnd', 'shop.widget.find');
});

it('contracts refuse a mistyped rule', function () {
    $dir = storage_path('laneshift/typo');
    @mkdir($dir, 0775, true);
    file_put_contents("$dir/Typo.php", <<<'PHP'
    <?php
    namespace TypoContracts;
    use Laneshift\Attributes\Contract;
    use Laneshift\Attributes\Field;
    #[Contract('x.y.z', method: 'GET', path: '/x', response: TypoRes::class)]
    final class TypoReq { #[Field(rules: 'required|starts_wiht:a')] public string $a; }
    final class TypoRes { public int $a; }
    PHP);
    require_once "$dir/Typo.php";
    useConfig(['laneshift.contracts.paths' => [$dir]]);
    [$code, $out] = run('laneshift:contracts:generate');
    expect($code)->toBe(1)->and($out)->toContain('starts_wiht');
});

it('export-config refuses a directory and leaves its mode alone', function () {
    $dir = storage_path('laneshift/adir');
    @mkdir($dir);
    chmod($dir, 0755);
    [$code, $out] = run('laneshift:export-config', ['--path' => $dir]);
    clearstatcache();
    $mode = fileperms($dir) & 0777;
    chmod($dir, 0755);
    expect($mode)->toBe(0755)->and($code)->toBe(1)->and($out)->toContain($dir);
});

it('export-config says when the path cannot be written', function () {
    [$code, $out] = run('laneshift:export-config', ['--path' => '/nonexistent-root/c.json']);
    expect($code)->toBe(1)->and($out)->toContain('/nonexistent-root/c.json');
});

it('make:lane refuses a route that cannot be written into source code', function (string $route) {
    @mkdir(config_path(), 0775, true);
    copy(dirname(__DIR__).'/config/laneshift.php', config_path('laneshift.php'));
    [$code] = run('laneshift:make:lane', ['kind' => 'go', 'name' => 'x', '--route' => $route]);
    expect($code)->toBe(1)->and(file_get_contents(config_path('laneshift.php')))->toBe(file_get_contents(dirname(__DIR__).'/config/laneshift.php'));
})->with(["/it's/*", '/a"b/*', '/a\\/*', '/$x/*', '/a`b/*']);

it('make:lane wires the documented commands even though the config comments show the same route', function () {
    @mkdir(config_path(), 0775, true);
    copy(dirname(__DIR__).'/config/laneshift.php', config_path('laneshift.php'));
    run('laneshift:make:lane', ['kind' => 'rust', 'name' => 'reports', '--route' => '/reports/*']);
    run('laneshift:make:lane', ['kind' => 'go', 'name' => 'export', '--route' => '/export/*']);
    $cfg = require config_path('laneshift.php');
    expect(array_column($cfg['routes'], 'path'))->toContain('/reports/*', '/export/*')
        ->and($cfg['dev']['lanes']['go']['cwd'])->toEndWith('lanes/export')
        ->and($cfg['dev']['lanes']['rust']['cwd'])->toEndWith('lanes/reports');
});

it('a go lane builds whatever its name', function (string $name) {
    run('laneshift:make:lane', ['kind' => 'go', 'name' => $name]);
    exec('cd '.escapeshellarg(base_path("lanes/$name")).' && go build -o /dev/null . 2>&1', $o, $c);
    expect($c)->toBe(0, implode("\n", $o));
})->with(['go', 'log', 'v1'])->skip(! shell_exec('which go'), 'no go');

it('refuses config shapes with a message, in export-config and doctor', function (array $routes, string $want) {
    useConfig(['laneshift.routes' => $routes]);
    foreach (['laneshift:export-config', 'laneshift:doctor'] as $cmd) {
        [$code, $out] = run($cmd);
        expect($code)->toBe(1)->and($out)->toContain($want);
    }
    foreach (['laneshift:routes', 'laneshift:suggest'] as $cmd) {
        run($cmd);
    }
})->with([
    'methods string' => [[['path' => '/a', 'lane' => 'rust', 'methods' => 'GET']], 'routes.0.methods'],
    'route string' => [['/search*'], 'routes.0: must be an array'],
    'route pair' => [['/search*' => 'rust'], 'routes./search*'],
    'lane array' => [[['path' => '/a', 'lane' => ['rust']]], 'routes.0.lane'],
    'method typo' => [[['path' => '/a', 'lane' => 'rust', 'method' => ['POST']]], "did you mean 'methods'"],
    'shadow typo' => [[['path' => '/a', 'lane' => 'rust', 'shadows' => true]], "unknown key 'shadows'"],
    'laravel param' => [[['path' => '/users/{id}', 'lane' => 'rust']], '{id}'],
]);

it('refuses routes or lanes of the wrong type', function () {
    expect((new RouteMap(['routes' => '/search*']))->validate()[0])->toContain('routes:')
        ->and((new RouteMap(['lanes' => 'rust']))->validate()[0])->toContain('lanes:');
    useConfig(['laneshift.routes' => '/search*']);
    [$code, $out] = run('laneshift:export-config');
    expect($code)->toBe(1)->and($out)->toContain('routes:');
});

it('caddy rules are case-sensitive and * crosses /', function () {
    $out = Generator::generate('caddy', new RouteMap([
        'lanes' => ['go' => ['url' => 'http://127.0.0.1:7002']], 'routes' => [['path' => '/api/*/items.json', 'lane' => 'go']],
    ]), '127.0.0.1:8080');
    expect($out)->toContain('path_regexp `(?s)^/api/.*/items\.json$`')->not->toMatch('/^\s*path /m');
});

it('trims https host names', function () {
    $out = Generator::generate('nginx', app(RouteMap::class), '127.0.0.1:8080', ['a.example', ' b.example', ' ']);
    expect($out)->toContain('"b.example" https;');
});

it('models names what is wrong', function (string $class, string $want) {
    [$code, $out] = run('laneshift:models', ['--model' => [$class], '--stdout' => true]);
    expect($code)->toBe(1)->and($out)->toContain($want);
})->with([
    ['App\\Models\\Nope', 'not found'],
    [RouteMap::class, 'not an Eloquent model'],
    ['User', 'not found'],
]);

it('models names a missing table', function () {
    $m = new class extends Illuminate\Database\Eloquent\Model
    {
        protected $table = 'ls_missing';
    };
    [$code, $out] = run('laneshift:models', ['--model' => [$m::class], '--stdout' => true]);
    expect($code)->toBe(1)->and($out)->toContain('ls_missing');
});

it('canary finds a route by the key list prints', function () {
    $map = new RouteMap(['routes' => [['path' => '/r/*', 'lane' => 'php', 'canary' => ['percent' => 1, 'lane' => 'go']]]]);
    $c = new Canary($map);
    $key = Canary::routeKey($map->routes()[0]);
    expect($c->find(substr($key, 0, 8))['path'])->toBe('/r/*');
    expect(fn () => $c->find(''))->toThrow(InvalidArgumentException::class);
});

it('flags refuses an unknown lane', function () {
    [$code, $out] = run('laneshift:flags', ['action' => 'set', 'name' => 'x', '--lanes' => 'ruby']);
    expect($code)->toBe(1)->and($out)->toContain('ruby');
});

it('suggest refuses bad input', function (array $args, array $config, string $want) {
    Schema::create('unused', fn (Blueprint $t) => $t->id());
    useConfig($config);
    [$code, $out] = run('laneshift:suggest', $args);
    expect($code)->toBe(1)->and($out)->toContain($want);
})->with([
    [['--limit' => 'abc'], [], '--limit'],
    [['--limit' => '-1'], [], '--limit'],
    [['--limit' => '0'], [], '--limit'],
    [['--file' => '/nope.jsonl'], [], '/nope.jsonl'],
    [[], ['laneshift.suggest.ignore' => ['(']], 'regex'],
]);

it('compose prints the port it will be on', function () {
    putenv('LANESHIFT_PORT=42190');
    $_ENV['LANESHIFT_PORT'] = $_SERVER['LANESHIFT_PORT'] = '42190';
    [, $out] = run('laneshift:compose');
    putenv('LANESHIFT_PORT');
    unset($_ENV['LANESHIFT_PORT'], $_SERVER['LANESHIFT_PORT']);
    exec('rm -rf '.escapeshellarg(base_path('docker')).' '.escapeshellarg(base_path('docker-compose.laneshift.yml')));
    expect($out)->toContain('localhost:42190');
});

it('the install lanes answer 503 while the app is down', function (string $kind) {
    if (! shell_exec('which '.($kind === 'go' ? 'go' : 'rustc'))) {
        $this->markTestSkipped("no $kind toolchain");
    }
    require_once __DIR__.'/Fixtures/free_port.php';
    $dir = dirname(__DIR__)."/stubs/$kind";
    $tmp = storage_path("laneshift/stub-$kind");
    @mkdir($tmp, 0775, true);
    exec($kind === 'go' ? "cd $dir && go build -o $tmp/lane main.go 2>&1" : "rustc --edition 2021 -o $tmp/lane $dir/src/main.rs 2>&1", $o, $c);
    expect($c)->toBe(0, implode("\n", $o));
    $port = freePort();
    $p = proc_open(["$tmp/lane"], [1 => ['file', '/dev/null', 'w'], 2 => ['file', '/dev/null', 'w']], $pipes, $tmp, ['PORT' => (string) $port, 'LANESHIFT_DOWN_FILE' => "$tmp/down"]);
    $get = function (string $path) use ($port) {
        for ($i = 0; $i < 100; $i++) {
            if ($headers = @get_headers("http://127.0.0.1:$port$path")) {
                return (int) explode(' ', $headers[0])[1];
            }
            usleep(50_000);
        }

        return 0;
    };
    try {
        expect($get('/search'))->toBe(200);
        file_put_contents("$tmp/down", '{}');
        expect($get('/search'))->toBe(503)->and($get('/__laneshift/health'))->toBe(200);
    } finally {
        proc_terminate($p);
        proc_close($p);
    }
})->with(['go', 'rust']);
