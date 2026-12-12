<?php

namespace Laneshift;

use Illuminate\Support\Facades\Route as Router;
use Laneshift\Attributes\Routes;

/**
 * Login, logout, registration and password routes stay on the origin: no lane may log anyone in or out
 * (docs/plans/login-writes.md). The proxy has PATTERN built in (proxy/pins.go, `authPattern`); the pins exported here add
 * the URIs this app actually registers under other names.
 */
class AuthPins
{
    /** Conventional paths of Laravel, Rails/Devise and AdonisJS; use case-insensitively, anchored. Keep in step with pins.go. */
    public const PATTERN = '(?:/index\.php)?(?:/(?:auth|settings|(?:users?|admins?|accounts?)(?:/(?:confirmation|unlock|cancel))?))?'
        .'/(?:log[-_]?in|log[-_]?out|sign[-_]?(?:in|out|up)|register|registration|session|passwords?|(?:forgot|reset|confirm)-password|'
        .'confirmed-password-status|two-factor[a-z-]*|other-browser-sessions|verify-email|email/verification-notification)(?:[/.; ].*)?|'
        .'(?:/(?:users?|admins?|accounts?))?/auth/[^/]+/(?:callback|redirect)(?:[/.;].*)?|'
        .'/(?:users?|admins?|accounts?)/(?:confirmation|unlock|cancel)(?:[/.;].*)?';

    private const NAMES = '/(^|\.)(login|logout|register|password|user-password|verification|two-factor|passkey|other-browser-sessions)(\.|$)/';

    private const ACTIONS = '/(AuthenticatedSession|RegisteredUser|NewPassword|PasswordResetLink|ConfirmablePassword|Password|Login|Register|ForgotPassword|ResetPassword|ConfirmPassword|Verification|VerifyEmail)Controller(@|$)|@(login|logout|register)$/';

    /** @return list<array{path:string,reason:string}> every method: a form may spoof PUT or DELETE with `_method` */
    public static function pins(): array
    {
        $out = [];
        foreach (Router::getRoutes()->getRoutes() as $route) {
            // ponytail: an unnamed closure route on an unusual URI cannot be recognised; list it in config('laneshift.pins')
            if (preg_match(self::NAMES, (string) $route->getName()) || preg_match(self::ACTIONS, $route->getActionName())) {
                foreach (Routes::globs($route->uri()) as $glob) {
                    $out[$glob] = ['path' => $glob, 'reason' => 'auth'];
                }
            }
        }
        ksort($out);

        return array_values($out);
    }

    /** PATTERN plus this app's own auth URIs, for proxies that cannot read the export (Caddy, nginx, Traefik). */
    public static function regex(): string
    {
        $own = array_map(fn ($p) => str_replace('\*', '.*', preg_quote($p['path'])), self::pins());

        return '(?:'.implode('|', [self::PATTERN, ...$own]).')';
    }
}
