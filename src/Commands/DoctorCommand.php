<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Schema;
use Laneshift\Livewire;
use Laneshift\Proxy\Generator;
use Laneshift\RouteMap;
use Throwable;

class DoctorCommand extends Command
{
    protected $signature = 'laneshift:doctor';

    protected $description = 'Check config, APP_KEY, session driver, tables, lane health and proxy sync';

    private const TABLES = [
        'failed_jobs' => ['uuid', 'connection', 'queue', 'payload', 'exception', 'failed_at'],
        'migrations' => ['migration', 'batch'],
        'jobs' => ['queue', 'payload', 'attempts', 'reserved_at', 'available_at', 'created_at'],
        'sessions' => ['id', 'user_id', 'payload', 'last_activity'],
    ];

    private int $failures = 0;

    public function handle(RouteMap $map): int
    {
        $this->failures = 0; // the console reuses this instance within one process
        $errors = $map->validate();
        $this->check(! $errors, 'config valid', implode('; ', $errors));
        $this->check(strlen((string) config('app.key')) > 0, 'APP_KEY present', 'APP_KEY is empty; run `php artisan key:generate`');

        $driver = config('session.driver');
        $this->check(in_array($driver, ['redis', 'database', 'file', 'cookie'], true), "session driver '$driver' supported", "lanes can only read redis|database|file|cookie sessions, not '$driver'");
        if ($driver === 'file') {
            $dir = (string) config('session.files');
            $this->check(is_dir($dir) && is_writable($dir), 'session files directory writable', "$dir is missing or not writable");
            $this->caution("file sessions need a shared filesystem: every lane must read and write $dir (set LANESHIFT_SESSION_FILES where it is mounted elsewhere)");
        }
        if ($driver === 'cookie') {
            $this->caution('cookie sessions: browsers drop a cookie over 4 KB, and a copy of an old cookie stays valid until it expires, after logout too');
        }

        $needs = ['failed_jobs' => true, 'migrations' => true,
            'jobs' => config('queue.default') === 'database', 'sessions' => $driver === 'database'];
        foreach (self::TABLES as $table => $cols) {
            if (! $needs[$table]) {
                continue;
            }
            try {
                $missing = Schema::hasTable($table) ? array_diff($cols, Schema::getColumnListing($table)) : ['(table)'];
            } catch (Throwable $e) {
                $missing = ['(db: '.$e->getMessage().')'];
            }
            $this->check(! $missing, "table $table", 'missing '.implode(', ', $missing));
        }

        foreach (array_merge($map->warnings, \Laneshift\Attributes\Inspector::warnings(app('router'), $map->routes())) as $w) {
            $this->line("<comment>!</comment> $w");
        }
        $this->contractChecks();
        try {
            \Laneshift\Redis::isStore() || $this->caution('cache store is not Redis: `laneshift:flags` and `laneshift:canary`, the fallback override and the response cache cannot reach the lanes; set CACHE_STORE=redis');
        } catch (Throwable $e) {
            $this->caution('cache store not checked: '.$e->getMessage());
        }
        if (config('laneshift.allow_force_lane') && app()->environment('production')) {
            $this->line('<comment>!</comment> allow_force_lane is on in production: any local process can pick the lane with X-Laneshift-Force-Lane');
        }
        if (! $errors) {
            foreach ($map->lanes() as $name => $lane) {
                $this->check(...$this->health($name, $lane['url']));
            }
            $this->livewireChecks($map);
            foreach (Livewire::conflicts($map, \Laneshift\Attributes\Routes::pins(), '#[PinnedToPhp] path') as $w) {
                $this->caution($w);
            }
            $this->middlewareWarning($map); // before syncChecks: it builds the HTTP kernel
            $this->syncChecks($map);
            $this->fallbackWarnings($map);
        }
        $this->line($this->failures ? "<error>{$this->failures} check(s) failed</error>" : '<info>All good</info>');

        return $this->failures ? self::FAILURE : self::SUCCESS;
    }

    /** A warning only: see laneshift:middleware --fail-on-uncovered for a gate. */
    private function middlewareWarning(RouteMap $map): void
    {
        try {
            if ($n = MiddlewareCommand::uncovered($map)) {
                $this->caution("$n route middleware not covered on lanes; run `php artisan laneshift:middleware`");
            }
        } catch (Throwable $e) {
            $this->caution('middleware not checked: '.$e->getMessage());
        }
    }

