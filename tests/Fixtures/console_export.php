<?php

// A real app booted as artisan boots it (no HTTP kernel); prints what export-config says about AuthenticateSession.
require __DIR__.'/../../vendor/autoload.php';

use Illuminate\Contracts\Console\Kernel;
use Illuminate\Foundation\Application;
use Illuminate\Support\Facades\Route;

[, $mode, $base] = $argv;
foreach (['bootstrap/cache', 'config', 'storage/framework/views', 'storage/logs'] as $d) {
    @mkdir("$base/$d", 0700, true);
}
is_file("$base/composer.json") || file_put_contents("$base/composer.json", '{"autoload":{"psr-4":{"App\\\\":"app/"}}}');

$app = Application::configure(basePath: $base)
    ->withRouting(using: fn () => Route::get('/a', fn () => 1)->middleware($mode === 'alias' ? ['web', 'auth.session'] : ['web']))
    ->withMiddleware(fn ($middleware) => $mode === 'group' ? $middleware->authenticateSessions() : null)
    ->withExceptions(fn () => null)
    ->create();
$app->make(Kernel::class)->bootstrap();

echo json_encode(Laneshift\ExportExtras::all()['session']['authenticate_session']);
