<?php

use Laneshift\Proxy\Generator;
use Laneshift\RouteMap;

it('generates caddy rules', function () {
    $o = Generator::caddy(app(RouteMap::class), '127.0.0.1:8080');
    expect($o)->toContain('path_regexp `(?s)^/search.*$`')->toContain('method GET POST')->toContain('reverse_proxy 127.0.0.1:7002')
        ->toContain('header_down X-Laneshift-Lane rust')->toContain('header_up X-Laneshift-Lane php')
        ->toContain('header_up -X-Laneshift-Force-Lane')->toContain("handle {\n\t\t\treverse_proxy 127.0.0.1:8000");
});

it('generates nginx config that nginx accepts', function () {
    config(['laneshift.lanes.go.read_only_session' => true]);
    $conf = Generator::nginx(app(RouteMap::class), '127.0.0.1:8080');
    expect($conf)->toContain('~(?s)^[A-Z]+:/search.*$"')->toContain('~(?s)^(GET|POST|HEAD):/export/.*$"');
    if (! ($bin = trim((string) shell_exec('which nginx')))) {
        $this->markTestSkipped('nginx not installed');
    }
    $dir = $this->tmp.'/nginx';
    @mkdir($dir.'/logs', 0775, true);
    file_put_contents("$dir/laneshift.conf", $conf);
    file_put_contents("$dir/nginx.conf", "pid $dir/n.pid;\nerror_log $dir/e.log;\nevents {}\nhttp { access_log off;\n  client_body_temp_path $dir; proxy_temp_path $dir; fastcgi_temp_path $dir; uwsgi_temp_path $dir; scgi_temp_path $dir;\n  include $dir/laneshift.conf; }\n");
    exec("$bin -t -c $dir/nginx.conf 2>&1", $out, $code);
    expect($code)->toBe(0, implode("\n", $out));
});

it('generates traefik rules in route order', function () {
    $o = Generator::traefik(app(RouteMap::class));
    expect($o)->toContain('PathRegexp(`(?s)^/search.*$`)')->toContain('(Method(`GET`) || Method(`POST`) || Method(`HEAD`))')->toContain("    lane-php:\n")->toContain('priority: 1')
        ->and(strpos($o, 'lane0'))->toBeLessThan(strpos($o, 'lane1'));
});

it('generates apache rules that httpd accepts', function () {
    config(['laneshift.lanes.go.read_only_session' => true]);
    $conf = Generator::apache(app(RouteMap::class), '127.0.0.1:8080');
    expect($conf)->toContain('RewriteCond %{REQUEST_METHOD} ^(GET|POST|HEAD)$')->toContain('E=LANESHIFT_LANE:rust]')
        ->toContain('RequestHeader set X-Forwarded-For "expr=%{REMOTE_ADDR}"')->toContain('RequestHeader unset X-Laneshift-Force-Lane early')
        ->toContain('"http://127.0.0.1:8000%1" [P,L,NE,E=proxy-nocanon:1,E=LANESHIFT_LANE:php]')
        ->toContain('RequestHeader unset X_Laneshift_Force-Lane early')->toContain('RequestHeader unset X-Forwarded_For early')->not->toContain('X-Forwarded-Proto https');
    expect(strpos($conf, 'NC,E=proxy-nocanon:1,E=LANESHIFT_LANE:php'))->toBeLessThan(strpos($conf, 'E=LANESHIFT_LANE:rust'));
    if (! ($bin = trim((string) shell_exec('which httpd')))) {
        $this->markTestSkipped('httpd not installed');
    }
    $dir = $this->tmp.'/apache';
    @mkdir($dir, 0775, true);
    // Homebrew, Debian and macOS each keep the modules somewhere else
    $modules = dirname(glob('{'.dirname($bin, 2).'/lib/httpd/modules,/usr/lib/apache2/modules,/usr/libexec/apache2}/mod_proxy.so', GLOB_BRACE)[0] ?? '');
    $load = implode('', array_map(fn ($m) => "<IfModule !{$m}_module>\nLoadModule {$m}_module $modules/mod_$m.so\n</IfModule>\n",
        ['mpm_prefork', 'unixd', 'authz_core', 'proxy', 'proxy_http', 'headers', 'rewrite', 'unique_id']));
    file_put_contents("$dir/laneshift.conf", $conf);
    file_put_contents("$dir/httpd.conf", $load."ServerName localhost\nDefaultRuntimeDir $dir\nPidFile $dir/h.pid\nErrorLog $dir/e.log\nInclude $dir/laneshift.conf\n");
    exec("$bin -t -f $dir/httpd.conf 2>&1", $out, $code);
    expect($code)->toBe(0, implode("\n", $out));
});

