<?php

use Laneshift\Proxy\Generator;
use Laneshift\RouteMap;

it('routes through a real caddy', function () {
    if (! ($caddy = getenv('CADDY') ?: trim((string) shell_exec('which caddy')))) {
        $this->markTestSkipped('caddy not installed');
    }
    $free = function (): int {
        $s = stream_socket_server('tcp://127.0.0.1:0');
        $port = (int) substr(strrchr(stream_socket_get_name($s, false), ':'), 1);
        fclose($s);

        return $port;
    };
    [$listen, $echo] = [$free(), $free()];
    $dir = $this->tmp.'/caddy';
    @mkdir($dir, 0775, true);
    file_put_contents("$dir/echo.php", '<?php echo $_SERVER["REQUEST_URI"];');
    $map = new RouteMap(['lanes' => ['rust' => ['url' => "http://127.0.0.1:$echo"], 'go' => ['url' => "http://127.0.0.1:$echo"]], 'php' => ['url' => "http://127.0.0.1:$echo"], 'routes' => [
        ['path' => '/x/pinned/*', 'lane' => 'php', 'methods' => ['GET']],
        ['path' => '/search*', 'lane' => 'rust'],
        ['path' => '/api/*/items', 'lane' => 'go'],
        ['path' => '/dots.v1/*', 'lane' => 'rust'],
        ['path' => '/x/*', 'lane' => 'go'],
        ['path' => '/log*', 'lane' => 'rust'],
        ['path' => '/a b/{id}/$x+(y)', 'lane' => 'go'],
    ]]);
    file_put_contents("$dir/Caddyfile", "{\n\tadmin off\n\tauto_https off\n}\n".Generator::generate('caddy', $map, "127.0.0.1:$listen"));
    $spawn = fn (array $cmd) => proc_open($cmd, [1 => ['file', "$dir/out.log", 'a'], 2 => ['file', "$dir/out.log", 'a']], $pipes);
    $procs = [$spawn([PHP_BINARY, '-S', "127.0.0.1:$echo", "$dir/echo.php"]), $spawn([$caddy, 'run', '--config', "$dir/Caddyfile", '--adapter', 'caddyfile'])];
    $lane = function (string $method, string $path) use ($listen) {
        $h = @get_headers("http://127.0.0.1:$listen$path", true, stream_context_create(['http' => ['method' => $method, 'ignore_errors' => true, 'timeout' => 2]]));

        return $h ? (array_change_key_case($h)['x-laneshift-lane'] ?? null) : null;
    };
    try {
        for ($i = 0; $i < 100 && $lane('GET', '/nothing') !== 'php'; $i++) {
            usleep(100_000);
        }
        $want = [
            'GET /search' => 'rust', 'GET /searching' => 'rust', 'GET /search/a?q=1&r=%20x' => 'rust', 'GET /SEARCH' => 'php',
            'GET /api/7/items' => 'go', 'GET /api/a/b/items' => 'go', 'GET /api/items' => 'php', 'GET /dots.v1/a' => 'rust', 'GET /dotsXv1/a' => 'php',
            'GET /logs' => 'rust', 'POST /login' => 'php', 'POST /LogIn' => 'php', 'POST /log%69n' => 'php', 'POST /login/' => 'php',
            'GET /x/pinned/5' => 'php', 'HEAD /x/pinned/5' => 'php', 'GET /x/%70inned/5' => 'php', 'PUT /x/pinned/5' => 'go', 'GET /x/other' => 'go',
            'GET /a%20b/%7Bid%7D/$x+(y)' => 'go',
        ];
        $got = [];
        foreach (array_keys($want) as $k) {
            $got[$k] = $lane(...explode(' ', $k, 2));
        }
        expect($got)->toBe($want);
    } finally {
        foreach ($procs as $p) {
            proc_terminate($p);
            proc_close($p);
        }
    }
});
