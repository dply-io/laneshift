<?php

/**
 * Read AdonisJS sessions, auth and CSRF from a PHP lane, and share its cache.
 * The formats are described in ../DESIGN.md. No Composer dependencies (ext-openssl).
 */

namespace Laneshift\Adonis;

/** The cookie is genuine but what is stored for it cannot be read. A server error, never a guest. */
class Undecodable extends \RuntimeException {}

final class Session
{
    public function __construct(
        public readonly string $id,
        public readonly array $data,
        private readonly string $guard = 'web',
    ) {}

    /** Reads a dotted path, like session.get('a.b'). */
    public function get(string $path): mixed
    {
        $value = $this->data;
        foreach (explode('.', $path) as $part) {
            if (! is_array($value) || ! array_key_exists($part, $value)) {
                return null;
            }
            $value = $value[$part];
        }

        return $value;
    }

    /** The logged-in user of the guard. */
    public function userId(): ?string
    {
        $id = $this->data['auth_'.$this->guard] ?? null;

        return (is_int($id) && $id !== 0) || (is_string($id) && $id !== '') ? (string) $id : null;
    }

    /** A token Shield accepts, for forms in pages the lane renders. '' without a csrf-secret. */
    public function csrfToken(): string
    {
        $secret = $this->data['csrf-secret'] ?? null;

        return is_string($secret) && $secret !== '' ? Adonis::token(bin2hex(random_bytes(4)), $secret) : '';
    }
}

final class Adonis
{
    /**
     * @param  string[]  $appKeys  APP_KEY first, then any older keys
     * @param  string  $driver  SESSION_DRIVER: cookie, redis or database
     * @param  ?object  $redis  driver redis: anything with get($key), e.g. Redis::connection() or a Predis client
     * @param  string  $keyPrefix  the Adonis redis connection's keyPrefix (the client must not add another)
     * @param  bool  $encrypted  stores.redis/database({ encrypt: true })
     */
    public function __construct(
        private readonly array $appKeys,
        private readonly string $driver,
        private readonly ?object $redis = null,
        private readonly string $keyPrefix = '',
        private readonly bool $encrypted = false,
        private readonly string $cookieName = 'adonis-session',
        private readonly string $encryptorId = 'gcm',
        private readonly string $guard = 'web',
    ) {
        if ($appKeys === [] || array_filter($appKeys, fn ($k) => strlen((string) $k) < 16) !== []) {
            throw new \InvalidArgumentException('APP_KEY is missing or shorter than 16 characters');
        }
        if (! in_array($driver, ['cookie', 'redis', 'database'], true)) {
            throw new \InvalidArgumentException("unsupported session driver \"$driver\"");
        }
        if ($driver === 'redis' && $redis === null) {
            throw new \InvalidArgumentException('driver redis needs a redis client');
        }
    }

    /** The verified id from the signed session cookie, or null for a guest. Takes the Cookie header. */
    public function sessionId(?string $cookieHeader): ?string
    {
        $raw = self::cookie($cookieHeader, $this->cookieName);
        if (! str_starts_with($raw, 's:') || substr_count($raw, '.') !== 1) {
            return null;
        }
        [$encoded, $mac] = explode('.', substr($raw, 2));
        foreach ($this->appKeys as $key) {
            if (! hash_equals(self::b64(hash_hmac('sha256', $encoded, hash('sha256', $key, true), true)), $mac)) {
                continue;
            }
            $body = self::unb64($encoded);
            try {
                $id = $body === null ? null : $this->open($body, $this->cookieName)?->message;
            } catch (Undecodable) {
                return null;
            }

            return is_string($id) && $id !== '' ? $id : null;
        }

        return null;
    }

    /**
     * The request's session with the cookie or redis driver, null for a guest. With the database
     * driver, select `data` yourself (WHERE id = sessionId() AND not expired) and call decode().
     */
    public function session(?string $cookieHeader): ?Session
    {
        if ($this->driver === 'database') {
            throw new \LogicException('use sessionId() and decode() with the database driver');
        }
        $id = $this->sessionId($cookieHeader);
        if ($id === null) {
            return null;
        }
        if ($this->driver === 'redis') {
            $contents = $this->redis->get($this->keyPrefix.$id);

            return is_string($contents) ? $this->decode($id, $contents) : null;
        }
        $stored = self::cookie($cookieHeader, $id);
        if ($stored === '') {
            return null;
        }
        $plain = str_starts_with($stored, 'e:') ? $this->decrypt(substr($stored, 2), $id) : null;
        if ($plain === null) {
            throw new Undecodable('session data cookie cannot be decrypted');
        }

        // The encrypted envelope carries no purpose: the name is bound as AAD.
        return $this->sessionFrom($id, $plain, '');
    }

