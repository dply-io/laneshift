<?php

// The demo's Laravel lane (`php -S`): the console page, who is logged in, and a shared cache entry.
// No `web` middleware group: sessions, CSRF and auth are AdonisJS's, read by ../../../php.

use Illuminate\Foundation\Application;
use Illuminate\Foundation\Configuration\Exceptions;
use Illuminate\Foundation\Configuration\Middleware;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Redis;
use Illuminate\Support\Facades\Route;
use Laneshift\Adonis\Adonis;
use Laneshift\Adonis\Cache;
use Laneshift\Adonis\Session;

require __DIR__.'/vendor/autoload.php';
require __DIR__.'/../../../php/Adonis.php';

/** This process's lane name. */
function lane(): string
{
    return getenv('LANESHIFT_LANE') ?: 'php';
}

/** The `request` capability: echo the request id and continue the trace. */
class Trace
{
    public function handle(Request $request, Closure $next): mixed
    {
        $add = Adonis::requestHeaders($request->header('x-laneshift-request-id'), $request->header('traceparent'));
        $response = $next($request);
        $response->headers->add($add);

        return $response;
    }
}

function driver(): string
{
    return getenv('SESSION_DRIVER');
}

function database(): PDO
{
    return new PDO('sqlite:'.__DIR__.'/../../tmp/'.getenv('DB_DATABASE'));
}

function adonis(): Adonis
{
    return new Adonis(
        [getenv('APP_KEY')],
        driver(),
        driver() === 'redis' ? Redis::connection() : null,
        getenv('REDIS_KEY_PREFIX'),
    );
}

function load(Request $request): ?Session
{
    $adonis = adonis();
    if (driver() !== 'database') {
        return $adonis->session($request->header('cookie'));
    }
    $id = $adonis->sessionId($request->header('cookie'));
    if ($id === null) {
        return null;
    }
    // knex stores a Date in sqlite as epoch milliseconds.
    $query = database()->prepare('SELECT data FROM sessions WHERE id = ? AND expires_at > ?');
    $query->execute([$id, (int) (microtime(true) * 1000)]);
    $data = $query->fetchColumn();

    return $data === false ? null : $adonis->decode($id, $data);
}

function email(string $userId): string
{
    $query = database()->prepare('SELECT email FROM users WHERE id = ?');
    $query->execute([$userId]);

    return (string) $query->fetchColumn();
}

/** The logged-in user, with CSRF checked on unsafe methods. */
function auth(Request $request, Closure $handler): mixed
{
    $session = load($request);
    $user = $session?->userId();
    if ($user === null) {
        return response()->json(['lane' => lane(), 'message' => 'Unauthenticated.'], 401);
    }
    $valid = adonis()->verifyCsrf(
        $request->method(),
        $session,
        $request->input('_csrf'),
        $request->header('x-csrf-token'),
        $request->header('x-xsrf-token'),
    );

    return $valid
        ? $handler($user)
        : response()->json(['lane' => lane(), 'message' => 'Invalid CSRF token.'], 403);
}

function cache(): Cache
{
    return new Cache(Redis::connection(), getenv('REDIS_KEY_PREFIX'));
}

Application::configure(basePath: __DIR__)
    ->withRouting(using: function () {
        Route::get('/__laneshift/health', fn () => response()->json(['ok' => true, 'lane' => lane()]));

        Route::get('/whoami', fn (Request $request) => auth($request, fn (string $user) => response()->json(
            ['lane' => lane(), 'userId' => $user, 'email' => email($user)],
        )));

        // The console page, for browsers: a guest is sent to AdonisJS to log in.
        Route::get('/console', function (Request $request) {
            $started = microtime(true);
            $session = load($request);
            $user = $session?->userId();
            if ($user === null) {
                return response('', 303, ['location' => '/']);
            }
            $values = [
                'lane' => lane(),
                'runtime' => 'PHP '.PHP_VERSION.' · Laravel '.app()->version(),
                'email' => email($user),
                'userId' => $user,
                'sessionId' => substr($session->id, 0, 8),
                'driver' => driver(),
                'csrf' => $session->csrfToken(),
                'ms' => number_format((microtime(true) - $started) * 1000, 1),
            ];
            // `{` too, so a value can never look like a placeholder.
            $replace = ['{{css}}' => file_get_contents(__DIR__.'/../../console/console.css')];
            foreach ($values as $name => $value) {
                $replace['{{'.$name.'}}'] = str_replace('{', '&#123;', e($value));
            }

            return response(strtr(file_get_contents(__DIR__.'/../../console/page.html'), $replace))
                ->header('cache-control', 'no-store');
        });

        Route::get('/cache/{key}', fn (Request $request, string $key) => auth($request, fn () => response()->json(
            ['lane' => lane(), 'value' => cache()->get($key)],
        )));

        Route::post('/cache/{key}', fn (Request $request, string $key) => auth($request, function () use ($request, $key) {
            cache()->put($key, (string) $request->input('value'), 300);

            return response()->json(['lane' => lane(), 'ok' => true]);
        }));
    })
    ->withMiddleware(fn (Middleware $middleware) => $middleware->prepend(Trace::class))
    ->withExceptions(fn (Exceptions $exceptions) => $exceptions->shouldRenderJsonWhen(fn () => true))
    ->create()
    ->handleRequest(Request::capture());
