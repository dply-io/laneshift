<?php

namespace Laneshift;

use Composer\InstalledVersions;
use Illuminate\Support\Str;

/**
 * The lane-code half of `laneshift:add`: one starter file per feature (stubs/lane/<kind>/features/<feature>.*), the
 * line that registers it at a `// laneshift:features` marker in the lane's main file, and the laneshift dependency in
 * go.mod / Cargo.toml. It only plans: it reads the lane and returns what to write, so --dry-run is the same code path.
 *
 *   Go    lanes/<lane>/feature_<name>.go      main.go gets `handler = featureName(mux, handler)` above `// laneshift:features`
 *   Rust  lanes/<lane>/src/feature_<name>.rs  main.rs gets `mod feature_<name>;` above `// laneshift:features:mods`
 *                                             and `if feature_<name>::serve(..) { return; }` above `// laneshift:features:calls`
 */
final class LaneFeature
{
    public const GO_MODULE = 'github.com/dply-io/laneshift/go';

    /**
     * @param  array  $spec  the feature's `code` row from Features::all()
     * `refuse` is why nothing at all may be written (not the route either); `manual` lists the edits for a lane with no
     * marker: `insert` those lines, and swap `replace[0]` for `replace[1]`; `written` says the feature file is there.
     *
     * @return array{writes: array<string,string>, show: array<string,string>, changes: string[], notes: string[], undo: string[], manual: array<int,array{insert:string,replace:?array{0:string,1:string}}>, tidy: bool, written: bool, ready: bool, refuse: ?string}
     */
    public static function plan(string $name, array $spec, string $lane, string $kind, string $path, bool $force, bool $tidy = true): array
    {
        $r = ['writes' => [], 'show' => [], 'changes' => [], 'notes' => [], 'undo' => [], 'manual' => [], 'tidy' => false, 'written' => false, 'ready' => false, 'refuse' => null];
        $dir = base_path("lanes/$lane");
        $snake = str_replace('-', '_', $name);
        $go = $kind === 'go';
        $file = self::file($name, $kind);
        $main = $go ? 'main.go' : 'src/main.rs';
        $at = "lanes/$lane/";

        // the lane serves a path prefix: /a/b/* is "/a/b/", an exact path is itself
        if (substr_count($path, '*') > 1 || (str_contains($path, '*') && ! str_ends_with($path, '/*'))) {
            $r['refuse'] = "The lane code for $name serves a path or a /prefix/*, and $path is neither. Pass --route=/something/*.";

            return $r;
        }
        $prefix = rtrim($path, '*');

        if (! empty($spec['starter']) && ! is_file($dir.($go ? '/laneshift.go' : '/src/laneshift.rs'))) {
            $r['refuse'] = "$name reads flags through the helpers `laneshift:make:lane` puts in ".($go ? 'laneshift.go' : 'src/laneshift.rs').", and lanes/$lane has none. Make a lane with `php artisan laneshift:make:lane $kind <name>` and use --lane=<name>.";

            return $r;
        }
        // Go's mux panics at start on a pattern that is registered twice, and a Rust arm would hide the other
        foreach (glob($dir.($go ? '/*.go' : '/src/*.rs')) ?: [] as $other) {
            if (str_ends_with($other, $file) || str_ends_with($other, '_test.go') || str_ends_with($other, 'models.go') || str_ends_with($other, 'models.rs')) {
                continue;
            }
            if (str_contains((string) file_get_contents($other), '"'.$prefix.'"')) {
                $r['refuse'] = str_replace($dir.'/', $at, $other)." already answers $prefix, and a second handler there would ".($go ? 'crash the lane at start' : 'be hidden by it').". Pass another --route=, or remove that handler.";

                return $r;
            }
        }

        // ---- the feature file ----
        $new = str_replace('__PREFIX__', $prefix, self::stub($name, $kind));
        $new = rtrim($new)."\n";
        $have = is_file("$dir/$file") ? file_get_contents("$dir/$file") : null;
        $wrote = false;
        if ($have !== null && $have !== $new && ! $force && ! str_contains($have, '"'.$prefix.'"')) {
            $r['refuse'] = "$at$file is already there and does not answer $prefix, so a route for it would have no handler. --force rewrites the file for $path and moves the route.";

            return $r;
        }
        if ($have === $new) {
            $r['notes'][] = "$at$file is already there; left as it is.";
        } elseif ($have !== null && ! $force) {
            $r['notes'][] = "$at$file is not what this command writes (you changed it, or it came from another --route); left as it is. --force overwrites it.";
        } else {
            $r['writes'][$file] = $new;
            $r['show'][$file] = $new;
            $wrote = true;
            $r['changes'][] = $at.$file.($have === null ? ': new file ('.substr_count($new, "\n").' lines)' : ': overwrite (--force)');
            $r['undo'][] = "delete $at$file";
        }

        // ---- the registration lines in the lane's main file ----
        $src = is_file("$dir/$main") ? file_get_contents("$dir/$main") : null;
        $studly = Str::studly($name);
        // the oldest `laneshift:install` Rust lane handles requests in a loop inside main: `return` would end the lane
        $loop = $src !== null && ! str_contains($src, 'fn handle(');
        $edits = $go
            ? [['present' => "feature$studly(mux, handler)", 'line' => "handler = feature$studly(mux, handler)", 'marker' => '// laneshift:features']]
            : [['present' => "mod feature_$snake;", 'line' => "mod feature_$snake;", 'marker' => '// laneshift:features:mods', 'where' => 'with the other `mod` lines at the top'],
                ['present' => "feature_$snake::serve(", 'line' => "if feature_$snake::serve(&mut stream, &req, &path) { ".($loop ? 'continue' : 'return').'; }', 'marker' => '// laneshift:features:calls',
                    'where' => $loop ? 'in the request loop, after `let path = ...`' : 'in `handle`, after `path` is read and before the response is chosen']];
        $wired = $src !== null;
        foreach ($edits as $e) {
            if ($src === null) {
                $r['notes'][] = "{$at}$main not found, so nothing was registered. Add by hand: {$e['line']}";
            } elseif (str_contains($src, $e['present'])) {
                $r['notes'][] = "$at$main already registers it.";
            } elseif (preg_match('/^([ \t]*)'.preg_quote($e['marker'], '/').'(?![:\w-])/m', $src, $m, PREG_OFFSET_CAPTURE)) {
                $src = substr_replace($src, $m[1][0].$e['line']."\n", $m[0][1], 0);
                $r['writes'][$main] = $src;
                $r['changes'][] = "$at$main: add `{$e['line']}` above the `{$e['marker']}` line";
                $r['undo'][] = "delete the `{$e['line']}` line from $at$main";
            } else {
                $wired = false;
                $m = $go ? self::goByHand($src, $e) : ['insert' => "{$e['line']}\n{$e['marker']}", 'replace' => null, 'where' => $e['where']];
                $r['manual'][] = ['insert' => $m['insert'], 'replace' => $m['replace']];
                $r['notes'][] = "$at$main has no `{$e['marker']}` line (this lane was made before `laneshift:add` could write code). Add these lines {$m['where']} (the comment lets the next `add` do it for you):\n      "
                    .str_replace("\n", "\n      ", $m['insert']).($m['replace'] ? "\n    and change `{$m['replace'][0]}` to `{$m['replace'][1]}`" : '');
            }
        }

        // ---- the dependencies ----
        if (! $go) {
            self::rustDependency($r, $dir, $at, $new);
        } elseif (! empty($spec['lib'])) {
            self::goDependency($r, $dir, $at, $lane, $wrote, $tidy);
        }
        $r['written'] = $wrote || is_file("$dir/$file");
        $r['ready'] = $wired && $r['written'];

        return $r;
    }

