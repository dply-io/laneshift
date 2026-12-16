<?php

namespace App\Http\Middleware;

use Closure;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;

/**
 * The lane endpoints that sign, decrypt or store for whoever asks: open on a local stack, signed-in visitors only
 * anywhere else. The Rust and Go lanes answer the same way. `sign_in_required` is what the docs widgets look for.
 */
class LocalOrSignedIn
{
    public function handle(Request $request, Closure $next): mixed
    {
        return self::refusal($request) ?? $next($request);
    }

    public static function refusal(Request $request): ?JsonResponse
    {
        return app()->isLocal() || $request->user() ? null : response()->json(
            ['lane' => 'php', 'error' => 'sign in to the demo to use this (demo@example.com / password)', 'sign_in_required' => true], 403);
    }
}
