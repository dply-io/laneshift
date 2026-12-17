<?php

use Laneshift\Dev\Supervisor;

it('multiplexes output from several processes with prefixes', function () {
    $lines = [];
    $s = new Supervisor(function ($l) use (&$lines) { $lines[] = $l; });
    $s->add('a', 'echo one; echo two; sleep 0.2; echo three');
    $s->add('b', 'echo "$X" >&2; printf partial', null, ['X' => 'err-line']);
    $s->add('c', 'sh -c "exit 3"');
    $codes = $s->run();
    expect($codes)->toBe(['a' => 0, 'b' => 0, 'c' => 3])
        ->and($lines)->toContain('[a] one', '[a] two', '[a] three', '[b] err-line', '[b] partial');
});

it('stop() terminates long-running processes', function () {
    $s = new Supervisor(fn () => null);
    $s->add('x', 'sleep 30');
    $s->stop();
    $t = microtime(true);
    $s->run();
    expect(microtime(true) - $t)->toBeLessThan(5);
});

it('stop() also terminates what a command started itself', function () {
    $child = 0;
    $s = null;
    $s = new Supervisor(function ($l) use (&$child, &$s) {
        $child = (int) substr($l, 4);
        $s->stop();
    });
    $s->add('x', 'sleep 30 & echo $!; wait');
    // the line is only written once it is complete, so the child is running when we stop
    $s->run();
    usleep(200_000);
    expect($child)->toBeGreaterThan(0)->and(posix_kill($child, 0))->toBeFalse();
});

it('dev command runs lane commands with PORT and exits when all exit', function () {
    $out = $this->tmp.'/dev.txt';
    config([
        'laneshift.dev.lanes.rust' => ['command' => 'echo rust-port=$PORT lane=$LANESHIFT_LANE', 'cwd' => $this->tmp],
        'laneshift.dev.lanes.go' => ['command' => 'echo go-port=$PORT server=$SERVER_HOST:$SERVER_PORT', 'cwd' => $this->tmp],
        'laneshift.dev.proxy' => ['command' => 'echo proxy {config} {listen} {php}', 'cwd' => $this->tmp],
    ]);
    $this->artisan('laneshift:dev --no-serve')
        ->expectsOutputToContain('[rust] rust-port=7001 lane=rust')
        ->expectsOutputToContain('[go] go-port=7002 server=127.0.0.1:7002')
        ->expectsOutputToContain('[proxy] proxy')
        ->assertSuccessful();
    $exported = storage_path('laneshift/config.json');
    // exactly what doctor compares against, extras and permissions included
    expect(file_get_contents($exported))->toBe(\Laneshift\ExportExtras::json(app(\Laneshift\RouteMap::class)))
        ->and(fileperms($exported) & 0777)->toBe(0600);
});

it('dev command points lanes at the app\'s down file, so artisan down reaches them', function () {
    config([
        'laneshift.dev.lanes.rust' => ['command' => 'echo down=$LANESHIFT_DOWN_FILE', 'cwd' => $this->tmp],
        'laneshift.dev.lanes.go' => ['command' => 'true'],
    ]);
    $this->artisan('laneshift:dev --no-serve --no-proxy')
        ->expectsOutputToContain('[rust] down='.storage_path('framework/down'))
        ->assertSuccessful();
});

it('install publishes config and scaffolds lanes', function () {
    $paths = [config_path('laneshift.php'), base_path('lanes/rust/Cargo.toml'), base_path('lanes/rust/src/main.rs'), base_path('lanes/go/go.mod'), base_path('lanes/go/main.go')];
    exec('rm -rf '.escapeshellarg(base_path('lanes')).' '.escapeshellarg(config_path('laneshift.php')));
    $this->artisan('laneshift:install')->assertSuccessful();
    foreach ($paths as $p) {
        expect(file_exists($p))->toBeTrue($p);
    }
    $this->artisan('laneshift:install')->expectsOutputToContain('skip')->assertSuccessful();
    exec('rm -rf '.escapeshellarg(base_path('lanes')).' '.escapeshellarg(config_path('laneshift.php')));
});

it('install names the config keys an older published config is missing', function () {
    @mkdir(config_path(), 0775, true);
    $old = require dirname(__DIR__).'/config/laneshift.php';
    unset($old['proxy']['https_hosts']);
    file_put_contents(config_path('laneshift.php'), '<?php return '.var_export($old, true).';');
    $this->artisan('laneshift:install')->expectsOutputToContain('proxy.https_hosts')->assertSuccessful();
    exec('rm -rf '.escapeshellarg(base_path('lanes')).' '.escapeshellarg(config_path('laneshift.php')));
});

require_once __DIR__.'/Fixtures/free_port.php';

/** A dependency that listens on $port after $delay seconds, and a proxy that says whether it could connect. */
function devStack(int $port, float $delay, float $timeout): string
{
    $log = [];
    $s = new Supervisor(function ($l) use (&$log) {
        $log[] = $l;
    });
    $php = escapeshellarg(PHP_BINARY);
    $s->add('php', "$php -r ".escapeshellarg('usleep('.(int) ($delay * 1e6).'); $s = stream_socket_server("tcp://127.0.0.1:'.$port.'"); usleep(1500000);'));
    $s->add('proxy', "$php -r ".escapeshellarg('echo @fsockopen("127.0.0.1", '.$port.') ? "upstream up\n" : "upstream down\n";'),
        waitFor: ['php' => "127.0.0.1:$port"], timeout: $timeout);
    $s->run();

    return implode("\n", $log);
}

it('starts the proxy only once what it waits for answers', function () {
    expect(devStack(freePort(), 0.7, 10))->toContain('[proxy] upstream up')->not->toContain('still waiting');
});

it('starts the proxy after the timeout anyway and names what is slow', function () {
    expect(devStack(freePort(), 1.0, 0.3))->toContain('still waiting for php after 0.3s; starting proxy anyway')
        ->toContain('[proxy] upstream down');
});

it('dev starts a lane that only a canary or the fallback uses', function () {
    config([
        'laneshift.routes' => [['path' => '/exports/*', 'lane' => 'php', 'canary' => ['percent' => 100, 'lane' => 'go']]],
        'laneshift.fallback_lane' => 'rust',
        'laneshift.dev.lanes.rust' => ['command' => 'echo started-rust', 'cwd' => $this->tmp],
        'laneshift.dev.lanes.go' => ['command' => 'echo started-go', 'cwd' => $this->tmp],
    ]);
    app()->forgetInstance(\Laneshift\RouteMap::class);
    $this->artisan('laneshift:dev --no-serve --no-proxy')
        ->expectsOutputToContain('[go] started-go')
        ->expectsOutputToContain('[rust] started-rust')
        ->assertSuccessful();
});
