<?php
// php test.php   -- decodes ../test/vectors.json: bytes produced by Rails itself (../test/vectors.rb).
// php test.php emit   -- encodes ../test/writes.json as cache entries, for ../test/writes.rb.
require __DIR__.'/Rails.php';

use Laneshift\Rails\Marshal;
use Laneshift\Rails\Rails;

function lane(array $v, ?Closure $now = null, string $cookie = '_app_session'): Rails
{
    return new Rails([
        'session' => ['store' => 'cookie', 'cookie' => $cookie, 'key' => $v['key']],
        'signed_cookie' => ['key' => $v['signed_key'], 'digest' => strtolower($v['signed_digest'])],
        'csrf' => ['per_form' => true, 'origin_check' => true],
    ], now: $now);
}

$all = json_decode(file_get_contents(__DIR__.'/../test/vectors.json'), true);
$v = $all['cookie'];

if (($argv[1] ?? '') === 'emit') {
    // decoded as objects, so that {} stays a Hash
    foreach (json_decode(file_get_contents(__DIR__.'/../test/writes.json')) as $value) {
        echo 'ENTRY '.base64_encode(lane($v)->encodeEntry($value, 3600))."\n";
    }
    exit;
}

$failed = 0;
function check(string $what, bool $ok): void
{
    global $failed;
    if (! $ok) {
        $failed++;
        echo "FAIL $what\n";
    }
}
function throws(Closure $f): bool
{
    try {
        $f();

        return false;
    } catch (RuntimeException) {
        return true;
    }
}

$rails = lane($v);
$cookie = $v['login']['cookie'];
$session = $rails->session($cookie);
check('greeting', $session['greeting'] === 'héllo/wörld');
check('warden', $rails->deviseUserId($session, 'user', fn () => $v['login']['salt']) === 1);
check('password changed', $rails->deviseUserId($session, 'user', fn () => '$2a$12$somethingelse') === null);
check('user gone', $rails->deviseUserId($session, 'user', fn () => null) === null);
check('rails session id', $rails->railsSessionId($cookie) === 42);
check('rails user', $rails->railsUserId($cookie, fn ($sid) => $sid === 42 ? 7 : null) === 7);
check('tampered session', $rails->session(str_replace('_app_session=', '_app_session=AAAA', $cookie)) === null);
check('wrong purpose', lane($v, cookie: '_other')->session(str_replace('_app_session=', '_other=', $cookie)) === null);
check('tampered signature', $rails->railsSessionId(preg_replace('/(session_id=[^;]*)([0-9a-f])(;|$)/', '${1}x${3}', $cookie)) === null);
check('expired signed cookie', lane($v, fn () => time() + 25 * 366 * 86400)->railsSessionId($cookie) === null);
check('no cookie', $rails->session('') === null && $rails->railsSessionId('') === null);

$post = function (string $path, ?string $header, ?string $param, ?string $origin, string $method = 'POST') use ($rails, $session): bool {
    $headers = ['host' => ['app.test']];
    $header !== null && $headers['x-csrf-token'] = [$header];
    $origin !== null && $headers['origin'] = [$origin];

    return $rails->verifyCsrf($method, $path, $headers, $param, $session);
};
['global' => $global, 'per_form' => $perForm] = $v['login'];
foreach ([
    'global header' => [true, '/submit', $global, null, null],
    'global param' => [true, '/anything', null, $global, null],
    'per-form' => [true, '/submit', null, $perForm, 'http://app.test'],
    'per-form, wrong path' => [false, '/other', null, $perForm, null],
    'raw session token' => [true, '/x', $session['_csrf_token'], null, null],
    'missing' => [false, '/submit', null, null, null],
    'other session' => [false, '/submit', $v['guest']['global'], null, null],
    'garbage' => [false, '/submit', '!!!', null, null],
    'cross origin' => [false, '/submit', $global, null, 'http://evil.test'],
    'null origin' => [false, '/submit', $global, null, 'null'],
] as $name => [$want, $path, $h, $p, $o]) {
    check("csrf $name", $post($path, $h, $p, $o) === $want);
}
check('csrf per-form, wrong method', ! $post('/submit', null, $perForm, null, 'DELETE'));
check('csrf no session', ! $rails->verifyCsrf('POST', '/submit', [], $global, null));
check('csrf GET', $rails->verifyCsrf('GET', '/submit', [], null, null));

$c = $all['cache'];
$data = lane($c)->decodeEntry(base64_decode($c['login']['redis_value']));
check('redis session', $data['greeting'] === 'héllo/wörld' && lane($c)->deviseUserId($data, 'user', fn () => $c['login']['salt']) === 1);
check('redis session per-form token', lane($c)->verifyCsrf('POST', '/submit', [], $c['login']['per_form'], $data));

foreach ($v['cache'] as $name => ['raw' => $raw, 'json' => $want]) {
    $got = $rails->decodeEntry(base64_decode($raw));
    $name === 'binary' && $got = base64_encode($got);
    check("cache $name", json_encode($got) === json_encode($want));
}
check('expired entry', $v['expired_entry'] !== '' && $rails->decodeEntry(base64_decode($v['expired_entry'])) === null);

$in = ['a' => [0, 122, 123, -123, -124, 70000, (1 << 30) - 1, 1 << 30, PHP_INT_MIN, PHP_INT_MAX, 2.5, true, false, null, 'é', "\xff"]];
check('marshal round trip', Marshal::load(Marshal::dump($in)) === $in);
foreach (['', "\x04\x08", "\x04\x08[\x7f", "\x04\x08o:\x06X\x00", "\x04\x08[\x06@\x00"] as $bad) {
    check('garbage '.bin2hex($bad), throws(fn () => Marshal::load($bad)));
}
check('custom class refused', throws(fn () => Marshal::dump(new ArrayObject)));

echo $failed ? "$failed FAILED\n" : "ok\n";
exit($failed ? 1 : 0);
