<?php

// A PHP (Laravel) lane's view of a Rails app: its cookies, sessions, CSRF tokens and Rails.cache.
// Formats and limits: ../DESIGN.md. Needs ext-openssl, ext-zlib, ext-mbstring and, for Redis, ext-redis.

namespace Laneshift\Rails;

use Closure;
use Redis;
use RuntimeException;
use stdClass;

final class Rails
{
    private const HEADER = "\x00\x11"; // cache entry signature, format 7.1

    public function __construct(private array $cfg, private ?Redis $redis = null, private ?Closure $now = null)
    {
        foreach (['session', 'signed_cookie'] as $k) {
            if (! base64_decode($cfg[$k]['key'] ?? '', true)) {
                throw new RuntimeException('laneshift: config has no cookie keys');
            }
        }
        // A prefix or serializer (Laravel's own Redis connections have a prefix) would miss Rails' keys.
        if ($redis && ($redis->getOption(Redis::OPT_PREFIX) || $redis->getOption(Redis::OPT_SERIALIZER))) {
            throw new RuntimeException('laneshift: the Redis client must have no key prefix and no serializer');
        }
    }

    /** Reads the "rails" key of the config.json written by `rake laneshift:export`. */
    public static function open(string $path, ?Redis $redis = null): self
    {
        $rails = json_decode((string) file_get_contents($path), true)['rails'] ?? null;
        if (! $rails) {
            throw new RuntimeException("laneshift: $path has no \"rails\" key: run `rake laneshift:export`");
        }

        return new self($rails, $redis);
    }

    // --- session, user, CSRF ------------------------------------------------

    /** The session hash from the raw Cookie header, or null for a guest. Read-only. */
    public function session(string $cookieHeader): ?array
    {
        ['store' => $store, 'cookie' => $name] = $this->cfg['session'];
        if ($store === 'cookie') {
            $raw = $this->decrypt($cookieHeader, $name);
            if ($raw === null) {
                return null;
            }
            if (str_starts_with($raw, "\x04\x08")) {
                throw new RuntimeException('laneshift: Marshal cookie session; set cookies_serializer to :json');
            }
            $data = json_decode($raw, true, 64, JSON_THROW_ON_ERROR);
        } elseif ($store === 'cache') {
            $sid = $this->cookie($cookieHeader, $name);
            if ($sid === null || ! preg_match('/\A[0-9a-f]{32}\z/', $sid)) {
                return null;
            }
            $data = $this->cacheRead('_session_id:2::'.hash('sha256', $sid));
        } else {
            throw new RuntimeException("laneshift: unknown session store $store");
        }

        return is_array($data) ? $data : null;
    }

    /**
     * Rails 8 built-in authentication. The signed `session_id` cookie is only a claim: $userOf looks up the
     * `sessions` row and returns its user_id, or null when the row is gone (signed out).
     */
    public function railsUserId(string $cookieHeader, callable $userOf): mixed
    {
        $id = $this->railsSessionId($cookieHeader);

        return $id === null ? null : $userOf($id);
    }

    public function railsSessionId(string $cookieHeader): ?int
    {
        $v = $this->cookie($cookieHeader, 'session_id');
        if ($v === null || ($i = strrpos($v, '--')) === false) {
            return null;
        }
        $data = substr($v, 0, $i);
        $digest = $this->cfg['signed_cookie']['digest'] === 'sha256' ? 'sha256' : 'sha1';
        if (! hash_equals(hash_hmac($digest, $data, $this->key('signed_cookie')), substr($v, $i + 2))) {
            return null;
        }
        $raw = base64_decode($data, true);
        $id = $raw === false ? null : $this->envelope($raw, 'session_id');

        return $id !== null && preg_match('/\A\d+\z/', $id) ? (int) $id : null;
    }

    /**
     * Devise/Warden. $salt returns the user's current encrypted_password[0, 29], or null when the user is
     * gone: a changed password signs the session out.
     */
    public function deviseUserId(?array $session, string $scope, callable $salt): mixed
    {
        [$key, $stored] = ($session["warden.user.$scope.key"] ?? []) + [null, null];
        $id = is_array($key) && count($key) === 1 ? $key[0] : null;
        if ($id === null || ! is_string($stored) || $stored === '') {
            return null;
        }
        $current = $salt($id);

        return is_string($current) && hash_equals($current, $stored) ? $id : null;
    }

