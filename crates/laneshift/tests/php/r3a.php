<?php
// Round 3 (features 24-27): real Illuminate signed URLs, Hash, Crypt, Validator and resources/paginators.
// usage: php r3a.php <cmd> '<json args>' -> one JSON document
require __DIR__.'/vendor/autoload.php';

use Illuminate\Container\Container;
use Illuminate\Database\Capsule\Manager as DB;
use Illuminate\Encryption\Encrypter;
use Illuminate\Filesystem\Filesystem;
use Illuminate\Hashing\HashManager;
use Illuminate\Http\Request;
use Illuminate\Http\Resources\Json\JsonResource;
use Illuminate\Pagination\{Cursor, CursorPaginator, LengthAwarePaginator, Paginator};
use Illuminate\Routing\{Route, RouteCollection, UrlGenerator};
use Illuminate\Translation\{FileLoader, Translator};
use Illuminate\Validation\{DatabasePresenceVerifier, Factory};
use Carbon\Carbon;

[$cmd, $a] = [$argv[1], json_decode($argv[2] ?? '{}', true)];
function out($v) { echo json_encode($v, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PRESERVE_ZERO_FRACTION); }
$lang = __DIR__.'/vendor/laravel/framework/src/Illuminate/Translation/lang';
$translator = new Translator(new FileLoader(new Filesystem, $lang), 'en');
$c = new Container; Container::setInstance($c);
$c->instance('translator', $translator);
$c->bind(Illuminate\Contracts\Routing\ResponseFactory::class, fn () => (new ReflectionClass(Illuminate\Routing\ResponseFactory::class))->newInstanceWithoutConstructor());
$c->instance('request', Request::create('/api/products?page=3'));

function generator(array $a): UrlGenerator {
    $routes = new RouteCollection;
    $routes->add((new Route('GET', '/files/{id}', fn () => 1))->name('files'));
    $g = new UrlGenerator($routes, Request::create('http://app.test/'));
    $g->setKeyResolver(fn () => array_merge([$a['key']], $a['previous'] ?? []));
    return $g;
}

switch ($cmd) {
case 'signed_make':
    $g = generator($a);
    $exp = isset($a['expires']) ? Carbon::createFromTimestamp($a['expires']) : null;
    out($g->signedRoute('files', $a['params'], $exp, !($a['relative'] ?? false)));
    break;
case 'signed_check': // real hasValidSignature: [correct, not expired]
    $g = generator($a);
    Carbon::setTestNow(Carbon::createFromTimestamp($a['now']));
    $req = Request::create($a['url']);
    $abs = !($a['relative'] ?? false);
    out([$g->hasCorrectSignature($req, $abs, $a['ignore'] ?? []), $g->signatureHasNotExpired($req)]);
    break;
case 'hash_make':
    $h = ($a['driver'] ?? 'bcrypt') === 'argon2id' ? new Illuminate\Hashing\Argon2IdHasher(['memory' => 1024, 'time' => 2, 'threads' => 2]) : new Illuminate\Hashing\BcryptHasher(['rounds' => $a['cost'] ?? 4]);
    out($h->make($a['plain']));
    break;
case 'hash_check': // password_verify and Hash::check agree; also needsRehash for cost
    $h = new Illuminate\Hashing\BcryptHasher(['rounds' => $a['cost'] ?? 12]);
    out(['check' => password_verify($a['plain'], $a['hashed']), 'needs_rehash' => $h->needsRehash($a['hashed'])]);
    break;
case 'crypt_encrypt':
    $key = str_starts_with($a['key'], 'base64:') ? base64_decode(substr($a['key'], 7)) : $a['key'];
    out((new Encrypter($key, $a['cipher'] ?? 'AES-256-CBC'))->encrypt($a['value'], $a['serialize'] ?? true));
    break;
case 'crypt_decrypt':
    $key = str_starts_with($a['key'], 'base64:') ? base64_decode(substr($a['key'], 7)) : $a['key'];
    out((new Encrypter($key, $a['cipher'] ?? 'AES-256-CBC'))->decrypt($a['payload'], $a['unserialize'] ?? true));
    break;
case 'validate': // cases: [{input, rules}] against the real validator (+ sqlite presence verifier)
    $capsule = new DB; $capsule->addConnection(['driver' => 'sqlite', 'database' => $a['db'] ?? ':memory:']); $capsule->setAsGlobal();
    $f = new Factory($translator, $c);
    $f->setPresenceVerifier(new DatabasePresenceVerifier($capsule->getDatabaseManager()));
    $res = [];
    foreach ($a['cases'] as $case) {
        $v = $f->make($case['input'], $case['rules']);
        $v->excludeUnvalidatedArrayKeys = true;
        if ($v->fails()) {
            $e = new Illuminate\Validation\ValidationException($v);
            $res[] = ['ok' => false, 'message' => $e->getMessage(), 'errors' => $v->errors()->messages()];
        } else {
            $res[] = ['ok' => true, 'validated' => $v->validated()];
        }
    }
    out($res);
    break;
case 'paginate':
    $r = Request::create('/api/products?page=3');
    $items = $a['items'];
    $o = ['path' => $a['path']];
    $p = match ($a['kind']) {
        'length' => new LengthAwarePaginator($items, $a['total'], $a['per_page'], $a['page'], $o),
        'simple' => new Paginator($items, $a['per_page'], $a['page'], $o),
        'cursor' => new CursorPaginator($items, $a['per_page'], isset($a['cursor']) ? Cursor::fromEncoded($a['cursor']) : null, $o + ['parameters' => $a['columns']]),
    };
    $p->appends($a['query'] ?? []); // as withQueryString(): the page/cursor key itself is never carried
    out(JsonResource::collection($p)->toResponse($r)->getData(true));
    echo "\n", JsonResource::collection($p)->toResponse($r)->getContent();
    break;
case 'resource':
    $r = Request::create('/');
    out(JsonResource::make($a['item'])->toResponse($r)->getData(true));
    echo "\n", json_encode(JsonResource::collection($a['items'])->toResponse($r)->getData(true));
    break;
default: fwrite(STDERR, "unknown cmd\n"); exit(2);
}