    /** The feature file's name inside a lane. */
    public static function file(string $name, string $kind): string
    {
        $snake = str_replace('-', '_', $name);

        return $kind === 'go' ? "feature_$snake.go" : "src/feature_$snake.rs";
    }

    private static function stub(string $name, string $kind): string
    {
        return (string) file_get_contents(dirname(__DIR__)."/stubs/lane/$kind/features/$name.".($kind === 'go' ? 'go' : 'rs').'.stub');
    }

    /** The path (or /prefix/*) the lane's existing feature file answers, or null when there is none or it cannot be told. */
    public static function servedPath(string $name, string $lane, string $kind): ?string
    {
        $file = base_path("lanes/$lane/".self::file($name, $kind));
        if (! is_file($file)) {
            return null;
        }
        $have = (string) file_get_contents($file);
        foreach (explode("\n", self::stub($name, $kind)) as $line) {
            if (str_contains($line, '"__PREFIX__"') && preg_match('#'.str_replace('__PREFIX__', '([^"]*)', preg_quote(trim($line), '#')).'#', $have, $m)) {
                return str_ends_with($m[1], '/') ? $m[1].'*' : $m[1];
            }
        }

        return null;
    }

    /** What to paste into a Go main.go that has no marker: the lines, and the handler to pass to ListenAndServe. */
    private static function goByHand(string $src, array $e): array
    {
        $lines = [];
        $replace = null;
        if (! str_contains($src, 'var handler http.Handler')) {
            str_contains($src, 'mux :=') || $lines[] = 'mux := http.DefaultServeMux';
            $lines[] = 'var handler http.Handler = mux';
            $replace = str_contains($src, 'maintenance(cfg, mux)') ? ['maintenance(cfg, mux)', 'maintenance(cfg, handler)'] : ['host+":"+port, nil)', 'host+":"+port, handler)'];
        }

        return ['insert' => implode("\n", [...$lines, $e['line'], $e['marker']]), 'replace' => $replace,
            'where' => 'in `main`, above the `log.Printf` before `http.ListenAndServe`'];
    }