    /** A stored value (redis string or sessions.data) as a Session; null when it has expired. */
    public function decode(string $id, string $contents): ?Session
    {
        if (! $this->encrypted) {
            return $this->sessionFrom($id, $contents, $id);
        }
        $plain = $this->decrypt($contents, $id);

        return $plain === null
            ? throw new Undecodable('stored session cannot be decrypted')
            : $this->sessionFrom($id, $plain, '');
    }

    /**
     * Shield's check: true for safe methods, otherwise a token made from the session's csrf-secret,
     * from the first of the `_csrf` input, x-csrf-token and x-xsrf-token.
     */
    public function verifyCsrf(string $method, ?Session $session, mixed $field = null, ?string $csrfHeader = null, ?string $xsrfHeader = null): bool
    {
        if (in_array(strtoupper($method), ['GET', 'HEAD', 'OPTIONS'], true)) {
            return true;
        }
        $secret = $session?->data['csrf-secret'] ?? null;
        if (! is_string($secret) || $secret === '') {
            return false;
        }
        $token = is_string($field) && $field !== '' ? $field : (string) $csrfHeader;
        if ($token === '' && $xsrfHeader !== null) {
            $value = rawurldecode($xsrfHeader);
            $plain = str_starts_with($value, 'e:') ? $this->decrypt(substr($value, 2), 'XSRF-TOKEN') : null;
            try {
                $token = $plain === null ? null : $this->open($plain, '')?->message;
            } catch (Undecodable) {
                return false;
            }
        }

        return is_string($token) && str_contains($token, '-')
            && hash_equals(self::token(explode('-', $token, 2)[0], $secret), $token);
    }

    /** @internal */
    public static function token(string $salt, string $secret): string
    {
        return $salt.'-'.self::b64(sha1($salt.'-'.$secret, true));
    }

    /**
     * The `request` capability (ARCHITECTURE.md §13): adopt or mint the request id and continue the
     * trace with this lane's own span. Set the result on the response.
     *
     * @return array{x-laneshift-request-id: string, traceparent: string}
     */
    public static function requestHeaders(?string $requestId, ?string $traceparent): array
    {
        if (! preg_match('/\A[A-Za-z0-9._:-]{1,128}\z/', (string) $requestId)) {
            $b = random_bytes(16);
            $b[6] = chr(ord($b[6]) & 0x0F | 0x40); // UUID v4
            $b[8] = chr(ord($b[8]) & 0x3F | 0x80);
            $requestId = vsprintf('%s%s-%s-%s-%s-%s%s%s', str_split(bin2hex($b), 4));
        }
        [$trace, $flags] = [bin2hex(random_bytes(16)), '01'];
        if (preg_match('/\A([0-9a-f]{2})-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})(-.*)?\z/', (string) $traceparent, $m)
            && $m[1] !== 'ff' && ($m[1] !== '00' || ($m[5] ?? '') === '') && trim($m[2], '0') !== '' && trim($m[3], '0') !== '') {
            [$trace, $flags] = [$m[2], $m[4]];
        }

        return [
            'x-laneshift-request-id' => $requestId,
            'traceparent' => "00-$trace-".bin2hex(random_bytes(8))."-$flags",
        ];
    }

    private function sessionFrom(string $id, string $envelope, string $purpose): ?Session
    {
        $opened = $this->open($envelope, $purpose);
        if ($opened === null) {
            return null;
        }
        if (! $opened->message instanceof \stdClass) {
            throw new Undecodable('stored session is not an object');
        }

        return new Session($id, json_decode($envelope, true, 512, JSON_BIGINT_AS_STRING)['message'], $this->guard);
    }

