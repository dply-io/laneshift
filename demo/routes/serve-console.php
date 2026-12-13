<?php

// Fallback lane tooling for the demo (ARCHITECTURE §29).
use App\Http\Controllers\ContractsDemoController;
use App\Models\User;
use App\Support\ServeMatrix;
use Illuminate\Contracts\Http\Kernel;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\File;

/**
 * Renders every lane-servable page through the real HTTP kernel, once as a guest and once as a user, into
 * storage/laneshift/pages/. The pages carry four sentinels the Rust and Go lanes fill in per request:
 * __LS_CSRF__ (session _token), __LS_EMAIL__ / __LS_UID__ (users row of the session's user), __LS_LANE__ (the lane's name).
 * Same Blade, same bytes: parity with PHP holds by construction; demo/tests/Feature/ServeAllParityTest.php checks it.
 */
Artisan::command('demo:export-pages', function () {
    config(['session.driver' => 'array']);
    $dir = storage_path('laneshift/pages');
    File::deleteDirectory($dir);
    File::ensureDirectoryExists($dir);
    $kernel = app(Kernel::class);
    $u = new class extends User { // string key: no int cast, so the sentinel survives auth()->id()
        public $incrementing = false;

        protected $keyType = 'string';
    };
    $u->id = '__LS_UID__';
    $u->email = '__LS_EMAIL__';
    $manifest = ['pages' => [], 'static' => []];
    foreach (ServeMatrix::PAGES as $path => $_) {
        foreach (['guest', 'user'] as $who) {
            $who === 'user' ? Auth::guard('web')->setUser($u) : Auth::guard('web')->forgetUser();
            $resp = $kernel->handle($req = Request::create($path, 'GET'));
            $html = $resp->getContent();
            if ($resp->getStatusCode() !== 200 || ! preg_match('#<meta name="csrf-token" content="([^"]+)">#', $html, $m)) {
                $this->error("$path ($who): HTTP {$resp->getStatusCode()} or no csrf meta; not exportable");

                return 1;
            }
            $html = str_replace($m[1], '__LS_CSRF__', $html, $n);
            $html = str_replace('<span class="badge php" id="sb-lane">php</span>', '<span class="badge __LS_LANE__" id="sb-lane">__LS_LANE__</span>', $html, $lane);
            if ($lane !== 1) {
                $this->error("$path: footer lane badge not found");

                return 1;
            }
            $file = trim(str_replace('/', '_', $path), '_').".$who.html";
            file_put_contents("$dir/$file", $html);
            $manifest['pages'][$path][$who] = $file;
            $kernel->terminate($req, $resp);
        }
    }
    Auth::guard('web')->forgetUser();
    // /demo/contracts/data is source files cut into excerpts: the lanes serve PHP's own answer, captured here.
    foreach (ContractsDemoController::OPS as $op => $_) {
        $resp = $kernel->handle($req = Request::create('/demo/contracts/data?op='.$op, 'GET'));
        if ($resp->getStatusCode() !== 200) {
            $this->error("contracts data $op: HTTP {$resp->getStatusCode()}");

            return 1;
        }
        file_put_contents("$dir/contracts.$op.json", $resp->getContent());
        $kernel->terminate($req, $resp);
    }
    $root = dirname(base_path());
    $site = "$root/site/dist";
    $manifest['static'] = [
        ['exact' => '/', 'file' => "$site/index.html"],
        ['exact' => '/site', 'file' => "$site/index.html"],
        ['exact' => '/docs', 'file' => "$root/docs/.vitepress/dist/index.html"],
        ['exact' => '/favicon.svg', 'file' => "$site/favicon.svg"],
        ['exact' => '/favicon.ico', 'file' => public_path('favicon.ico')],
        ['exact' => '/robots.txt', 'file' => public_path('robots.txt')],
        ['prefix' => '/assets/', 'dir' => "$site/assets"],
        ['exact' => '/demo/bench/results.json', 'file' => "$root/docs/bench/results.json"],
        ['prefix' => '/shared/', 'dir' => "$site/shared"],
        ['prefix' => '/art/', 'dir' => "$site/art"],
        ['prefix' => '/build/', 'dir' => public_path('build')],
        ['prefix' => '/demo/', 'dir' => public_path('demo')],
        ['prefix' => '/site/', 'dir' => $site, 'index' => 'index.html'],
        ['prefix' => '/docs/', 'dir' => "$root/docs/.vitepress/dist", 'docs' => true],
    ];
    // Inertia's asset version, computed here once so the lanes send the same value
    $manifest['inertia_version'] = (string) app(App\Http\Middleware\HandleInertiaDemo::class)->version(Request::create('/demo/inertia'));
    file_put_contents("$dir/manifest.json", json_encode($manifest, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
    $this->info('exported '.count($manifest['pages']).' pages x 2 to '.$dir);
})->purpose('Render the lane-servable pages for the Rust and Go lanes (fallback lane, ARCHITECTURE §29)');

Artisan::command('demo:serve-matrix {--check : fail when demo/serve-matrix.md is out of date}', function () {
    $md = ServeMatrix::markdown();
    $file = base_path('serve-matrix.md');
    if ($this->option('check')) {
        return file_get_contents($file) === $md ? 0 : tap(1, fn () => $this->error('serve-matrix.md is stale; run php artisan demo:serve-matrix'));
    }
    file_put_contents($file, $md);
    $this->info("wrote $file");
})->purpose('Write demo/serve-matrix.md from App\\Support\\ServeMatrix');