    private static function goDependency(array &$r, string $dir, string $at, string $lane, bool $wrote, bool $tidy): void
    {
        $v = self::version();
        $mod = is_file("$dir/go.mod") ? file_get_contents("$dir/go.mod") : '';
        if (! preg_match('/^module\s/m', $mod)) {
            $r['notes'][] = "{$at}go.mod has no module line, so the dependency was not added. In {$at} run: go get ".self::GO_MODULE.($v ? "@v$v" : '');

            return;
        }
        $changed = false;
        if (! str_contains($mod, self::GO_MODULE)) {
            if (! $v) {
                $r['notes'][] = "Could not tell which laneshift version is installed, so the dependency was not added. In {$at} run: go get ".self::GO_MODULE;

                return;
            }
            $r['writes']['go.mod'] = rtrim($mod)."\n\nrequire ".self::GO_MODULE." v$v\n";
            $r['changes'][] = "{$at}go.mod: add `require ".self::GO_MODULE." v$v`";
            $r['undo'][] = "delete that require line from {$at}go.mod (and run `go mod tidy` there if no other file imports it)";
            $changed = true;
        }
        $sum = is_file("$dir/go.sum") ? (string) file_get_contents("$dir/go.sum") : '';
        if ($tidy && ($changed || ($wrote && ! str_contains($sum, self::GO_MODULE)))) {
            $r['tidy'] = true;
            $r['changes'][] = "run `go mod tidy` in {$at} (fetches the module and writes go.sum; needs network)";
        } elseif (! $tidy && ($changed || ! str_contains($sum, self::GO_MODULE))) {
            $r['notes'][] = "The lane does not build until go.sum has the module. Run: cd lanes/$lane && go mod tidy";
        }
    }

    /** Adds the crates the generated file $code names and the lane's Cargo.toml does not have yet. */
    private static function rustDependency(array &$r, string $dir, string $at, string $code): void
    {
        $toml = is_file("$dir/Cargo.toml") ? file_get_contents("$dir/Cargo.toml") : '';
        $has = fn (string $crate) => (bool) preg_match('/^('.$crate.'\s*[=.]|\[dependencies\.'.$crate.'\])/m', $toml);
        $v = self::version();
        $want = [];
        // the lane has `mod laneshift;`, so the crate is renamed to stay unambiguous
        if (str_contains($code, 'laneshift_lib') && ! $has('laneshift_lib')) {
            if (preg_match('/^(laneshift\s*[=.]|\[dependencies\.laneshift\])|package\s*=\s*"laneshift"/m', $toml)) {
                $r['notes'][] = "{$at}Cargo.toml already depends on the laneshift crate; left as it is. The generated file imports it as `laneshift_lib`: rename yours to that (package = \"laneshift\") or edit the `use laneshift_lib::` lines.";
            } elseif (! $v) {
                $r['notes'][] = "Could not tell which laneshift version is installed, so the crate was not added to {$at}Cargo.toml.";
            } else {
                $want['laneshift_lib'] = "laneshift_lib = { package = \"laneshift\", version = \"$v\" }";
            }
        }
        foreach ([
            'serde_json' => 'serde_json = { version = "1", features = ["preserve_order"] }',
            'tokio' => 'tokio = { version = "1", features = ["rt-multi-thread"] }',
            'http' => 'http = "1"',
        ] as $crate => $line) {
            if (preg_match('/\b'.$crate.'::/', $code) && ! $has($crate)) {
                $want[$crate] = $line;
            }
        }
        if (! $want) {
            return;
        }
        if (! preg_match('/^\[dependencies\][ \t]*(#[^\n]*)?\R/m', $toml, $m, PREG_OFFSET_CAPTURE)) {
            $r['notes'][] = "{$at}Cargo.toml has no [dependencies] section, so the dependencies were not added. Add: ".implode(', ', $want);

            return;
        }
        $at0 = $m[0][1] + strlen($m[0][0]);
        $r['writes']['Cargo.toml'] = substr($toml, 0, $at0).implode("\n", $want)."\n".substr($toml, $at0);
        $r['changes'][] = "{$at}Cargo.toml: add under [dependencies]: ".implode('; ', array_keys($want));
        $r['undo'][] = 'delete '.implode(', ', array_keys($want))." from [dependencies] in {$at}Cargo.toml (keep any your other files use)";
    }

    /** The installed laneshift version as x.y.z: Composer's when it is a release, else the crate's in the package; '' when neither says. */
    public static function version(): string
    {
        $v = class_exists(InstalledVersions::class) && InstalledVersions::isInstalled('dply-io/laneshift') ? (string) InstalledVersions::getPrettyVersion('dply-io/laneshift') : '';
        if (preg_match('/^v?(\d+\.\d+\.\d+)$/', $v, $m)) {
            return $m[1];
        }
        $toml = dirname(__DIR__).'/crates/laneshift/Cargo.toml';

        return is_file($toml) && preg_match('/^version\s*=\s*"(\d+\.\d+\.\d+)"/m', (string) file_get_contents($toml), $m) ? $m[1] : '';
    }
}
