<?php

namespace Laneshift;

use InvalidArgumentException;

class RouteMap
{
    /** Lane names are free (rust, go...); `php` is the app itself and is configured by `php.url`. */
    public const NAME = '/^[a-z][a-z0-9_-]*$/D';

    /**
     * @param  list<array>  $overridden  attribute/contract rules a config rule covers (§31A); never exported
     * @param  list<string>  $warnings  attribute conflicts found while merging
     */
    public function __construct(public readonly array $config, public readonly array $overridden = [], public readonly array $warnings = []) {}

    /** No argument = the app's config merged with #[Lane] attributes and contract routes (§31); an array is taken as is. */
    public static function fromConfig(?array $config = null): self
    {
        return $config !== null ? new self($config) : Merge::app();
    }

    /** What a route entry may hold; anything else is a typo that would be ignored in silence. */
    private const ROUTE_KEYS = ['path', 'lane', 'methods', 'shadow', 'rate_limit', 'pinned', 'canary', 'cache', 'source'];

    /** Wrong types, checked first: the rest of validate() (and Merge) assumes them. */
    public static function shapeErrors(array $config): array
    {
        $errors = [];
        if (! is_array($config['lanes'] ?? [])) {
            $errors[] = "lanes: must be a list of name => ['url' => ...] entries";
        }
        if (! is_array($routes = $config['routes'] ?? [])) {
            return [...$errors, "routes: must be a list of ['path' => ..., 'lane' => ...] entries"];
        }
        foreach ($routes as $i => $r) {
            if (! is_array($r)) {
                $errors[] = "routes.$i: must be an array such as ['path' => '/search*', 'lane' => 'rust']";

                continue;
            }
            if (! is_array($r['methods'] ?? [])) {
                $errors[] = "routes.$i.methods: must be a list of methods, such as ['GET', 'POST']";
            }
            if (isset($r['lane']) && ! is_string($r['lane'])) {
                $errors[] = "routes.$i.lane: must be one lane name (a string)";
            }
        }

        return $errors;
    }

    /** Typos in the app's own config; attribute and contract rules are generated and not checked. */
    private function typoErrors(): array
    {
        $errors = [];
        $braces = fn (string $at, mixed $path) => is_string($path) && preg_match('/\{[^}]*\}/', $path, $m)
            ? ["$at: {$m[0]} is Laravel route syntax and matches literally here; use * instead"] : [];
        foreach ($this->config['routes'] ?? [] as $i => $r) {
            if (($r['source']['kind'] ?? 'config') !== 'config') {
                continue;
            }
            foreach (array_diff(array_keys($r), self::ROUTE_KEYS) as $k) {
                $near = array_filter(self::ROUTE_KEYS, fn ($known) => levenshtein((string) $k, $known) <= 2);
                $errors[] = "routes.$i: unknown key '$k'".($near ? " (did you mean '".reset($near)."'?)" : ' (known: '.implode(', ', array_diff(self::ROUTE_KEYS, ['source'])).')');
            }
            array_push($errors, ...$braces("routes.$i.path", $r['path'] ?? null));
        }
        foreach ($this->config['pins'] ?? [] as $i => $pin) {
            array_push($errors, ...$braces("pins.$i", is_array($pin) ? ($pin['path'] ?? null) : $pin));
        }

        return $errors;
    }

    /** @return string[] human-readable problems; empty = valid */
    public function validate(): array
    {
        if ($errors = self::shapeErrors($this->config)) {
            return $errors;
        }
        $errors = $this->typoErrors();
        $lanes = $this->config['lanes'] ?? [];
        foreach ($lanes as $name => $lane) {
            if ($name === 'php' || ! preg_match(self::NAME, (string) $name)) {
                $errors[] = "lanes.$name: invalid lane name (lowercase slug; php is the app itself)";
            }
            if (! is_string($lane['url'] ?? null) || ! preg_match('#^https?://[^/\s]+#', $lane['url'])) {
                $errors[] = "lanes.$name.url: must be an http(s) URL";
            }
        }
        foreach ($this->config['routes'] ?? [] as $i => $r) {
            if (! is_string($r['path'] ?? null) || ! str_starts_with($r['path'], '/')) {
                $errors[] = "routes.$i.path: must be a string starting with /";
            }
            // lane php pins a route to PHP (§29), is the stable side of a canary (§21) and a cached PHP route (§22)
            if (! isset($lanes[$r['lane'] ?? '']) && ($r['lane'] ?? null) !== 'php') {
                $errors[] = "routes.$i.lane: '".($r['lane'] ?? '')."' is not a configured lane";
            }
            foreach ($r['methods'] ?? [] as $m) {
                if (! is_string($m) || ! preg_match('/^[A-Za-z]+$/', $m)) {
                    $errors[] = "routes.$i.methods: invalid method";
                }
            }
        }
        foreach (array_merge($this->config['routes'] ?? [], isset($this->config['rate_limit']['default']) ? [['rate_limit' => $this->config['rate_limit']['default']]] : []) as $i => $r) {
            if (isset($r['rate_limit']) && (! is_int($r['rate_limit']['max'] ?? null) || ! is_int($r['rate_limit']['window'] ?? null))) {
                $errors[] = "routes.$i.rate_limit: needs integer max and window (seconds)";
            }
        }
        foreach ($this->config['routes'] ?? [] as $i => $r) {
            array_push($errors, ...$this->validateCanary($i, $r), ...$this->validateCache($i, $r));
        }
        // the proxy refuses a config with such a pin rather than serve it unpinned
        foreach ($this->config['pins'] ?? [] as $i => $pin) {
            $path = is_array($pin) ? ($pin['path'] ?? null) : $pin;
            if (! is_string($path) || ! str_starts_with($path, '/')) {
                $errors[] = "pins.$i: path must be a string starting with /";
            }
        }
        $fb = $this->config['fallback_lane'] ?? 'php';
        if ($fb !== 'php' && ! isset($lanes[$fb])) {
            $errors[] = "fallback_lane: '".(is_string($fb) ? $fb : gettype($fb))."' is not php or a configured lane";
        }
        if (($this->config['fallback_failover'] ?? null) !== null && $this->config['fallback_failover'] !== 'php') {
            $errors[] = 'fallback_failover: must be null or php';
        }
        $sample = $this->config['shadow']['sample'] ?? 0;
        if (! is_numeric($sample) || $sample < 0 || $sample > 1) {
            $errors[] = 'shadow.sample: must be between 0 and 1';
        }

        return $errors;
    }