    /** Unwraps a MessageBuilder envelope, checking purpose and expiry. Null when expired. */
    private function open(string $envelope, string $purpose): ?\stdClass
    {
        $e = json_decode($envelope, false, 512, JSON_BIGINT_AS_STRING);
        if (! $e instanceof \stdClass || ($e->purpose ?? '') !== $purpose || ! property_exists($e, 'message')) {
            throw new Undecodable('not an AdonisJS message, or for another purpose');
        }
        if (isset($e->expiryDate)) {
            $expires = is_string($e->expiryDate) ? strtotime($e->expiryDate) : false;
            if ($expires === false) {
                throw new Undecodable('bad expiry date');
            }
            if ($expires < time()) {
                return null;
            }
        }

        return $e;
    }

    /** Opens `<id>.[v1:]<ciphertext>.<iv>.<tag>` with any of the keys. */
    private function decrypt(string $value, string $purpose): ?string
    {
        $p = explode('.', $value);
        if (count($p) !== 4 || $p[0] !== $this->encryptorId) {
            return null;
        }
        $current = str_starts_with($p[1], 'v1:');
        [$ct, $iv, $tag] = [self::unb64($current ? substr($p[1], 3) : $p[1]), self::unb64($p[2]), self::unb64($p[3])];
        // openssl_decrypt accepts a truncated GCM tag, so the lengths are checked here.
        if ($ct === null || strlen((string) $iv) !== 12 || strlen((string) $tag) !== 16) {
            return null;
        }
        foreach ($this->appKeys as $appKey) {
            $key = hash('sha256', $appKey, true);
            if ($current) {
                $key = hash_hkdf('sha256', $key, 32, 'aes-256-gcm:v1:'.$this->encryptorId);
            }
            $plain = openssl_decrypt($ct, 'aes-256-gcm', $key, OPENSSL_RAW_DATA, $iv, $tag, $purpose);
            if ($plain !== false) {
                return $plain;
            }
        }

        return null;
    }

    /** The first cookie of that name in the Cookie header, percent-decoded. */
    private static function cookie(?string $header, string $name): string
    {
        foreach (explode(';', (string) $header) as $pair) {
            [$key, $value] = explode('=', trim($pair), 2) + [1 => ''];
            if ($key === $name) {
                return rawurldecode($value);
            }
        }

        return '';
    }

    private static function b64(string $bytes): string
    {
        return rtrim(strtr(base64_encode($bytes), '+/', '-_'), '=');
    }

    private static function unb64(string $text): ?string
    {
        $bytes = preg_match('/\A[A-Za-z0-9_-]*\z/', $text) ? base64_decode(strtr($text, '-_', '+/'), true) : false;

        return $bytes === false ? null : $bytes;
    }
}

/** Reads and writes the entries of a redis-only @adonisjs/cache store. */
final class Cache
{
    private readonly string $prefix;

    /** @param  object  $redis  Redis::connection() or a Predis client, adding no prefix of its own */
    public function __construct(private readonly object $redis, string $keyPrefix)
    {
        $this->prefix = $keyPrefix.'bentocache:';
    }

    /** Null on a miss; expired and tag-invalidated entries are misses. */
    public function get(string $key): mixed
    {
        $entry = $this->entry($key);
        if ($entry === null || self::now() >= $entry['logicalExpiration']) {
            return null;
        }
        foreach ($entry['tags'] ?? [] as $tag) {
            $invalidatedAt = $this->entry("___bc:t:$tag")['value'] ?? null;
            if ($invalidatedAt !== null && $entry['createdAt'] <= $invalidatedAt) {
                return null;
            }
        }

        return $entry['value'];
    }

    /** Writes an entry AdonisJS reads with cache.get. */
    public function put(string $key, mixed $value, int $ttlSeconds): void
    {
        if ($ttlSeconds < 1) {
            throw new \InvalidArgumentException('cache ttl must be at least 1 second');
        }
        $now = self::now();
        $body = json_encode(
            ['value' => $value, 'createdAt' => $now, 'logicalExpiration' => $now + $ttlSeconds * 1000, 'tags' => []],
            JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PRESERVE_ZERO_FRACTION,
        );
        $this->redis->psetex($this->prefix.$key, $ttlSeconds * 1000, $body); // same call in phpredis, Predis and Laravel
    }

    public function forget(string $key): void
    {
        $this->redis->del($this->prefix.$key);
    }

    private function entry(string $key): ?array
    {
        $raw = $this->redis->get($this->prefix.$key);

        return is_string($raw) ? json_decode($raw, true, 512, JSON_THROW_ON_ERROR) : null;
    }

    private static function now(): int
    {
        return (int) (microtime(true) * 1000);
    }
}
