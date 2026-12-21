<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\Features;
use Laneshift\LaneFeature;
use Laneshift\RouteMap;
use Symfony\Component\Console\Output\OutputInterface;

class AddCommand extends Command
{
    protected $signature = 'laneshift:add {feature? : a feature name; leave out to list them}
        {--lane= : Lane project under lanes/ (default: lanes/rust, else lanes/go)}
        {--route= : Path for the feature\'s route or pin, e.g. /reports/* (default: a demo path under /lane-demo/)}
        {--force : Also change a .env key that is already set to another value, and overwrite a lane file you changed (route entries you edited are never replaced)}
        {--no-tidy : Write the Go dependency line but do not run `go mod tidy` (it needs network)}
        {--dry-run : Print exactly what would change and write nothing}';

    protected $description = 'Set up one feature: config, .env, a starter route, and what to run to see it work';

    public function handle(): int
    {
        $all = Features::all();
        if (! ($name = $this->argument('feature'))) {
            return $this->list($all);
        }
        if (! isset($all[$name])) {
            return $this->bad("Unknown feature '$name'. Run `php artisan laneshift:add` to list them.");
        }
        $f = $all[$name];
        $lane = $this->option('lane');
        if ($lane !== null && ! preg_match('/^[a-z][a-z0-9_-]*$/', $lane)) {
            return $this->bad('--lane must be lowercase letters, digits, - or _');
        }
        if ($lane !== null && ! self::kind($lane)) {
            return $this->bad("No lane project at lanes/$lane (it needs a Cargo.toml or go.mod). Make one with `php artisan laneshift:make:lane rust $lane`.");
        }
        $route = $this->option('route');
        if ($route !== null && ! preg_match('#^/[A-Za-z0-9._~%!&()+,;=:@/*-]*$#D', $route)) {
            return $this->bad('--route must be a path such as /reports/* (no quotes, spaces, \\, $ or braces)');
        }

        $dry = (bool) $this->option('dry-run');
        $changes = [];   // what was (or would be) changed
        $notes = [];     // what was skipped, and why
        $undo = [];
        $configPath = config_path('laneshift.php');
        $src = is_file($configPath) ? file_get_contents($configPath) : null;
        $dirty = false;

        if ($lane === null) {
            $lane = collect(['rust', 'go'])->first(fn ($l) => self::kind($l));
        }
        $kind = $lane ? self::kind($lane) : null;
        $path = $route;

        // ---- a routes[] entry ----
        if (isset($f['route'])) {
            $path ??= $f['route']['path'];
            $entry = array_replace($f['route'], ['path' => $path]);
            if (str_contains(json_encode($entry), '{lane}') && ! $kind) {
                $notes[] = 'No lane project yet (lanes/rust or lanes/go), so no route was added. Run `php artisan laneshift:install`, then this again.';
            } elseif ($src === null) {
                $notes[] = 'config/laneshift.php not found, so no route was added. Run `php artisan laneshift:install`, then this again.';
            } elseif ($line = Features::routeLine($src, $path)) {
                $notes[] = "Route $path is already in config/laneshift.php (line $line); left as it is.";
            } else {
                $entry = Features::fill($entry, (string) $kind);
                $php = Features::literal($entry);
                $merged = array_merge((array) config('laneshift.routes', []), [$entry]);
                $errors = (new RouteMap(array_merge((array) config('laneshift'), ['routes' => $merged])))->validate();
                if ($errors) {
                    return $this->bad('That route would not be valid: '.implode('; ', $errors));
                }
                if (($new = Features::addRoute($src, $php)) === null) {
                    $notes[] = "config/laneshift.php has no 'routes' => [ line to add to. Add this by hand: $php";
                } else {
                    $src = $new;
                    $dirty = true;
                    config(['laneshift.routes' => $merged]);
                    $changes[] = "config/laneshift.php: add to routes: $php".($kind && str_contains(json_encode($f['route']), '{lane}') ? "  (lane: lanes/$lane)" : '');
                    $undo[] = "delete that line from routes in config/laneshift.php, then `php artisan laneshift:export-config`";
                    if ($kind && $lane !== $kind && str_contains(json_encode($f['route']), '{lane}')) {
                        $notes[] = "laneshift:dev runs dev.lanes.$kind.cwd: point it at base_path('lanes/$lane') if it does not already.";
                    }
                }
            }
        }

        // ---- a pin (PHP-only page) ----
        if (! empty($f['pin']) && $path === null) {
            $notes[] = 'Livewire needs to know which page: pass --route=/your-page (nothing was pinned).';
        } elseif (! empty($f['pin'])) {
            $pins = (array) config('laneshift.pins', []);
            if (in_array($path, $pins, true)) {
                $notes[] = "$path is already pinned to PHP; left as it is.";
            } elseif ($src === null || ($new = Features::addPin($src, $path)) === null) {
                $notes[] = "Could not edit config/laneshift.php. Add by hand: 'pins' => ['$path']";
            } else {
                $src = $new;
                $dirty = true;
                config(['laneshift.pins' => [...$pins, $path]]);
                $changes[] = "config/laneshift.php: add '$path' to pins";
                $undo[] = "remove '$path' from pins in config/laneshift.php, then `php artisan laneshift:export-config`";
            }
        }

        // ---- lane code: the feature's starter file, its registration line, the laneshift dependency ----
        $code = null;
        if (isset($f['code']) && $kind && $path !== null) {
            $code = LaneFeature::plan($name, $f['code'], $lane, $kind, $path, (bool) $this->option('force'), ! $this->option('no-tidy'));
            $changes = [...$changes, ...$code['changes']];
            $notes = [...$notes, ...$code['notes']];
            $undo = [...$undo, ...$code['undo']];
            if ($code['ready'] && ! empty($f['code']['needs'])) {
                $notes[] = 'The lane answers 503 until storage/laneshift/config.json exists (php artisan laneshift:export-config) and '.implode(' and ', $f['code']['needs']).' are in its environment; laneshift:dev provides all of them.';
            }
        }

        // ---- .env ----
        $envFile = base_path('.env');
        $env = is_file($envFile) ? file_get_contents($envFile) : null;
        $envNew = $env;
        foreach ($f['env'] ?? [] as $k => $v) {
            if ($env !== null && preg_match('/^'.preg_quote($k, '/').'=(.*)$/m', $env, $m)) {
                $have = trim($m[1], " \t\"'");
                if ($have === $v) {
                    $notes[] = ".env already has $k=$v.";
                } elseif ($this->option('force')) {
                    $envNew = preg_replace('/^'.preg_quote($k, '/').'=.*$/m', "$k=$v", $envNew);
                    $changes[] = ".env: change $k=$have to $k=$v";
                    $undo[] = "set $k=$have in .env again";
                } else {
                    $notes[] = ".env has $k=$have; it needs $k=$v. Left as it is (--force changes it).";
                }
            } elseif ($env === null) {
                $notes[] = "No .env file here. Set $k=$v wherever this app sets its environment.";
            } else {
                $envNew = rtrim($envNew)."\n$k=$v\n";
                $changes[] = ".env: add $k=$v";
                $undo[] = "delete the $k=$v line from .env";
            }
        }

        // ---- commands ----
        $runs = [];
        foreach ($f['run'] ?? [] as $cmd) {
            if ($cmd === 'laneshift:install' && $src !== null && self::kind('rust') && self::kind('go')) {
                $notes[] = 'config/laneshift.php and the starter lanes are already here; nothing to install.';

                continue;
            }
            $runs[] = $cmd;
            $changes[] = "run `php artisan $cmd` (it skips files that already exist)";
            $undo[] = 'delete config/laneshift.php and lanes/rust, lanes/go (only if you have not edited them)';
        }
        if ($dirty) {
            $runs[] = 'laneshift:export-config';
            $changes[] = 'run `php artisan laneshift:export-config` (writes storage/laneshift/config.json)';
        }

        // ---- write ----
        if ($dry) {
            foreach ($code['show'] ?? [] as $rel => $text) {
                $this->output->writeln("# --- lanes/$lane/$rel\n$text", OutputInterface::OUTPUT_RAW);
            }
        } else {
            foreach ($code['writes'] ?? [] as $rel => $text) {
                @mkdir(dirname(base_path("lanes/$lane/$rel")), 0775, true);
                file_put_contents(base_path("lanes/$lane/$rel"), $text);
            }
            if (! empty($code['tidy'])) {
                $this->tidy($lane, $notes);
            }
            $dirty && file_put_contents($configPath, $src);
            $envNew !== $env && file_put_contents($envFile, $envNew);
            foreach ($runs as $cmd) {
                if ($this->call($cmd) !== self::SUCCESS) {
                    $this->warn("`php artisan $cmd` failed; see its output above.");
                }
            }
        }

        return $this->report($name, $f, $dry, $changes, $notes, $undo, $path, $kind, (bool) ($code['ready'] ?? false));
    }

    /** `go mod tidy` in the lane: it fetches the module and writes go.sum. A failure is a note with the command, not an error. */
    private function tidy(string $lane, array &$notes): void
    {
        $cmd = 'cd '.escapeshellarg(base_path("lanes/$lane")).' && go mod tidy 2>&1';
        if (! trim((string) shell_exec('command -v go'))) {
            $notes[] = "Go is not on PATH, so go.sum was not written. In lanes/$lane run: go mod tidy";

            return;
        }
        exec($cmd, $out, $status);
        $status === 0 ? $this->line("go mod tidy: done in lanes/$lane") : $notes[] = "`go mod tidy` failed in lanes/$lane (offline?). Run it there when you are online: ".trim(implode(' ', array_slice($out, -2)));
    }

    private function report(string $name, array $f, bool $dry, array $changes, array $notes, array $undo, ?string $path, ?string $kind, bool $ready = false): int
    {
        $this->newLine();
        $this->line("<options=bold>laneshift:add $name</>".($dry ? '  (dry run: nothing written)' : ''));
        if ($changes) {
            $this->line($dry ? 'Would change:' : 'Changed:');
            array_map(fn ($c) => $this->line("  + $c"), $changes);
        } else {
            $this->line(array_intersect_key($f, ['route' => 1, 'env' => 1, 'run' => 1, 'pin' => 1, 'code' => 1]) ? ($dry ? 'Nothing would change.' : 'Nothing changed.') : 'Nothing is generated for this feature: the steps below are all it needs.');
        }
        array_map(fn ($n) => $this->line("  ! $n"), $notes);
        $steps = array_values(array_filter($f['steps'] ?? [], fn ($s) => ! ($ready && $s === Features::LANE_STEP)));
        if ($steps && ! (isset($f['pin']) && $path !== null)) {
            $this->line('Do by hand:');
            foreach ($steps as $i => $s) {
                $this->line('  '.($i + 1).'. '.$s);
            }
        }
        $this->line('See it working:');
        $url = 'http://'.config('laneshift.proxy.listen', '127.0.0.1:8080').str_replace('*', 'x', $path ?? ($f['route']['path'] ?? '/'));
        $lines = $ready && ! empty($f['try']) ? ['php artisan laneshift:dev', ...$f['try']] : ($f['verify'] ?? []);
        foreach ($lines as $v) {
            $hello = 'Hello from '.($kind === 'go' ? 'Go' : 'Rust').'! path='.substr($url, strpos($url, '/', 8));
            $this->line('  $ '.str_replace(['{url}', '{hello}'], [$url, $hello], $v));
        }
        $this->line('Docs: /docs/features/'.$f['page']);
        $this->line('Undo:');
        $this->line($undo ? '  '.implode("\n  ", array_unique($undo)) : '  nothing was changed, so there is nothing to undo.');

        return self::SUCCESS;
    }

    private function list(array $all): int
    {
        $routes = array_column((array) config('laneshift.routes', []), 'path');
        $pins = (array) config('laneshift.pins', []);
        $src = is_file($c = config_path('laneshift.php')) ? file_get_contents($c) : '';
        $env = is_file($e = base_path('.env')) ? file_get_contents($e) : '';
        $rows = [];
        foreach ($all as $name => $f) {
            $checks = [];
            isset($f['route']) && $checks[] = in_array($f['route']['path'], $routes, true) || Features::routeLine($src, $f['route']['path']);
            foreach ($f['env'] ?? [] as $k => $v) {
                $checks[] = (bool) preg_match('/^'.preg_quote($k, '/')."=[\"']?".preg_quote($v, '/').'/m', $env);
            }
            $snake = str_replace('-', '_', $name);
            isset($f['code']) && $checks[] = (bool) [...glob(base_path("lanes/*/feature_$snake.go")), ...glob(base_path("lanes/*/src/feature_$snake.rs"))];
            ! empty($f['pin']) && $checks[] = (bool) $pins;
            isset($f['run']) && $checks[] = $src !== '' && self::kind('rust') && self::kind('go');
            $state = ! $checks ? 'steps only' : (in_array(false, array_map('boolval', $checks), true) ? 'not yet' : 'set up');
            $rows[] = [$name, $state, $f['desc']];
        }
        $this->table(['feature', 'here', 'what it does'], $rows);
        $this->line('Set one up: php artisan laneshift:add <feature> --dry-run   (then without --dry-run)');

        return self::SUCCESS;
    }

    /** rust or go for a lane project under lanes/<name>, else null. */
    private static function kind(string $name): ?string
    {
        return is_file(base_path("lanes/$name/Cargo.toml")) ? 'rust' : (is_file(base_path("lanes/$name/go.mod")) ? 'go' : null);
    }

    private function bad(string $m): int
    {
        $this->error($m);

        return self::FAILURE;
    }
}