    /**
     * ActionController's verified_request?: GET and HEAD pass; anything else needs a matching Origin and
     * authenticity token. $headers is Symfony's `$request->headers->all()`, $path the escaped request path,
     * $param the authenticity_token from the body.
     */
    public function verifyCsrf(string $method, string $path, array $headers, ?string $param, ?array $session): bool
    {
        $method = strtoupper($method);
        if ($method === 'GET' || $method === 'HEAD') {
            return true;
        }
        $header = fn (string $name): string => (string) (((array) ($headers[$name] ?? []))[0] ?? '');
        if ($session === null || ($this->cfg['csrf']['origin_check'] && ! $this->originOk($header))) {
            return false;
        }
        $real = self::decodeToken($session['_csrf_token'] ?? null);
        if ($real === null || strlen($real) !== 32) {
            return false;
        }
        foreach ([$param, $header('x-csrf-token')] as $encoded) {
            $t = self::decodeToken($encoded);
            if ($t === null) {
                continue;
            }
            if (strlen($t) === 32 && hash_equals($real, $t)) {
                return true;
            }
            if (strlen($t) !== 64) {
                continue;
            }
            $u = substr($t, 0, 32) ^ substr($t, 32);
            $valid = [$real, hash_hmac('sha256', '!real_csrf_token', $real, true)];
            if ($this->cfg['csrf']['per_form']) {
                $trimmed = str_ends_with($path, '/') ? substr($path, 0, -1) : $path;
                $valid[] = hash_hmac('sha256', $trimmed.'#'.strtolower($method), $real, true);
            }
            foreach ($valid as $v) {
                if (hash_equals($v, $u)) {
                    return true;
                }
            }
        }

        return false;
    }

    private static function decodeToken(mixed $s): ?string
    {
        if (! is_string($s) || $s === '' || ! preg_match('~\A[A-Za-z0-9+/_-]+={0,2}\z~', $s)) {
            return null;
        }
        $b = base64_decode(strtr(rtrim($s, '='), '-_', '+/'), true);

        return $b === false ? null : $b;
    }

    /** Origin is absent or equals the base_url Rails would compute behind the proxy. */
    private function originOk(Closure $header): bool
    {
        $origin = $header('origin');
        if ($origin === '') {
            return true;
        }
        $last = fn (string $name) => trim(array_slice(explode(',', $header($name)), -1)[0]);
        $scheme = $last('x-forwarded-proto') ?: 'http';
        $host = $last('x-forwarded-host') ?: $header('host');
        $port = $scheme === 'https' ? ':443' : ':80';
        if (str_ends_with($host, $port)) {
            $host = substr($host, 0, -strlen($port));
        }

        return $origin === "$scheme://$host";
    }

    // --- cookies ------------------------------------------------------------

    private function key(string $section): string
    {
        return base64_decode($this->cfg[$section]['key']);
    }

    private function cookie(string $header, string $name): ?string
    {
        foreach (explode(';', $header) as $pair) {
            [$k, $v] = explode('=', trim($pair), 2) + [1 => ''];
            if ($k === $name) {
                return $v === '' ? null : urldecode($v);
            }
        }

        return null;
    }

    /** {"_rails":{"message","exp","pur"}}, enforcing purpose and expiry. */
    private function envelope(string $data, string $cookie): ?string
    {
        $e = json_decode($data, true)['_rails'] ?? null;
        if (! is_array($e) || ($e['pur'] ?? null) !== "cookie.$cookie" || ! is_string($e['message'] ?? null)) {
            return null;
        }
        if (isset($e['exp'])) {
            $exp = date_create_immutable((string) $e['exp']);
            if (! $exp || (float) $exp->format('U.u') <= $this->time()) {
                return null;
            }
        }
        $msg = base64_decode($e['message'], true);

        return $msg === false ? null : $msg;
    }