it('drops the cookies of read-only lanes in every generated config', function () {
    $map = fn (bool $readOnly) => new RouteMap(['lanes' => ['go' => ['url' => 'http://127.0.0.1:7002', 'read_only_session' => $readOnly]],
        'routes' => [['path' => '/account', 'lane' => 'go']]]);
    foreach (['caddy' => 'header_down -Set-Cookie', 'nginx' => 'proxy_hide_header Set-Cookie', 'traefik' => 'Set-Cookie: ""',
        'apache' => "Header always unset Set-Cookie \"expr=reqenv('LANESHIFT_LANE') == 'go'\""] as $target => $line) {
        expect(Generator::generate($target, $map(true), ':80'))->toContain($line)
            ->and(Generator::generate($target, $map(false), ':80'))->not->toContain('Set-Cookie');
    }
});

it('tells the lanes https only for the named TLS hosts', function () {
    foreach (array_keys(Generator::FILES) as $target) {
        expect(Generator::generate($target, app(RouteMap::class), ':80', ['shop.test']))->toContain($target === 'apache' ? 'shop\\.test' : 'shop.test')
            ->and(Generator::generate($target, app(RouteMap::class), ':80'))->not->toContain('shop.test');
    }
    expect(fn () => Generator::generate('nginx', app(RouteMap::class), ':80', ['a"; evil']))->toThrow(InvalidArgumentException::class);
});

it('keeps doctor in step with rules written for TLS hosts', function () {
    config(['laneshift.proxy.https_hosts' => ['shop.test']]);
    $this->artisan('laneshift:proxy nginx --write')->assertSuccessful();
    expect(file_get_contents(storage_path('laneshift/proxy/laneshift.nginx.conf')))->toContain('"shop.test" https;');
    $this->artisan('laneshift:doctor')->expectsOutputToContain('nginx rules in sync');
});

it('prints and writes snippets via the command', function () {
    $this->artisan('laneshift:proxy caddy')->expectsOutputToContain('handle @lane0')->assertSuccessful();
    $this->artisan('laneshift:proxy nginx --write')->assertSuccessful();
    expect(file_exists(storage_path('laneshift/proxy/laneshift.nginx.conf')))->toBeTrue();
    $this->artisan('laneshift:proxy haproxy')->assertFailed();
});