    private function validateCanary(int|string $i, array $r): array
    {
        if (! isset($r['canary'])) {
            return [];
        }
        $c = $r['canary'];
        $e = [];
        $p = "routes.$i.canary";
        if (! is_array($c)) {
            return ["$p: must be an array"];
        }
        if (! is_int($c['percent'] ?? null) || $c['percent'] < 0 || $c['percent'] > 100) {
            $e[] = "$p.percent: integer 0-100 required";
        }
        $lane = $c['lane'] ?? null;
        if ($lane !== 'php' && ! isset($this->config['lanes'][$lane ?? ''])) {
            $e[] = "$p.lane: must be php or a configured lane";
        } elseif ($lane === ($r['lane'] ?? null)) {
            $e[] = "$p.lane: must differ from the route's lane";
        } elseif ($lane !== 'php' && ($r['lane'] ?? null) !== 'php') {
            $e[] = "$p.lane: one side of a canary must be php";
        }
        $sticky = $c['sticky'] ?? 'session';
        if (! is_string($sticky) || ! (in_array($sticky, ['session', 'ip', 'none'], true)
            || preg_match('/^(header|cookie):[A-Za-z0-9!#$%&\'*+.^_`|~-]+$/D', $sticky))) {
            $e[] = "$p.sticky: session|ip|none|header:<Name>|cookie:<name>";
        }
        foreach (['max_error_rate', 'max_diff_rate'] as $k) {
            if (isset($c['rollback'][$k]) && (! is_numeric($c['rollback'][$k]) || $c['rollback'][$k] < 0 || $c['rollback'][$k] > 1)) {
                $e[] = "$p.rollback.$k: number between 0 and 1";
            }
        }
        foreach (['min_requests', 'window_seconds'] as $k) {
            if (isset($c['rollback'][$k]) && (! is_int($c['rollback'][$k]) || $c['rollback'][$k] < 1)) {
                $e[] = "$p.rollback.$k: positive integer";
            }
        }

        return $e;
    }

    private function validateCache(int|string $i, array $r): array
    {
        if (! isset($r['cache'])) {
            return [];
        }
        $c = $r['cache'];
        $e = [];
        if (! is_array($c) || ! is_int($c['ttl'] ?? null) || $c['ttl'] < 1) {
            return ["routes.$i.cache.ttl: positive integer (seconds) required"];
        }
        foreach (['vary', 'tags'] as $k) {
            if (isset($c[$k]) && (! is_array($c[$k]) || array_filter($c[$k], fn ($v) => ! is_string($v) || $v === '' || str_contains($v, ',')))) {
                $e[] = "routes.$i.cache.$k: list of non-empty strings without commas";
            }
        }

        return $e;
    }

    public function assertValid(): self
    {
        if ($errors = $this->validate()) {
            throw new InvalidArgumentException("Invalid laneshift config:\n - ".implode("\n - ", $errors));
        }

        return $this;
    }

    /** Entries too broken to use are left out, so reporting commands do not crash; validate() names them. */
    public function routes(): array
    {
        $routes = $this->config['routes'] ?? [];

        return array_values(array_filter(is_array($routes) ? $routes : [], fn ($r) => is_array($r)
            && is_string($r['path'] ?? null) && is_string($r['lane'] ?? null) && is_array($r['methods'] ?? [])));
    }