    private function livewireChecks(RouteMap $map): void
    {
        if (! $pins = Livewire::pins()) {
            return;
        }
        $bad = Livewire::conflicts($map, $pins);
        $this->check(! $bad, 'Livewire routes stay on php ('.count($pins).' pinned)', implode('; ', $bad));
        if (($map->config['fallback_lane'] ?? 'php') !== 'php' && ! $bad) {
            $this->line('<info>i</info> fallback_lane is '.$map->config['fallback_lane'].'; Livewire routes are pinned to php and not affected');
        }
    }

    private function health(string $name, string $url): array
    {
        $label = "lane $name health ($url)";
        try {
            $r = Http::timeout(2)->acceptJson()->get(rtrim($url, '/').'/__laneshift/health');
            $ok = $r->ok() && $r->json('ok') === true && $r->json('lane') === $name;

            return [$ok, $label, "unexpected response: HTTP {$r->status()} ".substr($r->body(), 0, 80)];
        } catch (Throwable $e) {
            return [false, $label, 'unreachable: '.$e->getMessage()];
        }
    }

    private function syncChecks(RouteMap $map): void
    {
        $exported = ExportConfigCommand::defaultPath();
        $this->check(is_file($exported) && file_get_contents($exported) === \Laneshift\ExportExtras::json($map), 'exported config.json in sync',
            'stale or missing; run `php artisan laneshift:export-config`');
        foreach (Generator::FILES as $target => $file) {
            $path = ProxyCommand::dir().'/'.$file;
            if (is_file($path)) {
                $this->check(file_get_contents($path) === Generator::generate($target, $map, config('laneshift.proxy.listen'), config('laneshift.proxy.https_hosts', [])),
                    "$target rules in sync", "$path is stale; run `php artisan laneshift:proxy $target --write`");
            }
        }
    }

    /** §29: warnings only, they do not fail the run. */
    private function fallbackWarnings(RouteMap $map): void
    {
        $lane = app(\Laneshift\Fallback::class)->effective($map);
        if ($lane === 'php') {
            return;
        }
        [$ok, , $why] = $this->health($lane, $map->lanes()[$lane]['url']);
        $ok || $this->caution("fallback lane $lane is not healthy: $why");
        $pins = array_filter($map->routes(), fn ($r) => $r['lane'] === 'php');
        $pins || $this->caution("fallback lane is $lane but no route is pinned to php: artisan-backed pages and anything Blade/Eloquent-only will hit $lane");
        foreach ($pins as $r) {
            $get = ! ($r['methods'] ?? []) || in_array('GET', array_map('strtoupper', $r['methods']), true);
            if ($get && in_array($r['path'], ['/*', '*', '/'], true)) {
                $this->caution("route {$r['path']} is pinned to php for GET: the fallback lane $lane would serve nothing");
            }
        }
    }

    private function caution(string $string): void
    {
        $this->line("<comment>!</comment> $string");
    }

    /** Warn (not fail) when committed contract artifacts no longer match the PHP contracts (§31B). */
    private function contractChecks(): void
    {
        $config = (array) config('laneshift');
        if (! array_filter((array) ($config['contracts']['paths'] ?? []), 'is_dir')) {
            return;
        }
        try {
            $stale = array_keys(array_filter(\Laneshift\Contracts\Generator::files(\Laneshift\Contracts\Reader::read($config), $config), fn ($src, $path) => ! is_file($path) || file_get_contents($path) !== $src, ARRAY_FILTER_USE_BOTH));
            $this->line($stale ? '<comment>!</comment> contracts: '.count($stale).' generated file(s) stale; run `php artisan laneshift:contracts:generate`' : '<info>✔</info> contracts generated files in sync');
        } catch (\InvalidArgumentException $e) {
            $this->line('<comment>!</comment> '.str_replace("\n", ' ', $e->getMessage()));
        }
    }

    private function check(bool $ok, string $label, string $hint = ''): void
    {
        $ok ? $this->line("<info>✔</info> $label") : $this->line("<error>✘</error> $label — $hint");
        $this->failures += $ok ? 0 : 1;
    }
}