    private function decrypt(string $header, string $name): ?string
    {
        $parts = explode('--', $this->cookie($header, $name) ?? '');
        if (count($parts) !== 3) {
            return null;
        }
        [$data, $iv, $tag] = array_map(fn ($p) => (string) base64_decode($p, true), $parts);
        if (strlen($iv) !== 12 || strlen($tag) !== 16) { // PHP accepts a truncated GCM tag
            return null;
        }
        $plain = openssl_decrypt($data, 'aes-256-gcm', $this->key('session'), OPENSSL_RAW_DATA, $iv, $tag);

        return $plain === false ? null : $this->envelope($plain, $name);
    }

    // --- Rails.cache ----------------------------------------------------------

    /** Rails.cache.read. A miss (or expired entry) is null. */
    public function cacheRead(string $key): mixed
    {
        $raw = $this->redis()->get($this->cacheKey($key));

        return $raw === false ? null : $this->decodeEntry($raw);
    }

    /** Rails.cache.write; $ttl in seconds, null never expires. */
    public function cacheWrite(string $key, mixed $value, ?int $ttl = null): void
    {
        $ok = $ttl > 0
            ? $this->redis()->setex($this->cacheKey($key), $ttl, $this->encodeEntry($value, $ttl))
            : $this->redis()->set($this->cacheKey($key), $this->encodeEntry($value, null));
        if (! $ok) {
            throw new RuntimeException('laneshift: cache write failed: '.$this->redis()->getLastError());
        }
    }

    public function cacheDelete(string $key): void
    {
        $this->redis()->del($this->cacheKey($key));
    }

    /** Rails.cache.increment; $ttl applies only when the key has no expiry yet (Redis 7+). */
    public function cacheIncrement(string $key, int $by = 1, ?int $ttl = null): int
    {
        $n = $this->redis()->incrBy($this->cacheKey($key), $by);
        if ($n === false) {
            throw new RuntimeException('laneshift: increment failed: '.$this->redis()->getLastError());
        }
        if ($ttl > 0) {
            $this->redis()->rawCommand('EXPIRE', $this->cacheKey($key), (string) $ttl, 'NX');
        }

        return $n;
    }

    private function redis(): Redis
    {
        if ($this->redis) {
            return $this->redis;
        }
        $url = parse_url($this->cfg['cache']['redis'] ?? '');
        if (! isset($url['host'])) {
            throw new RuntimeException('laneshift: the Rails app has no redis cache_store');
        }
        $r = new Redis;
        $r->connect(($url['scheme'] === 'rediss' ? 'tls://' : '').$url['host'], $url['port'] ?? 6379);
        if (isset($url['pass'])) {
            $r->auth(isset($url['user']) && $url['user'] !== ''
                ? [rawurldecode($url['user']), rawurldecode($url['pass'])]
                : rawurldecode($url['pass']));
        }
        if ($db = (int) trim($url['path'] ?? '', '/')) {
            $r->select($db);
        }

        return $this->redis = $r;
    }

    private function cacheKey(string $key): string
    {
        $ns = $this->cfg['cache']['namespace'] ?? '';

        return $ns === '' ? $key : "$ns:$key";
    }

    private function time(): float
    {
        return $this->now ? ($this->now)() : microtime(true);
    }

    /** @internal public for the vector tests */
    public function decodeEntry(string $raw): mixed
    {
        if (! str_starts_with($raw, self::HEADER)) {
            // increment/decrement counters and raw: true writes have no header
            if (preg_match('/\A-?\d+\z/', $raw) && is_int($raw + 0)) {
                return $raw + 0;
            }
            if ($raw !== '' && ($raw[0] === "\x00" || $raw[0] === "\x01")) {
                throw new RuntimeException('laneshift: cache format 7.0 entry; set cache_format_version to 7.1');
            }

            return $raw;
        }
        if (strlen($raw) < 15) {
            throw new RuntimeException('laneshift: truncated cache entry');
        }
        $type = ord($raw[2]);
        $expires = unpack('e', $raw, 3)[1];
        if ($expires >= 0 && $expires <= $this->time()) {
            return null;
        }
        $version = unpack('V', $raw, 11)[1];
        $start = 15 + ($version < 0x80000000 ? $version : 0);
        if ($start > strlen($raw)) {
            throw new RuntimeException('laneshift: truncated cache entry');
        }
        $payload = substr($raw, $start);
        if ($type & 0x80) {
            $payload = @gzuncompress($payload);
            if ($payload === false) {
                throw new RuntimeException('laneshift: bad compressed cache entry');
            }
        }

        return match ($type & 0x7F) {
            1 => Marshal::load($payload),
            2, 3, 4 => $payload,
            default => throw new RuntimeException("laneshift: unknown cache entry type $type"),
        };
    }

