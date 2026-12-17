<?php

// The oracle: real Laravel (tests/parity/php/vendor, `composer install` there) decides what is right.
//   PARITY_REDIS_PORT=6519 go test ./parity/          (in go/; a throwaway redis, never yours)
//   PARITY_REDIS_PORT=6519 cargo test --features parity --test parity   (in crates/laneshift)
// Each mismatch is written to tests/parity/out/*.jsonl; failing/ lists the rows still open (empty when every area matches).
//   php oracle.php gen                      writes cases/<area>.json (deterministic; commit them)
//   php oracle.php <op> <redis-port> < json  batch operations the Go and Rust tests call back into
declare(strict_types=1);

namespace {

require __DIR__.'/php/vendor/autoload.php';
spl_autoload_register(function (string $c) {
    if (str_starts_with($c, 'Laneshift\\')) {
        require __DIR__.'/../../src/'.str_replace('\\', '/', substr($c, 10)).'.php';
    }
});

use Carbon\Carbon;
use Illuminate\Cache\RateLimiter;
use Illuminate\Cache\RedisStore;
use Illuminate\Cache\Repository;
use Illuminate\Container\Container;
use Illuminate\Cookie\CookieValuePrefix;
use Illuminate\Encryption\Encrypter;
use Illuminate\Filesystem\Filesystem;
use Illuminate\Http\Request;
use Illuminate\Pagination\Cursor;
use Illuminate\Pagination\CursorPaginator;
use Illuminate\Pagination\LengthAwarePaginator;
use Illuminate\Pagination\Paginator;
use Illuminate\Queue\RedisQueue;
use Illuminate\Redis\RedisManager;
use Illuminate\Routing\Route;
use Illuminate\Routing\RouteCollection;
use Illuminate\Routing\UrlGenerator;
use Illuminate\Session\CacheBasedSessionHandler;
use Illuminate\Session\Store;
use Illuminate\Translation\FileLoader;
use Illuminate\Translation\Translator;
use Illuminate\Validation\Factory;
use Laneshift\Flags;

error_reporting(E_ALL & ~E_DEPRECATED);
// as Laravel's HandleExceptions: a warning is an exception, never a silently different answer
set_error_handler(function (int $level, string $message, string $file = '', int $line = 0) {
    if (error_reporting() & $level) {
        throw new \ErrorException($message, 0, $level, $file, $line);
    }

    return true;
});
ini_set('serialize_precision', '-1');
ini_set('precision', '14');
date_default_timezone_set('UTC');

const KEY32 = 'base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=';
const KEY16 = 'base64:AAECAwQFBgcICQoLDA0ODw==';
const OLD32 = 'base64:Hh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4=';
const NOW = 1_800_000_000;

if (! str_starts_with(\Illuminate\Foundation\Application::VERSION, '13.48.')) {
    fwrite(STDERR, 'oracle must be Laravel 13.48, got '.\Illuminate\Foundation\Application::VERSION."\n");
    exit(1);
}

// ---- tagged values: carry PHP types through JSON ----

function tstr(string $s): array
{
    return mb_check_encoding($s, 'UTF-8') ? ['s' => $s] : ['x' => base64_encode($s)];
}

function tag(mixed $v): mixed
{
    return match (true) {
        $v === null, is_bool($v) => $v,
        is_int($v) => ['i' => (string) $v],
        is_float($v) => ['f' => is_nan($v) ? 'NaN' : (is_infinite($v) ? ($v > 0 ? 'Inf' : '-Inf') : var_export($v, true))],
        is_string($v) => tstr($v),
        is_array($v) => ['a' => array_map(fn ($k, $e) => [tag($k), tag($e)], array_keys($v), array_values($v))],
        is_object($v) => ['o' => $v::class, 'p' => array_map(fn ($k, $e) => [tstr((string) $k), tag($e)], array_keys((array) $v), array_values((array) $v))],
    };
}

function untag(mixed $t): mixed
{
    if ($t === null || is_bool($t)) {
        return $t;
    }
    if (isset($t['i'])) {
        return (int) $t['i'];
    }
    if (isset($t['f'])) {
        return match ($t['f']) {
            'NaN' => NAN, 'Inf' => INF, '-Inf' => -INF, default => (float) $t['f']
        };
    }
    if (isset($t['s'])) {
        return $t['s'];
    }
    if (isset($t['x'])) {
        return base64_decode($t['x']);
    }
    if (isset($t['o'])) {
        $o = new \stdClass;
        foreach ($t['p'] as [$k, $v]) {
            $o->{untag($k)} = untag($v);
        }

        return $o;
    }
    $out = [];
    foreach ($t['a'] as [$k, $v]) {
        $out[untag($k)] = untag($v);
    }

    return $out;
}

function json(mixed $v): string
{
    return json_encode($v, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PRESERVE_ZERO_FRACTION | JSON_THROW_ON_ERROR);
}

// ---- Laravel pieces ----

function redisManager(int $port): RedisManager
{
    return new RedisManager(Container::getInstance(), 'phpredis', ['client' => 'phpredis', 'options' => ['prefix' => ''], 'default' => ['host' => '127.0.0.1', 'port' => $port, 'database' => 0]]);
}

function repo(int $port, string $prefix): Repository
{
    return new Repository(new RedisStore(redisManager($port), $prefix, 'default'));
}

function validatorFactory(): Factory
{
    static $f;

    return $f ??= new Factory(new Translator(new FileLoader(new Filesystem, __DIR__.'/php/vendor/laravel/framework/src/Illuminate/Translation/lang'), 'en'), Container::getInstance());
}

function urlGen(string $key, string $root = 'https://app.test', array $previous = []): UrlGenerator
{
    $routes = new RouteCollection;
    $route = new Route(['GET'], '{p?}', ['as' => 'r']);
    $route->where('p', '.*');
    $routes->add($route);
    $routes->refreshNameLookups();
    $g = new UrlGenerator($routes, Request::create($root.'/'));
    $g->setKeyResolver(fn () => [$key, ...$previous]);

    return $g;
}

// ---- generators ----

/** Values every area draws from. */
function scalars(): array
{
    return [null, true, false, 0, 1, -1, 2, 42, PHP_INT_MAX, PHP_INT_MIN, 0.0, -0.0, 1.0, 1.5, -2.25, 0.1, 0.1 + 0.2, 1e3, 1e15, 1e16, 1e21, 1e25, 1.0E-7, 3.14159265358979, 9007199254740993, INF, -INF,
        '', ' ', '0', '1', '-1', '007', '1.5', '1.50', '1e3', '.5', '1.', '+1', ' 1', '1 ', "1\n", '0x1A', '1_000', 'NaN', 'INF', 'infinity', '-0', '9223372036854775808', '1e400',
        'hello', 'héllo wörld', "e\u{301}", '日本語', '😀🎉', "a\0b", "line\nbreak\ttab", '"quoted"', "it's", 'back\\slash', '<a href="x">&amp;</a>', 'a:b;c{d}', 's:3:"abc";', 'N;', 'null', 'true', '{"a":1}', str_repeat('x', 5000), "\xff\xfe", "\x80abc"];
}

function arrays(): array
{
    return [[], [1, 2, 3], [null], [true, false], ['a' => 1], ['a' => ['b' => ['c' => null]]], [1 => 'x', 0 => 'y'], [5 => 'sparse'], ['01' => 'str key', 1 => 'int key'], ['x', 'k' => 'v'],
        [[]], [[1, [2, [3]]]], ['é' => '😀'], ['' => 'empty key'], [-1 => 'neg'], ['f' => 1.0, 'g' => 1.5, 'h' => -0.0], ['list' => [], 'n' => null, 'e' => ''], range(0, 40), ['0' => 'a', '1' => 'b'], ['a.b' => 1, 'a' => ['b' => 2]]];
}

function genValidation(): array
{
    $values = ['null', 'true', 'false', '0', '1', '-1', '2', '5', '5.0', '5.5', '-0.0', '0.1', '1e3', '12345', '9223372036854775807', '9223372036854775808',
        '""', '" "', '"   "', '"\t"', '"0"', '"1"', '"00"', '"01"', '"+1"', '"-0"', '"-1"', '"2"', '"5"', '"1.0"', '"5.5"', '"1."', '".5"', '"1e3"', '"0x1A"', '" 1"', '"1 "', '"1\n"', '"12"', '"123"', '"9223372036854775808"', '"1e400"',
        '"١٢"', '"１２"', '"abc"', '"ABC"', '"a b"', '"é"', '"é"', '"ééé"', '"éé"', '"日本語"', '"😀"', '"😀😀😀"', '"a-b_c"', '"abc\n"', '" abc "', '"a\u0000b"', '" "', '"　"', '"​"',
        '"yes"', '"on"', '"true"', '"false"', '"no"', '"off"', '"TRUE"', '"Yes"',
        '"a@b.com"', '"a@b"', '"a..b@c.com"', '".a@c.com"', '"a.@c.com"', '"\"a b\"@c.com"', '"ü@bücher.de"', '"a@[1.2.3.4]"', '"a@[999.1.1.1]"', '"a@[IPv6:::1]"', '"a@localhost"', '" a@b.com"', '"a@b.com\n"', '"a@-b.com"', '"a@b_c.com"', '"a@@b.com"', '"(c)a@b.com"', '"a b@c.com"', '"😀@b.com"',
        '"http://example.com"', '"http://localhost"', '"https://é.com/p?q=1#f"', '"http://"', '"javascript:alert(1)"', '"javascript://alert(1)"', '"data://text/html"', '"HTTP://EXAMPLE.COM"', '"http://a_b.com"', '"http://example.com:99999"', '"http://exa mple.com"', '"http://[::1]/"', '"//x.com"', '"http://user:pa ss@x.com"', '"http://1.2.3.4"', '"http://example.com\n"', '"http://-a.com"', '"http://a..com"', '"ftp://x.y"', '"file:///etc/passwd"', '"mailto:a@b.com"',
        '"550e8400-e29b-41d4-a716-446655440000"', '"00000000-0000-0000-0000-000000000000"', '"ffffffff-ffff-ffff-ffff-ffffffffffff"', '"550E8400-E29B-41D4-A716-446655440000"', '"{550e8400-e29b-41d4-a716-446655440000}"', '"550e8400-e29b-41d4-a716-446655440000\n"', '"550e8400e29b41d4a716446655440000"',
        '"2024-02-29"', '"2023-02-29"', '"2024-02-30"', '"2024-13-01"', '"2024-1-5"', '"01/02/2024"', '"13/01/2024"', '"31-12-2024"', '"31.12.2024"', '"2024-01-01T25:00:00"', '"2024-01-01 10:00:00+14:00"', '"2024-01-01T10:00:00Z"', '"2024-01-01T10:00:00.123456-12:00"', '"2024-01-01 24:00:00"', '"@123"', '"now"', '"today"', '"tomorrow"', '"next monday"', '"+1 week"', '"20240101"', '"1 January 2024"', '"Jan 1, 2024"', '"Mon, 01 Jan 2024 10:00:00 GMT"', '"0000-00-00"', '"2024"', '"2024-01"', '"12:00"', '"2024-W01"', '"2024-001"', '" 2024-01-01 "', '"9999-12-31"', '"1600-01-01"', '"2024-01-01 Europe/Paris"',
        '[]', '[1]', '["a"]', '["a","b"]', '["a","1"]', '[1,2,3]', '{}', '{"a":1}', '{"a":"1","b":"yes"}', '[null]', '[[1]]', '["abc"]'];
    $rules = ['required', 'present', 'filled', 'nullable|string', 'string', 'integer', 'numeric', 'boolean', 'array', 'email', 'url', 'uuid', 'uuid:4', 'alpha', 'alpha:ascii', 'alpha_num', 'alpha_dash', 'date',
        'min:2', 'max:3', 'size:3', 'between:2,4', 'integer|min:2', 'numeric|max:3', 'numeric|size:5', 'integer|between:-1,1', 'array|max:1', 'array|size:2', 'string|max:3', 'string|min:2', 'in:a,1,yes', 'not_in:a,1', 'array|in:a,b', 'regex:/^[a-z]+$/', 'regex:/^\d+$/', 'not_regex:/a/i', 'regex:/^.{3}$/u', 'regex:/^\w+$/', 'regex:/^abc$/', 'accepted', 'declined', 'digits:2', 'digits_between:1,3', 'required|integer', 'nullable|date', 'nullable|integer|min:1', 'sometimes|required', 'bail|required|string|min:3', 'required|email|max:10'];
    $out = [];
    $add = function (string $input, array $rules) use (&$out) {
        $data = json_decode($input, true, 512, JSON_THROW_ON_ERROR);
        $case = ['id' => count($out), 'input' => $input, 'rules' => $rules];
        try {
            $v = validatorFactory()->make($data, $rules);
            $case['pass'] = $v->passes();
            $case['errors'] = $case['pass'] ? new \stdClass : $v->errors()->toArray();
            $case['validated'] = $case['pass'] ? json($v->validated()) : null;
        } catch (\Throwable $e) {
            $case['pass'] = false;
            $case['throws'] = $e::class;
            $case['errors'] = new \stdClass;
            $case['validated'] = null;
        }
        $out[] = $case;
    };
    foreach ($rules as $r) {
        foreach ($values as $v) {
            $add('{"f":'.$v.'}', ['f' => $r]);
        }
        $add('{}', ['f' => $r]);
    }
    // cross-field and wildcard shapes
    $pairs = [['"a"', '"a"'], ['"1"', '1'], ['1', '1.0'], ['"1"', '"1.0"'], ['null', '""'], ['0', 'false'], ['"0"', 'false'], ['[1,2]', '[1,2]'], ['[1]', '["1"]'], ['"abc"', '"ABC"'], ['{"a":1,"b":2}', '{"b":2,"a":1}'], ['1e3', '1000'], ['""', 'null']];
    foreach ($pairs as [$a, $b]) {
        foreach (['same:b', 'different:b'] as $r) {
            $add('{"f":'.$a.',"b":'.$b.'}', ['f' => $r]);
        }
        $add('{"f":'.$a.',"f_confirmation":'.$b.'}', ['f' => 'confirmed']);
    }
    $items = ['[]', '{}', 'null', '"x"', '[{"a":1}]', '[{"a":1},{"a":"x"}]', '[{"a":null},{}]', '[{"b":1}]', '{"k":{"a":2},"z":{"a":"no"}}', '[1,"a",null,""]', '[[1,2],["x"]]', '[{"a":1,"extra":"leak"}]'];
    foreach ($items as $i) {
        foreach ([['items' => 'array', 'items.*.a' => 'required|integer'], ['items.*.a' => 'integer'], ['items.*' => 'integer'], ['items' => 'required|array', 'items.*' => 'nullable|string|max:2'], ['items.*.*' => 'integer'], ['items' => 'array'], ['items.0.a' => 'required'], ['items.*.a' => 'sometimes|required|string']] as $r) {
            $add('{"items":'.$i.',"other":1}', $r);
        }
    }
    foreach (['{"a":{"b":1,"c":2}}', '{"a":{}}', '{"a":null}', '{"a.b":1}', '{"a":[]}', '{}'] as $i) {
        foreach ([['a' => 'array'], ['a.b' => 'required'], ['a' => 'array', 'a.b' => 'integer'], ['a.b' => 'nullable'], ['a' => 'required', 'a.z' => 'nullable']] as $r) {
            $add($i, $r);
        }
    }

    return $out;
}

function genCrypt(): array
{
    $out = [];
    $values = array_merge(scalars(), arrays(), [(object) [], (object) ['a' => 1]]);
    foreach ([['AES-256-CBC', KEY32], ['AES-256-GCM', KEY32], ['AES-128-CBC', KEY16], ['AES-128-GCM', KEY16]] as [$cipher, $key]) {
        $enc = new Encrypter(base64_decode(substr($key, 7)), $cipher);
        foreach ($values as $i => $v) {
            if (! str_starts_with($cipher, 'AES-256') && $i % 7) {
                continue;
            }
            $out[] = ['id' => count($out), 'kind' => 'value', 'cipher' => $cipher, 'key' => $key, 'value' => tag($v), 'payload' => $enc->encrypt($v)];
            if (is_string($v)) {
                $out[] = ['id' => count($out), 'kind' => 'string', 'cipher' => $cipher, 'key' => $key, 'value' => tag($v), 'payload' => $enc->encryptString($v)];
            }
        }
        // tampering: whatever PHP refuses, the lanes must refuse
        foreach (['hello world 0123456789', '', str_repeat('A', 40)] as $plain) {
            $good = json_decode(base64_decode($enc->encryptString($plain)), true);
            $gcm = str_ends_with($cipher, 'GCM');
            $b = fn (array $p) => base64_encode(json_encode($p, JSON_UNESCAPED_SLASHES));
            $flip = function (string $b64, int $at) {
                $r = base64_decode($b64);
                if ($r === '') {
                    return $b64;
                }
                $r[$at % strlen($r)] = chr(ord($r[$at % strlen($r)]) ^ 1);

                return base64_encode($r);
            };
            $muts = [
                'untouched' => $b($good),
                'flip-iv' => $b(['iv' => $flip($good['iv'], 0)] + $good),
                'flip-value' => $b(['value' => $flip($good['value'], 0)] + $good),
                'no-mac-key' => $b(array_diff_key($good, ['mac' => 1])),
                'mac-empty' => $b(['mac' => ''] + $good),
                'mac-upper' => $b(['mac' => strtoupper($good['mac'])] + $good),
                'mac-space' => $b(['mac' => $good['mac'].' '] + $good),
                'mac-number' => $b(['mac' => 0] + $good),
                'iv-number' => $b(['iv' => 1] + $good),
                'value-null' => $b(['value' => null] + $good),
                'extra-field' => $b($good + ['junk' => 'x']),
                'tag-added' => $b(['tag' => base64_encode(str_repeat('t', 16))] + $good),
                'tag-empty' => $b(['tag' => ''] + $good),
                'tag-null' => $b(['tag' => null] + $good),
                'tag-number' => $b(['tag' => 0] + $good),
                'tag-array' => $b(['tag' => []] + $good),
                'mac-on-gcm' => $b(['mac' => str_repeat('0', 64)] + $good),
                'dup-mac-first-bad' => base64_encode('{"iv":"'.$good['iv'].'","value":"'.$good['value'].'","mac":"00","mac":"'.$good['mac'].'"'.($gcm ? ',"tag":"'.$good['tag'].'"' : '').'}'),
                'upper-keys' => $b(array_combine(array_map('strtoupper', array_keys($good)), array_values($good))),
                'iv-short' => $b(['iv' => base64_encode('short')] + $good),
                'iv-nopad' => $b(['iv' => rtrim($good['iv'], '=')] + $good),
                'iv-newline' => $b(['iv' => substr($good['iv'], 0, 4)."\n".substr($good['iv'], 4)] + $good),
                'value-newline' => $b(['value' => substr($good['value'], 0, 4)."\r\n".substr($good['value'], 4)] + $good),
                'outer-newline' => substr($b($good), 0, 8)."\n".substr($b($good), 8),
                'outer-space' => ' '.$b($good),
                'outer-nopad' => rtrim($b($good), '='),
                'outer-urlsafe' => strtr($b($good), '+/', '-_'),
                'outer-trailing-junk' => $b($good).'!',
                'json-trailing' => base64_encode(json_encode($good).'x'),
                'not-object' => base64_encode('[1,2]'),
                'empty' => '',
            ];
            if ($gcm) {
                $v = base64_decode($good['value']);
                $t = base64_decode($good['tag']);
                $muts['flip-tag'] = $b(['tag' => $flip($good['tag'], 3)] + $good);
                foreach ([4, 8, 12, 15] as $n) {
                    $muts["tag-truncated-$n"] = $b(['tag' => base64_encode(substr($t, 0, $n))] + $good);
                    // move ciphertext/tag boundary: same concatenation, different split
                    $muts["boundary-value-takes-$n"] = $b(['value' => base64_encode($v.substr($t, 0, 16 - $n)), 'tag' => base64_encode(substr($t, 16 - $n))] + $good);
                }
                if (strlen($v) >= 4) {
                    $muts['boundary-tag-takes-4'] = $b(['value' => base64_encode(substr($v, 0, -4)), 'tag' => base64_encode(substr($v, -4).$t)] + $good);
                }
            }
            foreach ($muts as $name => $payload) {
                try {
                    $plainOut = $enc->decryptString($payload);
                    $ok = true;
                } catch (\Throwable) {
                    $plainOut = null;
                    $ok = false;
                }
                $out[] = ['id' => count($out), 'kind' => 'tamper', 'name' => $name, 'cipher' => $cipher, 'key' => $key, 'payload' => $payload, 'ok' => $ok, 'value' => $ok ? tag($plainOut) : null];
            }
        }
    }
    // previous keys
    $old = new Encrypter(base64_decode(substr(OLD32, 7)), 'AES-256-CBC');
    $out[] = ['id' => count($out), 'kind' => 'previous', 'cipher' => 'AES-256-CBC', 'key' => KEY32, 'payload' => $old->encryptString('old'), 'value' => tag('old')];

    return $out;
}

function genSigned(): array
{
    Carbon::setTestNow(Carbon::createFromTimestamp(NOW, 'UTC'));
    $out = [];
    $verify = function (string $url, bool $absolute, array $ignore, array $previous = []) {
        $req = Request::create($url);

        return urlGen(KEY32, previous: $previous)->hasValidSignature($req, $absolute, $ignore);
    };
    $paths = ['unsubscribe', 'a/b/c', 'caf%C3%A9', 'sp%20ace', 'x/%2F/y', 'deep/path/', '', 'semi;colon', "it's", 'at@sign', 'plus+path', 'tilde~'];
    $queries = ['', 'a=1', 'b=2&a=1', 'q=hello+world', 'q=hello%20world', 'q=%E6%97%A5%E6%9C%AC', 'q=%F0%9F%98%80', 'e=', 'flag', 'a[]=1&a[]=2', 'a%5B0%5D=x', 'a[b][c]=d', 'x=1&x=2', 'z=1&Z=2&a10=3&a9=4&_=5', 'n=007', 'f=1.50', 'amp=a%26b', 'eq=a%3Db', 'hash=%23', 'pct=%25', 'slash=a/b', 'colon=a:b', 'comma=a,b', 'dot.key=1', 'sp%20key=1', 'u=https%3A%2F%2Fx.test%2F%3Fy%3D1', 'nul=%00', '1=a&0=b', '10=a&9=b', 'tilde=~', 'star=*', 'quote=%22%27', 'empty=&also='];
    // signing: what URL does Laravel produce, and does each lane produce it byte for byte?
    foreach ($queries as $i => $q) {
        foreach ([0, 1, 2] as $pi) {
            $path = $paths[($i + $pi * 5) % count($paths)];
            foreach ([null, NOW + 3600] as $exp) {
                $root = 'https://app.test';
                $input = $root.($path === '' ? '' : '/'.$path).($q === '' ? '' : '?'.$q);
                parse_str($q, $params);
                if (isset($params['signature']) || isset($params['expires'])) {
                    continue;
                }
                foreach ([true, false] as $absolute) {
                    try {
                        $g = urlGen(KEY32);
                        $routeParams = ($path === '' ? [] : ['p' => rawurldecode($path)]) + $params;
                        $url = $exp ? $g->temporarySignedRoute('r', Carbon::createFromTimestamp($exp), $routeParams, $absolute) : $g->signedRoute('r', $routeParams, null, $absolute);
                    } catch (\Throwable $e) {
                        continue;
                    }
                    $full = $absolute ? $url : $root.$url;
                    $out[] = ['id' => count($out), 'kind' => 'make', 'input' => $absolute ? $input : '/'.ltrim(substr($input, strlen($root)), '/'), 'expires' => $exp, 'absolute' => $absolute, 'url' => $url, 'valid' => $verify($full, $absolute, [])];
                }
            }
        }
    }
    // verification: start from good URLs and mutate
    $sign = fn (string $unsigned, string $key = KEY32) => $unsigned.(str_contains($unsigned, '?') ? '&' : '?').'signature='.hash_hmac('sha256', $unsigned, $key);
    $bases = ['https://app.test/u?id=1', 'https://app.test/u', 'https://app.test/u?expires='.(NOW + 60).'&id=1', 'https://app.test/u?expires='.(NOW - 60).'&id=1', 'https://app.test/u?id=%C3%A9&q=a+b', 'https://app.test/?id=1', 'https://app.test/a/b?x=1&y=2'];
    foreach (['abc', '', '0', '-1', '-99999999999', '1.5', '1e12', '1e3', '99999999999999999999', ' 100', '100 ', '+100', '0x10', (NOW - 1).'.9', (NOW).'', (NOW - 1).'', (NOW + 1).'', '00'.(NOW - 60), (NOW - 60).'abc', 'NaN', '%20100', '100%0A', '١٠٠'] as $e) {
        $bases[] = 'https://app.test/u?expires='.$e.'&id=1';
    }
    $bases[] = 'https://app.test/u?expires='.(NOW - 60).'&expires='.(NOW + 60);
    $bases[] = 'https://app.test/u?expires='.(NOW + 60).'&expires='.(NOW - 60);
    $bases[] = 'https://app.test/u?expires[]=1&id=1';
    foreach ($bases as $bi => $unsigned) {
        $good = $sign($unsigned);
        $muts = ['good' => $good];
        if ($bi < 7) {
            $sig = substr($good, -64);
            $muts += [
                'old-key' => $sign($unsigned, OLD32),
                'other-key' => $sign($unsigned, 'nope'),
                'decoded-key' => $sign($unsigned, base64_decode(substr(KEY32, 7))),
                'no-signature' => $unsigned,
                'empty-signature' => $unsigned.'&signature=',
                'upper-signature' => substr($good, 0, -64).strtoupper($sig),
                'truncated' => substr($good, 0, -1),
                'appended' => $good.'0',
                'extra-after' => $good.'&admin=1',
                'extra-before' => str_replace('signature=', 'admin=1&signature=', $good),
                'dup-signature-bad-first' => str_replace('signature=', 'signature=bad&signature=', $good),
                'dup-signature-bad-last' => $good.'&signature=bad',
                'signature-array' => str_replace('signature=', 'signature[]=', $good),
                'signature-encoded-name' => str_replace('signature=', 'sig%6Eature=', $good),
                'signature-first' => preg_replace('~\?(.*)[&?]?signature=([0-9a-f]+)$~', '?signature=$2&$1', $good),
                'trailing-amp' => $good.'&',
                'double-amp' => str_replace('&signature', '&&signature', $good),
                'trailing-hash' => $good.'#frag',
                'http-scheme' => 'http://'.substr($good, 8),
                'other-host' => str_replace('app.test', 'evil.test', $good),
                'host-case' => str_replace('app.test', 'APP.test', $good),
                'port-443' => str_replace('app.test', 'app.test:443', $good),
                'port-8443' => str_replace('app.test', 'app.test:8443', $good),
                'trailing-slash' => preg_replace('~\?~', '/?', $good, 1),
                'double-slash' => str_replace('app.test/', 'app.test//', $good),
                'dot-segment' => str_replace('app.test/', 'app.test/./', $good),
                'path-changed' => str_replace('app.test/', 'app.test/admin/', $good),
                'path-encoded' => str_replace('/u?', '/%75?', $good),
                'value-changed' => str_replace('id=1', 'id=2', $good),
                'value-encoded' => str_replace('id=1', 'id=%31', $good),
                'ignored-param' => $good.'&utm=x',
                'ignored-param-first' => str_replace('?', '?utm=x&', $good),
                'ignored-encoded-name' => $good.'&ut%6D=x',
                'semicolon' => $good.';admin=1',
                'expires-added' => $good.'&expires='.(NOW + 600),
            ];
        }
        foreach ($muts as $name => $url) {
            foreach ([[true, []], [false, []], [true, ['utm']]] as [$absolute, $ignore]) {
                if (($absolute === false || $ignore) && $bi >= 7) {
                    continue;
                }
                $u = $url;
                if (! $absolute) { // a relative signature is over the path and query only
                    if ($name === 'good' || $name === 'old-key') {
                        $rel = substr($unsigned, strlen('https://app.test'));
                        $rel = str_starts_with($rel, '/?') ? '/'.substr($rel, 1) : $rel;
                        $u = 'https://app.test'.$sign($rel, $name === 'old-key' ? OLD32 : KEY32);
                    }
                }
                try {
                    $valid = $verify($u, $absolute, $ignore);
                    $correct = urlGen(KEY32)->hasCorrectSignature(Request::create($u), $absolute, $ignore);
                } catch (\Throwable) {
                    $valid = $correct = false;
                }
                $out[] = ['id' => count($out), 'kind' => 'verify', 'name' => $name, 'url' => $u, 'absolute' => $absolute, 'ignore' => $ignore, 'valid' => $valid, 'correct' => $correct];
            }
        }
        $out[] = ['id' => count($out), 'kind' => 'verify', 'name' => 'previous-key', 'url' => $sign($unsigned, OLD32), 'absolute' => true, 'ignore' => [], 'previous' => [OLD32], 'valid' => $verify($sign($unsigned, OLD32), true, [], [OLD32]), 'correct' => true];
    }

    return $out;
}

function cacheValues(): array
{
    $out = [];
    foreach (array_merge(scalars(), arrays(), ['123', '12.0', '-12', '1E5', ' 12 ', '12abc', '۱۲', (object) [], (object) ['a' => 1, 'é' => [1.5]]]) as $v) {
        $out[] = $v;
    }

    return $out;
}

function genCache(): array
{
    $keys = ['k', '', 'key with space', 'a:b:c', 'é😀', '{tag}', "nl\nkey", str_repeat('k', 600), '*', 'k?[1]', '0', 'UPPER', 'a.b'];
    $out = [];
    foreach (cacheValues() as $i => $v) {
        $out[] = ['id' => $i, 'key' => $keys[$i % count($keys)].'#'.$i, 'value' => tag($v)];
    }

    return $out;
}

function genRateKeys(): array
{
    $chars = ['a', 'Z', '1', ' ', '&', ';', '<', '>', '"', "'", '|', '.', ':', '@', '/', '\\', 'é', 'è', 'e', 'ñ', 'ü', 'ß', 'æ', 'Æ', 'ø', 'ç', 'œ', 'š', 'Ÿ', '€', '©', '®', '™', '½', '±', '×', '÷', 'α', 'Ω', 'θ', 'ϑ', '∑', '→', '—', '…', '‘', '“', '♠', '日', '😀', "\u{301}", "\u{a0}", "\u{ad}", "\0", "\n", "\t", "\x7f", "\u{80}", "\u{9f}", "\u{fdd0}", "\u{fffd}", "\u{10ffff}", "\xff", "\xc3", '&amp;', '&eacute;', '&#039;', '&nbsp', 'amp;', '&ab1;', '&x;', 'ℵ', 'ℑ', '⌈', '〈', '◊', 'ƒ', 'ˆ', '˜', "\u{2002}", "\u{200c}", '‰', '⁄', '&Tab;'];
    mt_srand(1348);
    $keys = $chars;
    foreach ($chars as $c) {
        $keys[] = "user:$c|127.0.0.1";
    }
    for ($i = 0; $i < 250; $i++) {
        $k = '';
        for ($j = mt_rand(1, 8); $j > 0; $j--) {
            $k .= $chars[mt_rand(0, count($chars) - 1)];
        }
        $keys[] = $k;
    }
    $rl = new RateLimiter(repo(1, ''));

    return array_map(fn ($i, $k) => ['id' => $i, 'key' => base64_encode($k), 'clean' => base64_encode($rl->cleanRateLimiterKey($k))], array_keys($keys), $keys);
}

function genResource(): array
{
    // JsonResponse is all the resource needs from the response factory
    Container::getInstance()->instance(\Illuminate\Contracts\Routing\ResponseFactory::class, (new \ReflectionClass(\Illuminate\Routing\ResponseFactory::class))->newInstanceWithoutConstructor());
    Container::getInstance()->instance('translator', validatorFactory()->getTranslator());
    $out = [];
    $emit = function (array $case, $paginator) use (&$out) {
        $resource = \Illuminate\Http\Resources\Json\JsonResource::collection($paginator);
        $body = $resource->toResponse(Request::create('https://app.test/items'))->getContent();
        $out[] = ['id' => count($out)] + $case + ['json' => $body];
    };
    $items = fn (int $n) => array_map(fn ($i) => ['id' => $i, 'name' => "n$i é/<&>"], $n ? range(1, $n) : []);
    $paths = ['https://app.test/items', 'https://app.test/', '/', 'https://app.test/items/', 'https://app.test/a?x=1', 'https://app.test/caf%C3%A9', 'https://app.test/items//'];
    $queries = [[], [['q', 'é & b']], [['page', '9'], ['z', '1']], [['a[0]', 'x'], ['a[1]', 'y']], [['', 'e']], [['q', '']], [['b', '2'], ['a', '1']], [['s', 'a+b c~*\'()!']]];
    mt_srand(48);
    $lp = [[0, 15, 1], [1, 15, 1], [15, 15, 1], [16, 15, 1], [16, 15, 2], [100, 1, 1], [100, 1, 50], [100, 1, 100], [13, 1, 7], [14, 1, 7], [14, 1, 8], [15, 1, 8], [100, 10, 11], [5, 10, 3], [1000000000000, 7, 3], [200, 10, 7], [200, 10, 8], [200, 10, 13], [200, 10, 14], [0, 15, 5]];
    for ($i = 0; $i < 100; $i++) {
        $lp[] = [mt_rand(0, 500), mt_rand(1, 30), mt_rand(1, 40)];
    }
    foreach ($lp as $i => [$total, $per, $page]) {
        $path = $paths[$i % count($paths)];
        $q = $queries[$i % count($queries)];
        $n = max(0, min($per, $total - ($page - 1) * $per));
        $p = new LengthAwarePaginator($items((int) min($n, 3)), $total, $per, $page, ['path' => $path]);
        foreach ($q as [$k, $v]) {
            $p->appends($k, $v);
        }
        $emit(['kind' => 'length', 'items' => (int) min($n, 3), 'total' => $total, 'per' => $per, 'page' => $page, 'path' => $path, 'query' => $q], $p);
    }
    for ($i = 0; $i < 60; $i++) {
        $per = [1, 2, 3, 15][$i % 4];
        $page = [1, 1, 2, 3, 10][$i % 5];
        $n = mt_rand(0, $per + 1);
        $path = $paths[$i % count($paths)];
        $q = $queries[$i % count($queries)];
        $p = new Paginator($items($n), $per, $page, ['path' => $path]);
        foreach ($q as [$k, $v]) {
            $p->appends($k, $v);
        }
        $emit(['kind' => 'simple', 'items' => $n, 'per' => $per, 'page' => $page, 'path' => $path, 'query' => $q], $p);
    }
    $vals = [1, 0, -5, PHP_INT_MAX, 1.5, 1.0, 'abc', '', 'é😀', 'a/b', '<&>', "quote\"'", '2024-01-01 00:00:00', null, true, false, "\u{2028}"];
    foreach ($vals as $vi => $v) {
        foreach ([null, true, false] as $next) {
            foreach ([0, 2, 3] as $n) {
                $rows = [];
                for ($i = 0; $i < $n; $i++) {
                    $rows[] = ['created_at' => $v, 'id' => $i + 1];
                }
                $path = $paths[$vi % count($paths)];
                $q = $queries[($vi + $n) % count($queries)];
                $cursor = $next === null ? null : new Cursor(['created_at' => $v, 'id' => 10], $next);
                $p = new CursorPaginator($rows, 2, $cursor, ['path' => $path, 'parameters' => ['created_at', 'id']]);
                foreach ($q as [$k, $val]) {
                    $p->appends($k, $val);
                }
                $emit(['kind' => 'cursor', 'rows' => json_encode($rows), 'per' => 2, 'cursor' => $cursor?->encode(), 'path' => $path, 'query' => $q], $p);
            }
        }
    }
    // decoding arbitrary cursor strings
    $b = fn (string $s) => str_replace(['+', '/', '='], ['-', '_', ''], base64_encode($s));
    $raw = ['{"id":1,"_pointsToNextItems":true}', '{"id":"é","_pointsToNextItems":false}', '{"_pointsToNextItems":true}', '{"id":1}', '{"id":1,"_pointsToNextItems":1}', '{"id":1,"_pointsToNextItems":0}', '{"id":1,"_pointsToNextItems":"true"}', '{"id":1,"_pointsToNextItems":null}', '[]', '1', '"x"', 'null', '{', '', '{"id":{"a":1},"_pointsToNextItems":true}', '{"id":9223372036854775808,"_pointsToNextItems":true}', '{"id":1,"_pointsToNextItems":true} '];
    $strings = array_merge(array_map($b, $raw), array_map('base64_encode', $raw), ['!!!', '', '=', 'a', $b($raw[0]).'==', $b($raw[0]).'!', ' '.$b($raw[0]), substr($b($raw[0]), 0, 8)."\n".substr($b($raw[0]), 8)]);
    foreach ($strings as $s) {
        try {
            $c = Cursor::fromEncoded($s);
        } catch (\Throwable) {
            $c = null;
        }
        $dec = null;
        if ($c) {
            $arr = $c->toArray();
            $dec = ['next' => (bool) $c->pointsToNextItems(), 'params' => tag(array_diff_key($arr, ['_pointsToNextItems' => 1]))];
        }
        $out[] = ['id' => count($out), 'kind' => 'decode', 'encoded' => $s, 'decoded' => $dec];
    }

    return $out;
}

function genFlags(): array
{
    $flags = [true, false, null, 1, 0, 1.5, '', '0', 'yes', [], [1], ['a' => 1],
        ['enabled' => true], ['enabled' => false], ['enabled' => 1], ['enabled' => 0], ['enabled' => '1'], ['enabled' => '0'], ['enabled' => 'false'], ['enabled' => ''], ['enabled' => null], ['enabled' => 'yes'], ['enabled' => 1.0], ['enabled' => []], ['enabled' => [0]],
        ['percentage' => 100], ['users' => ['1']], ['lanes' => ['go']]];
    foreach ([0, 1, 37, 50, 99, 100, 101, -5, 50.9, 99.9, '50', ' 50', '50%', '50.5', '1e2', 'abc', '', null, true, false, [], PHP_INT_MAX] as $p) {
        $flags[] = ['enabled' => true, 'percentage' => $p];
    }
    foreach ([['1', '2'], [1, 2], [1.0], ['01'], [' 1'], [true], [null], '1', 1, ['a' => '1'], [''], ['user-é'], null] as $u) {
        $flags[] = ['enabled' => true, 'percentage' => 0, 'users' => $u];
    }
    foreach ([['go'], ['rust'], ['php'], ['go', 'rust'], [], 'go', 'rust', 'php', null, [null], ['GO'], ['a' => 'go'], [''], [1], 0, ''] as $l) {
        $flags[] = ['enabled' => true, 'lanes' => $l];
        $flags[] = ['enabled' => true, 'percentage' => 50, 'lanes' => $l, 'users' => ['7']];
    }
    $users = ['', '1', '2', '7', '42', '100', '12345', '9223372036854775807', '0', 'user-é', 'abc'];
    $out = [];
    foreach ($flags as $i => $f) {
        $name = "f$i".['', '-é', ' x', ':y'][$i % 4];
        $repo = arrayRepo();
        $repo->forever(Flags::PREFIX.$name, $f);
        $on = [];
        foreach (['go', 'rust'] as $lane) {
            foreach ($users as $u) {
                try {
                    $on[$lane][$u === '' ? '-' : "u$u"] = (new Flags($repo))->enabled($name, $u === '' ? null : $u, $lane);
                } catch (\Throwable) {
                    $on[$lane][$u === '' ? '-' : "u$u"] = false;
                }
            }
        }
        $out[] = ['id' => $i, 'name' => $name, 'flag' => tag($f), 'on' => $on];
    }

    return $out;
}

function arrayRepo(): Repository
{
    return new Repository(new \Illuminate\Cache\ArrayStore(true));
}

function sessionAttrs(): array
{
    $login = 'login_web_'.sha1('Illuminate\\Auth\\SessionGuard');
    $out = [];
    foreach ([1, 42, 0, -1, PHP_INT_MAX, '42', '0', '007', '9b2f0c1e-1111-4222-8333-444455556666', '01HZX3K8Q9', ' 1', '1.5', 1.5, 1.0, true, false, null, '', [], [1]] as $uid) {
        $out[] = [$login => $uid];
    }
    foreach (scalars() as $v) {
        $out[] = ['v' => $v, $login => 5];
    }
    foreach (arrays() as $v) {
        $out[] = ['v' => $v, $login => 5];
    }
    $out[] = [];
    $out[] = ['v' => (object) ['a' => 1]];
    $out[] = ['v' => (object) []];
    $out[] = [0 => 'int key', 'v' => 1];
    $out[] = [5 => 'x'];
    $out[] = ['_token' => 123];
    $out[] = ['_token' => ['a']];
    $out[] = ['password_hash_web' => 'h', $login => 3];

    return $out;
}

// ---- entry ----

$op = $argv[1] ?? '';
if ($op === 'gen') {
    @mkdir(__DIR__.'/cases');
    foreach (['validation' => genValidation(...), 'crypt' => genCrypt(...), 'signed' => genSigned(...), 'cache' => genCache(...), 'ratekeys' => genRateKeys(...), 'resource' => genResource(...), 'flags' => genFlags(...)] as $area => $gen) {
        $cases = $gen();
        file_put_contents(__DIR__."/cases/$area.json", "[\n".implode(",\n", array_map(fn ($c) => json($c), $cases))."\n]\n");
        echo "$area: ".count($cases)."\n";
    }
    exit;
}

$port = (int) $argv[2];
$in = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR | JSON_BIGINT_AS_STRING);
$raw = new \Redis;
$raw->connect('127.0.0.1', $port);
$out = [];

