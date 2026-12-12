<?php

// php test.php — checks Adonis.php against what AdonisJS's own libraries produced (../testdata).

use Laneshift\Adonis\Adonis;
use Laneshift\Adonis\Cache;
use Laneshift\Adonis\Undecodable;

require __DIR__.'/Adonis.php';

$f = json_decode(file_get_contents(__DIR__.'/../testdata/fixtures.json'), true);
$cacheFixtures = json_decode(file_get_contents(__DIR__.'/../testdata/cache-fixtures.json'), true);
$failures = 0;
function check(string $what, bool $ok): void
{
    global $failures;
    if (! $ok) {
        $failures++;
        echo "FAIL $what\n";
    }
}
function undecodable(callable $call): bool
{
    try {
        $call();
    } catch (Undecodable) {
        return true;
    }

    return false;
}

// Stands in for redis.
$redis = new class
{
    public array $data = [];

    public function get(string $key): ?string
    {
        return $this->data[$key] ?? null;
    }

    public function set(string $key, string $value, string $px, int $ms): void
    {
        $this->data[$key] = $value;
    }

    public function del(string $key): void
    {
        unset($this->data[$key]);
    }
};

// Cookie driver, and key rotation.
$app = new Adonis([$f['key'], $f['oldKey']], 'cookie');
foreach (['current', 'old'] as $name) {
    $s = $app->session($f[$name]['idCookie'].'; '.$f[$name]['dataCookie']);
    check("$name cookie session", $s?->userId() === '7' && $s->id === $f['sessionId'] && $s->get('name') === 'Zoë </script>' && $s->get('nested.a') === [1]);
}

// Forgeries are guests; a data cookie we cannot open is an error.
$app = new Adonis([$f['key']], 'cookie');
foreach ([
    'tampered' => substr($f['current']['idCookie'], 0, -4).'AAAA',
    'wrong purpose' => $f['current']['wrongPurposeCookie'],
    'unknown key' => $f['old']['idCookie'],
    'none' => '',
] as $name => $cookie) {
    check("$name id cookie is a guest", $app->sessionId($cookie) === null);
}
check('foreign data cookie', undecodable(fn () => $app->session($f['current']['idCookie'].'; '.$f['old']['dataCookie'])));

// Redis driver, with the connection's keyPrefix.
$redis->data['p:'.$f['sessionId']] = $f['storeValue'];
$app = new Adonis([$f['key']], 'redis', $redis, 'p:');
check('redis session', $app->session($f['current']['idCookie'])?->userId() === '7');
check('redis: nothing stored is a guest', (new Adonis([$f['key']], 'redis', $redis, 'x:'))->session($f['current']['idCookie']) === null);

// Stored values.
$app = new Adonis([$f['key']], 'database');
$s = $app->decode($f['sessionId'], $f['storeValue']);
check('store value', $s?->userId() === '7');
check('expired is a guest', $app->decode($f['sessionId'], $f['expiredStoreValue']) === null);
foreach ([
    'wrong purpose' => $f['wrongPurposeStoreValue'],
    'encrypted while off' => $f['current']['encryptedStoreValue'],
    'garbage' => 'garbage',
] as $name => $value) {
    check("$name store value", undecodable(fn () => $app->decode($f['sessionId'], $value)));
}
check('empty session is not an error', $app->decode('i', '{"message":{},"purpose":"i"}') !== null);

// encrypt: true
$enc = new Adonis([$f['key']], 'database', encrypted: true);
$value = $f['current']['encryptedStoreValue'];
check('encrypted value', $enc->decode($f['sessionId'], $value)?->userId() === '7');
check('encrypted value under another id', undecodable(fn () => $enc->decode('other', $value)));
$parts = explode('.', $value);
$parts[3] = substr($parts[3], 0, 6); // a 4-byte GCM tag, which openssl alone would accept
check('truncated tag', undecodable(fn () => $enc->decode($f['sessionId'], implode('.', $parts))));

// CSRF.
$xsrf = $f['current']['xsrfHeader'];
check('x-csrf-token', $app->verifyCsrf('POST', $s, null, $f['csrfToken']));
check('x-xsrf-token', $app->verifyCsrf('POST', $s, null, null, $xsrf));
check('_csrf field', $app->verifyCsrf('POST', $s, $f['csrfToken']));
check('wrong token', ! $app->verifyCsrf('POST', $s, null, $f['wrongCsrfToken']));
check('no token', ! $app->verifyCsrf('POST', $s));
check('old-key xsrf', ! $app->verifyCsrf('POST', $s, null, null, $f['old']['xsrfHeader']));
check('array field', ! $app->verifyCsrf('POST', $s, [$f['csrfToken']]));
$minted = $s->csrfToken();
check('minted token', $app->verifyCsrf('PUT', $s, null, $minted) && $minted !== $s->csrfToken());
check('guest may only read', ! $app->verifyCsrf('DELETE', null) && $app->verifyCsrf('GET', null));

// Cache: entries written by bentocache.
foreach ($cacheFixtures['entries'] as $key => $raw) {
    $redis->data["p:$key"] = $raw;
}
$cache = new Cache($redis, 'p:');
foreach ($cacheFixtures['expected'] as $key => $value) {
    check("cache $key", $cache->get($key) === $value);
}
$redis->data['p:bentocache:old'] = '{"value":1,"createdAt":1,"logicalExpiration":2,"tags":[]}';
check('cache expired', $cache->get('old') === null);
$cache->put('mine', 'hi', 60);
check('cache put/get', $cache->get('mine') === 'hi');
$cache->forget('mine');
check('cache forget', $cache->get('mine') === null);

// request capability
$out = Adonis::requestHeaders('req-1', '00-'.str_repeat('a', 32).'-00f067aa0ba902b7-00');
check('adopts id and trace', $out['x-laneshift-request-id'] === 'req-1'
    && str_starts_with($out['traceparent'], '00-'.str_repeat('a', 32).'-') && str_ends_with($out['traceparent'], '-00')
    && ! str_contains($out['traceparent'], '00f067aa0ba902b7'));
$out = Adonis::requestHeaders('a b', 'ff-'.str_repeat('a', 32).'-00f067aa0ba902b7-01');
check('mints id and trace', strlen($out['x-laneshift-request-id']) === 36 && ! str_contains($out['traceparent'], str_repeat('a', 32)));

echo $failures ? "$failures failed\n" : "PHP: all passed\n";
exit($failures ? 1 : 0);
