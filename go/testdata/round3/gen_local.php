<?php
// Generates local.json from REAL Laravel + Flysystem (demo/vendor): path normalisation, local url(),
// and temporaryUrl() for a `serve => true` local disk. Usage: php gen_local.php /path/to/demo/vendor/autoload.php
require $argv[1];

use Illuminate\Filesystem\FilesystemManager;
use Illuminate\Routing\UrlGenerator;
use Illuminate\Routing\RouteCollection;
use Illuminate\Container\Container;
use Illuminate\Http\Request;
use Illuminate\Config\Repository;
use League\Flysystem\WhitespacePathNormalizer;

$paths = ['a/b.txt', '/a/b.txt', 'a//b///c', './a/./b', 'a/../b', 'a/b/..', '../x', 'a/../../x', 'a\\b\\c', '', '/', '.', 'dir/', "a\tb", "a\x00b", "ü/é.txt", 'a b/c d.txt', "a\u{200B}b", '...', 'a/.../b'];
$norm = [];
$n = new WhitespacePathNormalizer();
foreach ($paths as $p) {
    try { $norm[] = ['in' => $p, 'out' => $n->normalizePath($p)]; }
    catch (\Throwable $e) { $norm[] = ['in' => $p, 'error' => (new ReflectionClass($e))->getShortName()]; }
}

$app = new Container; Container::setInstance($app);
$key = 'base64:' . base64_encode(str_repeat('k', 32));
$cfg = new Repository(['app' => ['key' => $key], 'filesystems' => ['disks' => [
    'priv' => ['driver' => 'local', 'root' => sys_get_temp_dir() . '/ls-priv', 'serve' => true, 'visibility' => 'private'],
    'pub' => ['driver' => 'local', 'root' => sys_get_temp_dir() . '/ls-pub', 'url' => 'http://localhost:8080/files', 'visibility' => 'public', 'serve' => true],
    'bare' => ['driver' => 'local', 'root' => sys_get_temp_dir() . '/ls-bare'],
]]]);
$app->instance('config', $cfg);
$app->instance('app', $app);
$routes = new RouteCollection;
$request = Request::create('http://localhost:8080/x');
$url = new UrlGenerator($routes, $request, null);
$url->setKeyResolver(fn () => $key); // as RoutingServiceProvider: config('app.key') as is
$app->instance('url', $url);
$routes->add((new \Illuminate\Routing\Route(['GET', 'HEAD'], 'storage/{path}', fn () => ''))->where('path', '.*')->name('storage.priv'));
$routes->add((new \Illuminate\Routing\Route(['GET', 'HEAD'], 'files/{path}', fn () => ''))->where('path', '.*')->name('storage.pub'));
$routes->refreshNameLookups();
$mgr = new FilesystemManager($app);

$exp = 1900000000;
$keys = ['a/b.txt', 'my file.txt', 'ü/é & x+y.txt', 'a/b@c:d;e,f=g!h*i|j.txt', "q'(x).txt", 'deep/dir/x.tar.gz', '50%.txt', 'a?b#c.txt', '100%25.txt', 'a"b<c>de.txt', 'tilde~x[1]$y^z`.txt'];
$cases = [];
foreach (['priv', 'pub'] as $d) {
    foreach ($keys as $k) {
        $disk = $mgr->disk($d);
        $cases[] = ['disk' => $d, 'path' => $k, 'expires' => $exp,
            'temporary_url' => $disk->temporaryUrl($k, \Carbon\Carbon::createFromTimestamp($exp)),
            'url' => $disk->url($k)];
    }
}
foreach ($keys as $k) $cases[] = ['disk' => 'bare', 'path' => $k, 'url' => $mgr->disk('bare')->url($k)];
file_put_contents(__DIR__ . '/local.json', json_encode(['app_key' => $key, 'normalize' => $norm, 'cases' => $cases], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE));
echo "ok\n";