    /** Matching route entry (first wins) or null for the PHP fallback. */
    public function match(string $path, string $method = 'GET'): ?array
    {
        foreach ($this->routes() as $r) {
            $methods = array_map('strtoupper', $r['methods'] ?? []);
            if ($methods && ! in_array(strtoupper($method), self::withHead($methods), true)) {
                continue;
            }
            if (preg_match(self::regex($r['path']), $path)) {
                return $r;
            }
        }

        return null;
    }

    /** A GET route also answers HEAD, as in Laravel. */
    public static function withHead(array $methods): array
    {
        $m = array_map('strtoupper', $methods);

        return in_array('GET', $m, true) && ! in_array('HEAD', $m, true) ? [...$m, 'HEAD'] : $m;
    }

    /** Lane name for a request; the fallback lane (php by default, §29) when nothing matches. */
    public function laneFor(string $path, string $method = 'GET'): string
    {
        return $this->match($path, $method)['lane'] ?? $this->fallbackLane();
    }

    /** Config value only; the live Redis override is Laneshift\Fallback. */
    public function fallbackLane(): string
    {
        return $this->config['fallback_lane'] ?? 'php';
    }

    /** Anchored PCRE (also valid RE2/nginx) for a glob. */
    public static function regex(string $glob, string $delim = '#'): string
    {
        return $delim.'^'.str_replace('\*', '.*', preg_quote($glob, $delim)).'$'.$delim.'s';
    }

    public function lanes(): array
    {
        $lanes = $this->config['lanes'] ?? [];

        return is_array($lanes) ? $lanes : [];
    }

    /**
     * Every lane the config can send a request to: route lanes, canary targets and the fallback lane.
     * (Shadow replays go to the other side of the route, and the live fallback override and the
     * flags/pins only choose among these.)
     *
     * @return string[]
     */
    public function usedLanes(): array
    {
        $used = [$this->fallbackLane()];
        foreach ($this->routes() as $r) {
            $used[] = $r['lane'];
            is_array($r['canary'] ?? null) && is_string($r['canary']['lane'] ?? null) && $used[] = $r['canary']['lane'];
        }

        return array_values(array_unique($used));
    }

    public function phpUrl(): string
    {
        return $this->config['php']['url'] ?? 'http://127.0.0.1:8000';
    }

    /** The exact shape lanes and the proxy read (contract §1). */
    public function export(): array
    {
        $routes = array_map(fn ($r) => array_filter([
            'path' => $r['path'], 'lane' => $r['lane'],
            'methods' => isset($r['methods']) ? array_values(array_map('strtoupper', $r['methods'])) : null,
            'shadow' => ! empty($r['shadow']) ? true : null,
            'rate_limit' => $r['rate_limit'] ?? null,
            'pinned' => $r['pinned'] ?? null,
            'canary' => isset($r['canary']) ? self::canary($r['canary']) : null,
            'cache' => isset($r['cache']) ? array_filter([
                'ttl' => $r['cache']['ttl'], 'vary' => array_values($r['cache']['vary'] ?? []), 'tags' => array_values($r['cache']['tags'] ?? []),
            ], fn ($v) => $v !== []) : null,
        ], fn ($v) => $v !== null), $this->routes());

        $top = isset($this->config['rate_limit']) ? ['rate_limit' => $this->config['rate_limit']] : [];
        // §31: dev/test only; absent (not false) when off so production exports are unchanged
        ! empty($this->config['allow_force_lane']) && $top['allow_force_lane'] = true;

        $fb = array_filter([
            'fallback_lane' => $this->fallbackLane() !== 'php' ? $this->fallbackLane() : null,
            'fallback_failover' => $this->config['fallback_failover'] ?? null,
            'fallback_cookie' => $this->config['fallback_cookie'] ?? null,
        ]);

        return $top + $fb + [
            'lanes' => (object) array_map(fn ($l) => ['url' => $l['url']]
                + (empty($l['read_only_session']) ? [] : ['read_only_session' => true]), $this->lanes()),
            'routes' => $routes,
            'shadow' => [
                'sample' => (float) ($this->config['shadow']['sample'] ?? 0),
                'report' => (string) ($this->config['shadow']['report'] ?? ''),
            ],
            'php' => ['url' => $this->phpUrl()],
        ];
    }

    /** Passed through typed; unset keys stay unset (the proxy owns the defaults). */
    private static function canary(array $c): array
    {
        $out = ['percent' => (int) $c['percent'], 'lane' => $c['lane']];
        isset($c['sticky']) && $out['sticky'] = $c['sticky'];
        $cast = ['max_error_rate' => 'floatval', 'max_diff_rate' => 'floatval', 'min_requests' => 'intval', 'window_seconds' => 'intval'];
        foreach ($cast as $k => $f) {
            isset($c['rollback'][$k]) && $out['rollback'][$k] = $f($c['rollback'][$k]);
        }

        return $out;
    }

    public function exportJson(): string
    {
        return json_encode($this->export(), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
    }
}
