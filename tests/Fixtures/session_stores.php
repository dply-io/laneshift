<?php
// Real Laravel session stores, shared by the Rust and Go cross-language fixtures (each brings its own vendor).

use Illuminate\Cookie\CookieJar;
use Illuminate\Cookie\CookieValuePrefix;
use Illuminate\Encryption\Encrypter;
use Illuminate\Filesystem\Filesystem;
use Illuminate\Session\CookieSessionHandler;
use Illuminate\Session\EncryptedStore;
use Illuminate\Session\FileSessionHandler;
use Illuminate\Session\Store;
use Symfony\Component\HttpFoundation\Cookie;
use Symfony\Component\HttpFoundation\Request;

function ss_encrypter(array $a): Encrypter
{
    $k = str_starts_with($a['key'], 'base64:') ? base64_decode(substr($a['key'], 7)) : $a['key'];

    return new Encrypter($k, $a['cipher'] ?? 'AES-256-CBC');
}

/** A cookie as the browser gets it from EncryptCookies. */
function ss_cookie(Encrypter $enc, string $name, string $value): string
{
    return rawurlencode($enc->encrypt(CookieValuePrefix::create($name, $enc->getKey()).$value, false));
}

/** @param ?SessionHandlerInterface $redis the handler when driver is redis */
function ss_store(array $a, $handler): Store
{
    $serialization = $a['serialization'] ?? 'php';

    return empty($a['encrypt'])
        ? new Store($a['name'], $handler, $a['id'] ?? null, $serialization)
        : new EncryptedStore($a['name'], $handler, ss_encrypter($a), $a['id'] ?? null, $serialization);
}

function ss_handler(array $a, CookieJar $jar, $redis)
{
    return match ($a['driver']) {
        'file' => new FileSessionHandler(new Filesystem, $a['dir'], 120),
        'cookie' => new CookieSessionHandler($jar, 120),
        default => $redis,
    };
}

/** What a PHP request leaves behind: the session saved through the real handler, and the browser's cookies. */
function ss_write(array $a, $redis = null): array
{
    $jar = new CookieJar;
    $store = ss_store($a, $handler = ss_handler($a, $jar, $redis));
    if ($handler instanceof CookieSessionHandler) {
        $handler->setRequest(new Request);
    }
    $store->start();
    $store->put('_token', $a['token']);
    if (! empty($a['user'])) {
        $store->put('login_web_'.sha1('Illuminate\Auth\SessionGuard'), $a['user']);
    }
    if (! empty($a['flashed'])) { // as redirect()->with() leaves it for the next request
        $store->flash('status', 'saved');
    }
    $store->save();
    $enc = ss_encrypter($a);
    $cookies = [$a['name'] => ss_cookie($enc, $a['name'], $store->getId())];
    foreach ($jar->getQueuedCookies() as $c) {
        $cookies[$c->getName()] = ss_cookie($enc, $c->getName(), $c->getValue());
    }

    return ['session_id' => $store->getId(), 'cookies' => $cookies];
}

/** The next PHP request: start the session from what a lane left (the file, redis, or its Set-Cookie). */
function ss_read(array $a, $redis = null): array
{
    $jar = new CookieJar;
    $handler = ss_handler($a, $jar, $redis);
    $attributes = null;
    if ($handler instanceof CookieSessionHandler) {
        $c = Cookie::fromString($a['set_cookie'], true);
        $enc = ss_encrypter($a);
        $value = CookieValuePrefix::validate($c->getName(), $enc->decrypt($c->getValue(), false), $enc->getAllKeys());
        $handler->setRequest(new Request(cookies: [$c->getName() => $value]));
        $attributes = ['name' => $c->getName(), 'path' => $c->getPath(), 'domain' => $c->getDomain(), 'secure' => $c->isSecure(),
            'http_only' => $c->isHttpOnly(), 'same_site' => $c->getSameSite(), 'max_age' => $c->getMaxAge()];
    }
    $store = ss_store($a, $handler);
    $store->start();

    return [
        'token' => $store->token(), 'user' => $store->get('login_web_'.sha1('Illuminate\Auth\SessionGuard')),
        'status' => $store->get('status'), 'flash' => $store->get('inertia.flash_data'), 'old' => $store->get('_old_input'),
        'errors' => $store->get('errors')?->getBag('default')->messages(), 'cookie' => $attributes, 'previous' => $store->previousUrl(),
    ];
}