// The docs widget's offline copy (widgets/lib/proxy.ts) is checked against this file by proxy.check.mjs.
// Rewrite it after a Generator change: UPDATE_FIXTURES=1 vendor/bin/pest --filter='docs widget'
it('matches the docs widget fixture', function () {
    $urls = ['rust' => 'http://127.0.0.1:7001', 'go' => 'http://127.0.0.1:7002'];
    $default = [['path' => '/search*', 'lane' => 'rust'], ['path' => '/export/*', 'lane' => 'go', 'methods' => ['GET', 'POST']], ['path' => '/api/v2/*', 'lane' => 'rust', 'methods' => ['GET'], 'shadow' => true]];
    $cases = [
        'default map' => $default,
        'go first, dots and dashes' => [['path' => '/users/*/export-all.csv', 'lane' => 'go', 'methods' => ['GET']], ['path' => '/search*', 'lane' => 'rust']],
        'no routes' => [],
    ];
    $out = [];
    foreach ($cases as $name => $routes) {
        $map = new RouteMap([
            'lanes' => array_map(fn ($u) => ['url' => $u], array_intersect_key($urls, array_flip(array_column($routes, 'lane')))),
            'routes' => $routes,
            'shadow' => ['sample' => 0.1, 'report' => 'storage/laneshift/shadow.jsonl'],
            'php' => ['url' => 'http://127.0.0.1:8000'],
        ]);
        $files = ['config' => $map->exportJson()];
        foreach (array_keys(Generator::FILES) as $target) {
            $files[$target] = Generator::generate($target, $map, '127.0.0.1:8080');
        }
        $out[] = ['name' => $name, 'routes' => $routes, 'listen' => '127.0.0.1:8080', 'out' => $files];
    }
    $json = json_encode($out, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
    $file = __DIR__.'/Fixtures/proxy-widget.json';
    getenv('UPDATE_FIXTURES') && file_put_contents($file, $json);
    expect($json)->toBe(file_get_contents($file));
});

// caddy, nginx and traefik match the bare host name; Apache's HTTP_HOST still has the port and the client's case
it('tells the lanes https whatever port or case the Host header has, behind real httpd', function () {
    if (! ($bin = trim((string) shell_exec('which httpd')))) {
        $this->markTestSkipped('httpd not installed');
    }
    $free = function (): int {
        $s = stream_socket_server('tcp://127.0.0.1:0');
        $port = (int) substr(strrchr(stream_socket_get_name($s, false), ':'), 1);
        fclose($s);

        return $port;
    };
    [$listen, $echo] = [$free(), $free()];
    $dir = $this->tmp.'/apache-https';
    @mkdir($dir, 0775, true);
    file_put_contents("$dir/echo.php", '<?php echo $_SERVER["HTTP_X_FORWARDED_PROTO"] ?? "none";');
    $modules = dirname(glob('{'.dirname($bin, 2).'/lib/httpd/modules,/usr/lib/apache2/modules,/usr/libexec/apache2}/mod_proxy.so', GLOB_BRACE)[0] ?? '');
    $load = implode('', array_map(fn ($m) => "<IfModule !{$m}_module>\nLoadModule {$m}_module $modules/mod_$m.so\n</IfModule>\n",
        ['mpm_prefork', 'unixd', 'authz_core', 'proxy', 'proxy_http', 'headers', 'rewrite', 'unique_id']));
    $conf = str_replace('127.0.0.1:8000', "127.0.0.1:$echo", Generator::apache(app(RouteMap::class), "127.0.0.1:$listen", ['shop.test']));
    file_put_contents("$dir/httpd.conf", $load."ServerName localhost\nDefaultRuntimeDir $dir\nPidFile $dir/h.pid\nErrorLog $dir/e.log\n".$conf);
    $spawn = fn (array $cmd) => proc_open($cmd, [1 => ['file', "$dir/out.log", 'a'], 2 => ['file', "$dir/out.log", 'a']], $pipes);
    $procs = [$spawn([PHP_BINARY, '-S', "127.0.0.1:$echo", "$dir/echo.php"]), $spawn([$bin, '-X', '-f', "$dir/httpd.conf"])];
    $proto = fn (string $host) => @file_get_contents("http://127.0.0.1:$listen/x", false, stream_context_create(['http' => ['header' => "Host: $host", 'timeout' => 2]]));
    try {
        for ($i = 0; $i < 50 && $proto('up.test') === false; $i++) {
            usleep(100_000);
        }
        expect($proto('shop.test'))->toBe('https')->and($proto('Shop.Test:8443'))->toBe('https')
            ->and($proto('shop.testx'))->toBe('http')->and($proto('evilshop.test'))->toBe('http');
    } finally {
        foreach ($procs as $p) {
            proc_terminate($p);
            proc_close($p);
        }
    }
});

it('keeps the listen host, so a loopback proxy stays on loopback', function () {
    $map = app(Laneshift\RouteMap::class);
    $gen = fn (string $target, string $listen) => Laneshift\Proxy\Generator::generate($target, $map, $listen);
    expect($gen('nginx', '127.0.0.1:18600'))->toContain('listen 127.0.0.1:18600;')
        ->and($gen('apache', '127.0.0.1:18600'))->toContain('Listen 127.0.0.1:18600')
        ->and($gen('caddy', '127.0.0.1:18600'))->toContain(":18600 {\n\tbind 127.0.0.1\n")
        ->and($gen('nginx', ':80'))->toContain('listen 80;')
        ->and($gen('nginx', '0.0.0.0:80'))->toContain('listen 80;')
        ->and($gen('caddy', ':80'))->not->toContain('bind');
});
