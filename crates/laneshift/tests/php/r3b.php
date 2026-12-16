<?php
// Round-3 workstream B fixtures: real Laravel / AWS SDK / Pusher SDK output for storage + broadcasting.
// usage: php r3b.php <cmd> '<json args>' -> one JSON document
require __DIR__.'/vendor/autoload.php';

use Illuminate\Container\Container;
use Illuminate\Config\Repository;
use Illuminate\Filesystem\FilesystemManager;
use Illuminate\Http\Request;
use Illuminate\Routing\RouteCollection;
use Illuminate\Routing\Route;
use Illuminate\Routing\UrlGenerator;

function disk(array $cfg) {
    $app = new Container;
    $app->instance('config', new Repository(['filesystems' => ['default' => 'x', 'disks' => []]]));
    return (new FilesystemManager($app))->build($cfg);
}
function urlgen(string $key): UrlGenerator {
    $routes = new RouteCollection;
    $routes->add((new Route('GET', 'storage/{path}', fn () => 'x'))->where('path', '.*')->name('storage.local'));
    $g = new UrlGenerator($routes, Request::create('http://localhost'));
    $g->setKeyResolver(fn () => $key);
    return $g;
}
function key_bytes(string $k): string { return str_starts_with($k, 'base64:') ? base64_decode(substr($k, 7)) : $k; }

$a = json_decode($argv[2] ?? '{}', true);
switch ($argv[1]) {
    case 's3_temporary_url': // Laravel's Storage::disk('s3')->temporaryUrl through the real Flysystem adapter + AWS SDK
        $d = disk($a['disk'] + ['driver' => 's3']);
        $expires = time() + $a['seconds'];
        $url = $d->temporaryUrl($a['path'], \Carbon\Carbon::createFromTimestamp($expires));
        parse_str(parse_url($url, PHP_URL_QUERY), $q);
        echo json_encode(['url' => $url, 'query' => $q, 'public_url' => $d->url($a['path'])]);
        break;
    case 's3_sign_put': // header-auth SigV4 as the SDK computes it for a PutObject request
        $creds = new Aws\Credentials\Credentials($a['key'], $a['secret']);
        $req = new GuzzleHttp\Psr7\Request($a['method'], $a['url'], $a['headers'], $a['body']);
        $signed = (new Aws\Signature\S3SignatureV4('s3', $a['region']))->signRequest($req, $creds);
        $h = [];
        foreach ($signed->getHeaders() as $k => $v) { $h[strtolower($k)] = $v[0]; }
        echo json_encode($h);
        break;
    case 'local_url':
        $d = disk(['driver' => 'local', 'root' => $a['root'], 'url' => $a['url'] ?? null]);
        echo json_encode(['url' => $a['url'] ? $d->url($a['path']) : null]);
        break;
    case 'signed_route': // Storage::temporaryUrl for a local disk: a relative signature, then URL::to()
        $g = urlgen($a['key']); // as RoutingServiceProvider: config('app.key') as is
        echo json_encode(['url' => $g->to($g->temporarySignedRoute('storage.local', \Carbon\Carbon::createFromTimestamp($a['expires']), ['path' => $a['path']], false))]);
        break;
    case 'has_valid_signature':
        $g = urlgen($a['key']);
        echo json_encode(['valid' => $g->hasValidRelativeSignature(Request::create($a['url']))]);
        break;
    case 'multipart': // a real client-built multipart body (Guzzle), files from base64
        $parts = [];
        foreach ($a['parts'] as $p) {
            $e = ['name' => $p['name'], 'contents' => base64_decode($p['b64'])];
            if (isset($p['filename'])) { $e['filename'] = $p['filename']; }
            if (isset($p['type'])) { $e['headers'] = ['Content-Type' => $p['type']]; }
            $parts[] = $e;
        }
        $m = new GuzzleHttp\Psr7\MultipartStream($parts);
        echo json_encode(['boundary' => $m->getBoundary(), 'body_b64' => base64_encode((string) $m)]);
        break;
    case 'broadcast': // PusherBroadcaster::broadcast through the real Pusher SDK against host:port
        $p = new Pusher\Pusher($a['key'], $a['secret'], $a['app_id'], ['host' => $a['host'], 'port' => $a['port'], 'scheme' => 'http', 'useTLS' => false]);
        $b = new Illuminate\Broadcasting\Broadcasters\PusherBroadcaster($p);
        $b->broadcast($a['channels'], $a['event'], $a['payload']);
        echo json_encode(['ok' => true]);
        break;
    case 'auth': // PusherBroadcaster::validAuthenticationResponse
        $p = new Pusher\Pusher($a['key'], $a['secret'], $a['app_id']);
        $b = new Illuminate\Broadcasting\Broadcasters\PusherBroadcaster($p);
        $r = Request::create('/broadcasting/auth', 'POST', ['channel_name' => $a['channel'], 'socket_id' => $a['socket_id']]);
        $r->setUserResolver(fn () => new class($a['user_id'] ?? 0) { function __construct(public $id) {} function getAuthIdentifier() { return $this->id; } });
        echo json_encode($b->validAuthenticationResponse($r, $a['info'] ?? true));
        break;
    case 'local_read':
        $d = disk(['driver' => 'local', 'root' => $a['root']]);
        $b = $d->get($a['path']);
        echo json_encode(['body' => mb_check_encoding($b, 'UTF-8') ? $b : null, 'body_b64' => base64_encode($b), 'exists' => $d->exists($a['path']), 'size' => $d->size($a['path']), 'files' => $d->allFiles()]);
        break;
    case 'local_write':
        disk(['driver' => 'local', 'root' => $a['root']])->put($a['path'], $a['body']);
        echo json_encode(['ok' => true]);
        break;
    case 'redis_keys':
        $u = parse_url($a['redis']);
        $m = new Illuminate\Redis\RedisManager(new Container, 'phpredis', ['default' => ['host' => $u['host'], 'port' => $u['port'] ?? 6379, 'database' => (int) ltrim($u['path'] ?? '/0', '/'), 'options' => ['prefix' => $a['prefix']]]]);
        $keys = $m->connection()->keys($a['pattern']);
        echo json_encode(['keys' => array_values($keys)]);
        break;
    default:
        fwrite(STDERR, "unknown {$argv[1]}\n"); exit(2);
}