    /** @internal */
    public function encodeEntry(mixed $value, ?int $ttl): string
    {
        [$type, $payload] = is_string($value)
            ? [mb_check_encoding($value, 'UTF-8') ? 2 : 3, $value]
            : [1, Marshal::dump($value)];

        return self::HEADER.chr($type).pack('e', $ttl > 0 ? $this->time() + $ttl : -1.0).pack('V', 0xFFFFFFFF).$payload;
    }
}

/**
 * The subset of Ruby's Marshal 4.8 that plain session and cache data uses; anything carrying a Ruby class
 * is rejected. Arrays and Hashes are PHP arrays; dump() writes a list as an Array and anything else
 * (or a stdClass) as a Hash with String keys.
 */
final class Marshal
{
    private int $i = 2;

    private int $depth = 0;

    private array $symbols = [];

    private array $objects = [];

    private stdClass $pending;

    private bool $wroteE = false;

    private function __construct(private string $b)
    {
        $this->pending = new stdClass;
    }

    public static function load(string $b): mixed
    {
        if (! str_starts_with($b, "\x04\x08")) {
            self::bad();
        }

        return (new self($b))->value();
    }

    private static function bad(string $why = 'bad Marshal data'): never
    {
        throw new RuntimeException("laneshift: $why");
    }

    private function take(int $n): string
    {
        if ($n < 0 || $n > strlen($this->b) - $this->i) {
            self::bad();
        }
        $s = substr($this->b, $this->i, $n);
        $this->i += $n;

        return $s;
    }

    private function byte(): int
    {
        return ord($this->take(1));
    }

    private function long(): int
    {
        $c = $this->byte();
        $c = $c > 127 ? $c - 256 : $c;
        if ($c === 0) {
            return 0;
        }
        if ($c > 4) {
            return $c - 5;
        }
        if ($c < -4) {
            return $c + 5;
        }
        $x = 0;
        for ($i = 0; $i < abs($c); $i++) {
            $x |= $this->byte() << (8 * $i);
        }

        return $c > 0 ? $x : $x - (1 << (8 * -$c));
    }

    /** A collection size, bounded by the bytes left. */
    private function count(): int
    {
        $n = $this->long();
        if ($n < 0 || $n > strlen($this->b) - $this->i) {
            self::bad();
        }

        return $n;
    }

    private function value(): mixed
    {
        if (++$this->depth > 64) {
            self::bad();
        }
        $v = $this->read();
        $this->depth--;

        return $v;
    }

    private function read(): mixed
    {
        $t = $this->take(1);
        if ($t === '0' || $t === 'T' || $t === 'F') {
            return $t === '0' ? null : $t === 'T';
        }
        if ($t === 'i') {
            return $this->long();
        }
        if ($t === ':') {
            return $this->symbols[] = $this->take($this->long());
        }
        if ($t === ';') {
            return $this->symbols[$this->long()] ?? self::bad();
        }
        if ($t === '@') {
            $i = $this->long();
            if (! array_key_exists($i, $this->objects) || $this->objects[$i] === $this->pending) {
                self::bad();
            }

            return $this->objects[$i];
        }
        if ($t === 'I') { // value with instance variables: only string/symbol encodings
            $v = $this->value();
            for ($n = $this->count(); $n > 0; $n--) {
                $name = $this->value();
                $this->value();
                if ($name !== 'E' && $name !== 'encoding') {
                    self::bad('unsupported Marshal instance variable');
                }
            }

            return $v;
        }
        if (! in_array($t, ['"', 'f', 'l', '[', '{'], true)) {
            self::bad("unsupported Marshal type '$t' (a custom Ruby class?)");
        }
        // reserve this object's back-reference index before its children take theirs
        $slot = count($this->objects);
        $this->objects[] = $this->pending;

        return $this->objects[$slot] = match ($t) {
            '"' => $this->take($this->long()),
            'f' => $this->float(),
            'l' => $this->bignum(),
            '[' => $this->list(),
            '{' => $this->hash(),
        };
    }