switch ($op) {
    case 'decrypt': // [{key, cipher, payload, string}]
        foreach ($in as $c) {
            try {
                $e = new Encrypter(base64_decode(substr($c['key'], 7)), $c['cipher']);
                $out[] = ['ok' => true, 'value' => tag($c['string'] ? $e->decryptString($c['payload']) : $e->decrypt($c['payload']))];
            } catch (\Throwable $ex) {
                $out[] = ['ok' => false, 'error' => $ex::class.': '.$ex->getMessage()];
            }
        }
        break;
    case 'verify': // [{url, absolute}] signed by a lane
        Carbon::setTestNow(Carbon::createFromTimestamp(NOW, 'UTC'));
        foreach ($in as $c) {
            $out[] = urlGen(KEY32)->hasValidSignature(Request::create($c['url']), $c['absolute']);
        }
        break;
    case 'cache_put': // {prefix, items:[{key, value}]} -> raw bytes
        $r = repo($port, $in['prefix']);
        foreach ($in['items'] as $c) {
            $r->forever($c['key'], untag($c['value']));
            $out[] = base64_encode((string) $raw->get($in['prefix'].$c['key']));
        }
        break;
    case 'cache_get':
        $r = repo($port, $in['prefix']);
        foreach ($in['items'] as $c) {
            try {
                $out[] = ['value' => tag($r->get($c['key'])), 'raw' => base64_encode((string) $raw->get($in['prefix'].$c['key']))];
            } catch (\Throwable $ex) {
                $out[] = ['error' => $ex->getMessage()];
            }
        }
        break;
    case 'cache_op': // {prefix, ops:[[op, key, arg, ttl]]}
        $r = repo($port, $in['prefix']);
        foreach ($in['ops'] as [$o, $key, $arg, $ttl]) {
            try {
                $res = match ($o) {
                    'add' => $r->add($key, untag($arg), $ttl),
                    'put' => $r->put($key, untag($arg), $ttl),
                    'increment' => $r->increment($key, untag($arg)),
                    'get' => $r->get($key),
                    'forget' => $r->forget($key),
                };
                $out[] = ['error' => $o === 'increment' && $res === false, 'result' => tag($res), 'ttl' => $raw->ttl($in['prefix'].$key)];
            } catch (\Throwable $ex) {
                $out[] = ['error' => true, 'ttl' => $raw->ttl($in['prefix'].$key)];
            }
        }
        break;
    case 'lock': // {prefix, ops:[[op, name, owner, seconds]]}
        $r = repo($port, $in['prefix']);
        foreach ($in['ops'] as [$o, $name, $owner, $secs]) {
            $lock = $o === 'acquire' ? $r->lock($name, $secs, $owner ?: null) : $r->restoreLock($name, $owner);
            $res = $o === 'acquire' ? $lock->get() : $lock->release();
            $out[] = ['ok' => (bool) $res, 'owner' => (string) $raw->get($in['prefix'].$name), 'ttl' => $raw->ttl($in['prefix'].$name)];
        }
        break;
    case 'rate': // {prefix, ops:[[op, key(base64), max|amount, decay]]}
        $rl = new RateLimiter(repo($port, $in['prefix']));
        foreach ($in['ops'] as [$o, $k, $n, $decay]) {
            $k = base64_decode($k);
            $res = match ($o) {
                'hit' => $rl->hit($k, $decay),
                'increment' => $rl->increment($k, $decay, $n),
                'attempts' => (int) $rl->attempts($k),
                'tooMany' => $rl->tooManyAttempts($k, $n),
                'remaining' => $rl->remaining($k, $n),
                'availableIn' => $rl->availableIn($k),
                'clear' => (function () use ($rl, $k) {
                    $rl->clear($k);

                    return null;
                })(),
                'reset' => (bool) $rl->resetAttempts($k),
            };
            $out[] = $res;
        }
        break;
    case 'rate_sig': // [{user}|{domain, ip}]
        $rl = new RateLimiter(repo($port, ''));
        $mw = new \Illuminate\Routing\Middleware\ThrottleRequests($rl);
        $m = new \ReflectionMethod($mw, 'resolveRequestSignature');
        foreach ($in as $c) {
            $req = Request::create('/x', 'GET', [], [], [], ['REMOTE_ADDR' => $c['ip'] ?? '1.1.1.1']);
            if (isset($c['user'])) {
                $req->setUserResolver(fn () => new class($c['user'])
                {
                    public function __construct(private string $id) {}

                    public function getAuthIdentifier()
                    {
                        return $this->id;
                    }
                });
            } else {
                $route = new Route('GET', '/x', $c['domain'] === '' ? [] : ['domain' => $c['domain']]);
                $req->setRouteResolver(fn () => $route);
            }
            $out[] = $m->invoke($mw, $req);
        }
        break;
    case 'queue_pop': // {queue, n}: what a PHP worker sees in jobs a lane pushed
        $q = new RedisQueue(redisManager($port), 'default', null, 90);
        $q->setContainer(Container::getInstance());
        $q->setConnectionName('redis');
        for ($i = 0; $i < $in['n']; $i++) {
            try {
                $job = $q->pop($in['queue']);
                if (! $job) {
                    break;
                }
                $p = $job->payload();
                $cmd = unserialize($p['data']['command']);
                $out[] = ['ok' => true, 'uuid' => $p['uuid'], 'displayName' => $job->resolveName(), 'attempts' => $job->attempts(), 'class' => $cmd::class, 'lane' => $cmd->lane, 'handler' => $cmd->handler,
                    'payload' => tag($cmd->payload), 'args' => tag($cmd->args)];
                $job->delete();
            } catch (\Throwable $ex) {
                $out[] = ['ok' => false, 'error' => $ex::class.': '.$ex->getMessage()];
            }
        }
        break;
    case 'queue_push': // {queue, lane, items:[tagged arrays]}
        $q = new RedisQueue(redisManager($port), 'default', null, 90);
        $q->setContainer(Container::getInstance());
        $q->setConnectionName('redis');
        Container::getInstance()->instance('config', new \Illuminate\Config\Repository([]));
        foreach ($in['items'] as $item) {
            try {
                $job = new \Laneshift\Bridge\RunLaneJob($in['lane'], 'h', untag($item));
                $q->push($job, '', $in['queue']);
                $out[] = ['ok' => true, 'json' => json(untag($item))];
            } catch (\Throwable $ex) {
                $out[] = ['ok' => false, 'error' => $ex->getMessage()];
            }
        }
        break;
    case 'sessions': // {prefix, serialization}: write one session per attribute set
        $key = base64_decode(substr(KEY32, 7));
        $enc = new Encrypter($key, 'AES-256-CBC');
        $r = repo($port, $in['prefix']);
        $login = 'login_web_'.sha1('Illuminate\\Auth\\SessionGuard');
        foreach (sessionAttrs() as $i => $attrs) {
            if ($in['serialization'] === 'json' && json_encode($attrs) === false) {
                continue; // PHP itself cannot write this session
            }
            $store = new Store('laravel_session', new CacheBasedSessionHandler($r, 120), null, $in['serialization']);
            $store->start();
            try {
                foreach ($attrs as $k => $v) {
                    $store->put((string) $k, $v);
                }
                $store->save();
            } catch (\Throwable $ex) {
                continue; // PHP cannot write it, so no lane can ever meet it
            }
            $id = $store->getId();
            // read it back the way the next PHP request would
            $next = new Store('laravel_session', new CacheBasedSessionHandler($r, 120), $id, $in['serialization']);
            $next->start();
            $all = $next->all();
            $token = $next->token();
            $out[] = ['i' => $i, 'id' => $id, 'cookie' => rawurlencode($enc->encrypt(CookieValuePrefix::create('laravel_session', $key).$id, false)),
                'all' => tag($all), 'user' => tag($all[$login] ?? null), 'token' => is_string($token) ? $token : null];
        }
        break;
    default:
        fwrite(STDERR, "unknown op $op\n");
        exit(2);
}
echo json($out);
}