    private function float(): float
    {
        $s = $this->take($this->long());

        return match (true) {
            $s === 'inf' => INF,
            $s === '-inf' => -INF,
            $s === 'nan' => NAN,
            is_numeric($s) => (float) $s,
            default => self::bad(),
        };
    }

    private function bignum(): int
    {
        $sign = $this->take(1);
        $le = rtrim($this->take($this->long() * 2), "\0");
        $u = strlen($le) <= 8 ? unpack('P', str_pad($le, 8, "\0"))[1] : null;
        if ($u !== null && $u >= 0) {
            return $sign === '-' ? -$u : $u;
        }
        if ($u === PHP_INT_MIN && $sign === '-') {
            return PHP_INT_MIN;
        }
        self::bad('integer beyond 64 bits');
    }

    private function list(): array
    {
        $a = [];
        for ($n = $this->count(); $n > 0; $n--) {
            $a[] = $this->value();
        }

        return $a;
    }

    private function hash(): array
    {
        $a = [];
        for ($n = $this->count(); $n > 0; $n--) {
            $k = $this->value();
            if (! is_string($k) && ! is_int($k)) {
                self::bad('unsupported hash key');
            }
            $a[$k] = $this->value();
        }

        return $a;
    }

    public static function dump(mixed $v): string
    {
        return "\x04\x08".(new self(''))->write($v);
    }

    private function write(mixed $v): string
    {
        if (++$this->depth > 64) {
            self::bad('value nested too deeply');
        }
        $out = match (true) {
            $v === null => '0',
            is_bool($v) => $v ? 'T' : 'F',
            is_int($v) => self::writeInt($v),
            is_float($v) => 'f'.self::raw(is_nan($v) ? 'nan' : (is_infinite($v) ? ($v > 0 ? 'inf' : '-inf') : sprintf('%.17g', $v))),
            is_string($v) => $this->writeString($v),
            is_array($v) && array_is_list($v) => '['.self::packLong(count($v)).implode(array_map($this->write(...), $v)),
            is_array($v), $v instanceof stdClass => $this->writeHash((array) $v),
            default => self::bad('cannot Marshal '.get_debug_type($v)),
        };
        $this->depth--;

        return $out;
    }

    private function writeHash(array $v): string
    {
        $out = '{'.self::packLong(count($v));
        foreach ($v as $k => $item) {
            $out .= $this->write((string) $k).$this->write($item);
        }

        return $out;
    }

    private function writeString(string $v): string
    {
        if (! mb_check_encoding($v, 'UTF-8')) {
            return '"'.self::raw($v);
        }
        $e = $this->wroteE ? ";\0" : ':'.self::raw('E');
        $this->wroteE = true;

        return 'I"'.self::raw($v).self::packLong(1).$e.'T';
    }

    private static function raw(string $s): string
    {
        return self::packLong(strlen($s)).$s;
    }

    private static function packLong(int $x): string
    {
        if ($x === 0) {
            return "\0";
        }
        if ($x > 0 && $x < 123) {
            return chr($x + 5);
        }
        if ($x < 0 && $x > -124) {
            return chr(($x - 5) & 0xFF);
        }
        $buf = '';
        for ($i = 1; $i <= 4; $i++) {
            $buf .= chr($x & 0xFF);
            $x >>= 8;
            if ($x === 0) {
                return chr($i).$buf;
            }
            if ($x === -1) {
                return chr(256 - $i).$buf;
            }
        }
        self::bad('length out of range');
    }

    private static function writeInt(int $x): string
    {
        if ($x >= -(1 << 30) && $x < (1 << 30)) { // Ruby's Marshal fixnum range
            return 'i'.self::packLong($x);
        }
        $le = rtrim(pack('P', $x < 0 && $x !== PHP_INT_MIN ? -$x : $x), "\0");
        $le .= strlen($le) % 2 ? "\0" : '';

        return 'l'.($x < 0 ? '-' : '+').self::packLong(strlen($le) / 2).$le;
    }
}
