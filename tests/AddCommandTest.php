<?php

use Laneshift\Features;

function addClean(): void
{
    exec('rm -rf '.escapeshellarg(base_path('lanes')).' '.escapeshellarg(config_path('laneshift.php')).' '.escapeshellarg(base_path('.env')));
}

function addPublish(): void
{
    @mkdir(config_path(), 0775, true);
    copy(dirname(__DIR__).'/config/laneshift.php', config_path('laneshift.php'));
}

function addLane(string $name, string $kind): void
{
    @mkdir(base_path("lanes/$name"), 0775, true);
    file_put_contents(base_path("lanes/$name/".($kind === 'rust' ? 'Cargo.toml' : 'go.mod')), '');
}

beforeEach(fn () => addClean());
afterEach(fn () => addClean());

it('lists every feature with whether it is set up here', function () {
    $this->artisan('laneshift:add')->expectsOutputToContain('response-cache')->expectsOutputToContain('steps only')->assertSuccessful();
    // every docs page under docs/features is a feature
    foreach (glob(dirname(__DIR__).'/docs/features/*.md') as $page) {
        $slug = basename($page, '.md');
        if ($slug !== 'add') {
            expect(Features::all())->toHaveKey($slug);
        }
    }
});

it('points every feature at a docs page and heading that exist', function () {
    foreach (Features::all() as $name => $f) {
        [$slug, $anchor] = array_pad(explode('#', $f['page']), 2, null);
        $src = file_get_contents(dirname(__DIR__)."/docs/features/$slug.md");
        $anchor && expect(preg_match('/^#{2,5} '.preg_quote(ucfirst(str_replace('-', ' ', $anchor)), '/').'\b/mi', $src))->toBe(1, "$name: #$anchor");
    }
});

it('dry run prints the change and writes nothing', function () {
    addPublish();
    addLane('rust', 'rust');
    file_put_contents(base_path('.env'), "APP_NAME=x\n");
    $before = file_get_contents(config_path('laneshift.php'));
    $this->artisan('laneshift:add canary --dry-run')
        ->expectsOutputToContain('Would change')->expectsOutputToContain('CACHE_STORE=redis')->expectsOutputToContain("'canary'")
        ->expectsOutputToContain('Undo:')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toBe($before)
        ->and(file_get_contents(base_path('.env')))->toBe("APP_NAME=x\n")
        ->and(file_exists(storage_path('laneshift/config.json')))->toBeFalse();
});

it('applies a route and an env key, then is idempotent', function () {
    addPublish();
    addLane('rust', 'rust');
    file_put_contents(base_path('.env'), "APP_NAME=x\n");
    $this->artisan('laneshift:add rate-limit')->expectsOutputToContain('Changed:')->expectsOutputToContain('Undo:')->assertSuccessful();
    $cfg = file_get_contents(config_path('laneshift.php'));
    expect($cfg)->toContain("['path' => '/lane-demo/rate-limit/*', 'lane' => 'rust']")
        ->and(file_exists(storage_path('laneshift/config.json')))->toBeTrue();
    $this->artisan('laneshift:add rate-limit')->expectsOutputToContain('already in config/laneshift.php')->assertSuccessful();
    expect(substr_count(file_get_contents(config_path('laneshift.php')), '/lane-demo/rate-limit/*'))->toBe(1);

    $this->artisan('laneshift:add response-cache')->assertSuccessful();
    $this->artisan('laneshift:add response-cache')->expectsOutputToContain('.env already has CACHE_STORE=redis')->assertSuccessful();
    expect(substr_count(file_get_contents(base_path('.env')), 'CACHE_STORE'))->toBe(1)
        ->and(file_get_contents(config_path('laneshift.php')))->toContain("'cache' => ['ttl' => 60, 'tags' => ['demo']]");
});

it('keeps the user\'s own config and .env values', function () {
    addPublish();
    addLane('go', 'go');
    file_put_contents(config_path('laneshift.php'), str_replace("'routes' => [\n", "'routes' => [\n        ['path' => '/lane-demo/sessions/*', 'lane' => 'go', 'methods' => ['GET']],\n", file_get_contents(config_path('laneshift.php'))));
    file_put_contents(base_path('.env'), "CACHE_STORE=database\n");
    $cfg = file_get_contents(config_path('laneshift.php'));
    $this->artisan('laneshift:add sessions')->expectsOutputToContain('already in config/laneshift.php')->assertSuccessful();
    $this->artisan('laneshift:add fallback')->expectsOutputToContain('.env has CACHE_STORE=database')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toBe($cfg)
        ->and(file_get_contents(base_path('.env')))->toBe("CACHE_STORE=database\n");
    $this->artisan('laneshift:add fallback --force')->assertSuccessful();
    expect(file_get_contents(base_path('.env')))->toContain('CACHE_STORE=redis')->not->toContain('database');
});

it('uses --route and --lane, and a canary that RouteMap accepts', function () {
    addPublish();
    addLane('reports', 'go');
    $this->artisan('laneshift:add shadow --lane=reports --route=/reports/*')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toContain("['path' => '/reports/*', 'lane' => 'go', 'shadow' => true]");
    $this->artisan('laneshift:add canary --lane=reports')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toContain("'canary' => ['percent' => 10, 'lane' => 'go', 'sticky' => 'session']");
});

it('pins a page for livewire only when told which', function () {
    addPublish();
    $this->artisan('laneshift:add livewire')->expectsOutputToContain('pass --route=')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->not->toContain("'pins'");
    $this->artisan('laneshift:add livewire --route=/dashboard')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toContain("'pins' => ['/dashboard']");
    $this->artisan('laneshift:add livewire --route=/dashboard')->expectsOutputToContain('already pinned')->assertSuccessful();
});

it('skips with a pointer to install when there is no lane or config', function () {
    $this->artisan('laneshift:add sessions')->expectsOutputToContain('laneshift:install')->assertSuccessful();
    addPublish();
    $this->artisan('laneshift:add sessions')->expectsOutputToContain('No lane project yet')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->not->toContain('lane-demo');
});

it('prints the steps for a feature with nothing to generate', function () {
    $this->artisan('laneshift:add doctor')->expectsOutputToContain('Nothing is generated')->expectsOutputToContain('Do by hand:')->expectsOutputToContain('nothing to undo')->assertSuccessful();
});

it('make-lane installs the config and starter lanes once', function () {
    $this->artisan('laneshift:add make-lane')->assertSuccessful();
    expect(file_exists(config_path('laneshift.php')))->toBeTrue()->and(file_exists(base_path('lanes/rust/Cargo.toml')))->toBeTrue();
    $this->artisan('laneshift:add make-lane')->expectsOutputToContain('already here')->assertSuccessful();
});

it('rejects a bad feature, lane or route', function () {
    $this->artisan('laneshift:add nope')->assertFailed();
    $this->artisan('laneshift:add cache --lane=Bad_Name')->assertFailed();
    $this->artisan('laneshift:add cache --lane=ghost')->assertFailed();
    $this->artisan('laneshift:add route-map --route=/a\'b')->assertFailed();
});

// ---- lane code: the feature file, its registration line, the dependency ----

/** Features that write lane code, and the stub file name each one uses. */
const ADD_CODE = ['rate-limit', 'sessions', 'cache', 'signed-urls', 'validation', 'streaming', 'tracing', 'flags-maintenance'];

function addFile(string $kind, string $feature): string
{
    $snake = str_replace('-', '_', $feature);

    return $kind === 'go' ? "feature_$snake.go" : "src/feature_$snake.rs";
}

function addTree(string $lane): array
{
    $out = [];
    foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator(base_path("lanes/$lane"), FilesystemIterator::SKIP_DOTS)) as $f) {
        $out[substr($f->getPathname(), strlen(base_path("lanes/$lane/")))] = file_get_contents($f->getPathname());
    }
    ksort($out);

    return $out;
}

dataset('lane kinds', ['go', 'rust']);

it('writes the feature file, registers it at the marker, adds the dependency, and a second run changes nothing', function (string $kind) {
    addPublish();
    $this->artisan("laneshift:make:lane $kind reports --route=/reports/*")->assertSuccessful();
    $this->artisan('laneshift:add rate-limit --lane=reports --no-tidy')->expectsOutputToContain('Changed:')->expectsOutputToContain('Undo:')->assertSuccessful();

    $file = addFile($kind, 'rate-limit');
    $main = file_get_contents(base_path($kind === 'go' ? 'lanes/reports/main.go' : 'lanes/reports/src/main.rs'));
    $dep = file_get_contents(base_path($kind === 'go' ? 'lanes/reports/go.mod' : 'lanes/reports/Cargo.toml'));
    expect(file_get_contents(base_path("lanes/reports/$file")))->toContain('"/lane-demo/rate-limit/"')->not->toContain('__PREFIX__');
    if ($kind === 'go') {
        expect($main)->toContain("\thandler = featureRateLimit(mux, handler)\n\t// laneshift:features")
            ->and($dep)->toContain('require github.com/dply-io/laneshift/go v'.Laneshift\LaneFeature::version());
    } else {
        expect($main)->toContain("mod feature_rate_limit;\n// laneshift:features:mods")
            ->toContain("    if feature_rate_limit::serve(&mut stream, &req, &path) { return; }\n    // laneshift:features:calls")
            ->and($dep)->toContain('laneshift_lib = { package = "laneshift", version = "'.Laneshift\LaneFeature::version().'" }', 'tokio =')
            ->not->toContain('http = "1"'); // only what the file names
    }
    expect(file_get_contents(config_path('laneshift.php')))->toContain("'/lane-demo/rate-limit/*'");

    $before = addTree('reports');
    $cfg = file_get_contents(config_path('laneshift.php'));
    $this->artisan('laneshift:add rate-limit --lane=reports --no-tidy')->expectsOutputToContain('Nothing changed.')->assertSuccessful();
    expect(addTree('reports'))->toBe($before)->and(file_get_contents(config_path('laneshift.php')))->toBe($cfg);
})->with('lane kinds');

it('registers several features in one lane without touching the dependency twice', function (string $kind) {
    addPublish();
    $this->artisan("laneshift:make:lane $kind reports --route=/reports/*")->assertSuccessful();
    foreach (ADD_CODE as $feature) {
        $this->artisan("laneshift:add $feature --lane=reports --no-tidy")->assertSuccessful();
        expect(file_exists(base_path("lanes/reports/".addFile($kind, $feature))))->toBeTrue($feature);
    }
    $dep = file_get_contents(base_path($kind === 'go' ? 'lanes/reports/go.mod' : 'lanes/reports/Cargo.toml'));
    expect(substr_count($dep, $kind === 'go' ? 'dply-io/laneshift/go' : 'laneshift_lib'))->toBe(1)
        ->and(substr_count(file_get_contents(base_path($kind === 'go' ? 'lanes/reports/main.go' : 'lanes/reports/src/main.rs')), $kind === 'go' ? 'handler = feature' : '::serve(&mut stream'))->toBe(count(ADD_CODE));
})->with('lane kinds');

it('dry run prints every file and edit and writes nothing', function (string $kind) {
    addPublish();
    $this->artisan("laneshift:make:lane $kind reports --route=/reports/*")->assertSuccessful();
    $before = addTree('reports');
    $cfg = file_get_contents(config_path('laneshift.php'));
    $this->artisan('laneshift:add signed-urls --lane=reports --dry-run')
        ->expectsOutputToContain('# --- lanes/reports/'.addFile($kind, 'signed-urls'))
        ->expectsOutputToContain('Would change:')->expectsOutputToContain($kind === 'go' ? 'go mod tidy' : 'Cargo.toml')->expectsOutputToContain('Undo:')
        ->assertSuccessful();
    expect(addTree('reports'))->toBe($before)->and(file_get_contents(config_path('laneshift.php')))->toBe($cfg);
})->with('lane kinds');

it('never overwrites a lane file you changed, unless --force', function (string $kind) {
    addPublish();
    $this->artisan("laneshift:make:lane $kind reports --route=/reports/*")->assertSuccessful();
    $this->artisan('laneshift:add streaming --lane=reports')->assertSuccessful();
    $path = base_path('lanes/reports/'.addFile($kind, 'streaming'));
    file_put_contents($path, file_get_contents($path)."\n// mine\n");
    $this->artisan('laneshift:add streaming --lane=reports')->expectsOutputToContain('left as it is. --force overwrites it')->assertSuccessful();
    expect(file_get_contents($path))->toContain('// mine');
    $this->artisan('laneshift:add streaming --lane=reports --force')->assertSuccessful();
    expect(file_get_contents($path))->not->toContain('// mine');
})->with('lane kinds');

it('prints the exact line when the lane has no marker, and still writes the file', function (string $kind) {
    addPublish();
    $this->artisan("laneshift:make:lane $kind reports --route=/reports/*")->assertSuccessful();
    $main = base_path($kind === 'go' ? 'lanes/reports/main.go' : 'lanes/reports/src/main.rs');
    file_put_contents($main, preg_replace('#^.*laneshift:features.*\n#m', '', file_get_contents($main)));
    $before = file_get_contents($main);
    $line = $kind === 'go' ? 'handler = featureStreaming(mux, handler)' : 'if feature_streaming::serve(&mut stream, &req, &path) { return; }';
    $this->artisan('laneshift:add streaming --lane=reports')->expectsOutputToContain($line)->assertSuccessful();
    expect(file_exists(base_path('lanes/reports/'.addFile($kind, 'streaming'))))->toBeTrue()->and(file_get_contents($main))->toBe($before);
})->with('lane kinds');

it('leaves a laneshift dependency the lane already has', function () {
    addPublish();
    $this->artisan('laneshift:make:lane go reports --route=/reports/*')->assertSuccessful();
    file_put_contents(base_path('lanes/reports/go.mod'), file_get_contents(base_path('lanes/reports/go.mod'))."\nrequire github.com/dply-io/laneshift/go v0.1.0\n");
    $this->artisan('laneshift:add cache --lane=reports --no-tidy')->assertSuccessful();
    expect(file_get_contents(base_path('lanes/reports/go.mod')))->toContain('v0.1.0')->and(substr_count(file_get_contents(base_path('lanes/reports/go.mod')), 'dply-io/laneshift/go'))->toBe(1);
    $this->artisan('laneshift:make:lane rust other --route=/other/*')->assertSuccessful();
    file_put_contents(base_path('lanes/other/Cargo.toml'), str_replace('[dependencies]', "[dependencies]\nlaneshift_lib = { package = \"laneshift\", version = \"0.1\" }", file_get_contents(base_path('lanes/other/Cargo.toml'))));
    $this->artisan('laneshift:add cache --lane=other')->assertSuccessful();
    expect(substr_count(file_get_contents(base_path('lanes/other/Cargo.toml')), 'laneshift_lib'))->toBe(1)->and(file_get_contents(base_path('lanes/other/Cargo.toml')))->toContain('"0.1"');
});

it('skips a route the lane already answers, and a flag feature in a lane without flag helpers', function () {
    addPublish();
    $this->artisan('laneshift:make:lane go reports --route=/reports/*')->assertSuccessful();
    $this->artisan('laneshift:add streaming --lane=reports --route=/reports/*')->expectsOutputToContain('already answers /reports/')->assertFailed();
    expect(file_exists(base_path('lanes/reports/feature_streaming.go')))->toBeFalse();

    $this->artisan('laneshift:install')->assertSuccessful();
    $cfg = file_get_contents(config_path('laneshift.php'));
    foreach (['rust', 'go'] as $lane) {
        $this->artisan("laneshift:add flags-maintenance --lane=$lane")->expectsOutputToContain('laneshift:make:lane')->assertFailed();
    }
    expect(file_get_contents(config_path('laneshift.php')))->toBe($cfg)->and(file_exists(base_path('lanes/go/feature_flags_maintenance.go')))->toBeFalse();
    $this->artisan('laneshift:add streaming --lane=go --no-tidy')->assertSuccessful();
    expect(file_get_contents(base_path('lanes/go/main.go')))->toContain('handler = featureStreaming(mux, handler)');
    $this->artisan('laneshift:add streaming --lane=rust --no-tidy')->assertSuccessful();
    expect(file_get_contents(base_path('lanes/rust/src/main.rs')))->toContain('feature_streaming::serve(&mut stream, &req, &path)');
});

it('does not crash on empty manifests, and says what to run instead', function () {
    addPublish();
    addLane('go', 'go');
    $this->artisan('laneshift:add cache --lane=go')->expectsOutputToContain('go.mod has no module line')->assertSuccessful();
    addLane('rust', 'rust');
    $this->artisan('laneshift:add cache --lane=rust')->expectsOutputToContain('no [dependencies] section')->assertSuccessful();
});

it('every feature that writes lane code has a stub for both languages, with real route prefixes', function () {
    foreach (ADD_CODE as $feature) {
        expect(Features::all()[$feature])->toHaveKeys(['code', 'route', 'try']);
        foreach (['go', 'rs'] as $ext) {
            $stub = dirname(__DIR__)."/stubs/lane/".($ext === 'go' ? 'go' : 'rust')."/features/$feature.$ext.stub";
            expect(file_get_contents($stub))->toContain('__PREFIX__', "laneshift:add $feature");
        }
    }
});

it('adds to the lane laneshift:dev runs, and asks when that does not say', function () {
    addPublish();
    $this->artisan('laneshift:make:lane rust reports')->assertSuccessful();
    config(['laneshift.dev.lanes.rust.cwd' => base_path('lanes/reports')]); // make:lane wrote this into the file
    addLane('rust', 'rust');
    $this->artisan('laneshift:add streaming --no-tidy')->expectsOutputToContain('Lane: lanes/reports (rust)')->assertSuccessful();
    expect(file_exists(base_path('lanes/reports/src/feature_streaming.rs')))->toBeTrue()->and(file_exists(base_path('lanes/rust/src/feature_streaming.rs')))->toBeFalse();

    config(['laneshift.dev.lanes.rust.cwd' => base_path('elsewhere'), 'laneshift.dev.lanes.go.cwd' => base_path('elsewhere')]);
    $this->artisan('laneshift:add cache')->expectsOutputToContain('--lane=reports (rust)')->assertFailed();
    expect(file_exists(base_path('lanes/reports/src/feature_cache.rs')))->toBeFalse();
});

it('says which lane serves a route the second lane was added for, and how to reach the second one', function (bool $started) {
    addPublish();
    $this->artisan('laneshift:install')->assertSuccessful();
    // laneshift:dev starts a lane only when a route points at it
    config(['laneshift.routes' => $started ? [['path' => '/go/*', 'lane' => 'go']] : []]);
    $this->artisan('laneshift:add rate-limit --no-tidy')->assertSuccessful();
    // one line of output satisfies one expectation only, so each branch asks for one piece of the note
    $run = $this->artisan('laneshift:add rate-limit --lane=go --no-tidy');
    $started
        ? $run->expectsOutputToContain('http://127.0.0.1:7002/lane-demo/rate-limit/x')
        : $run->expectsOutputToContain("until a route points at it, so first, change 'lane' => 'rust' to 'lane' => 'go'")->doesntExpectOutputToContain('127.0.0.1:7002');
    $run->assertSuccessful();
})->with([true, false]);

it('refuses a route the lane would not serve, and --force moves the route with the lane file', function (string $kind) {
    addPublish();
    $this->artisan("laneshift:make:lane $kind reports --route=/reports/*")->assertSuccessful();
    $this->artisan('laneshift:add streaming --lane=reports --no-tidy')->assertSuccessful();
    $cfg = file_get_contents(config_path('laneshift.php'));
    $tree = addTree('reports');
    $this->artisan('laneshift:add streaming --lane=reports --route=/other/*')->expectsOutputToContain('Nothing was written')->assertFailed();
    $this->artisan('laneshift:add cache --lane=reports --route=/x*')->expectsOutputToContain('Nothing was written')->assertFailed();
    expect(file_get_contents(config_path('laneshift.php')))->toBe($cfg)->and(addTree('reports'))->toBe($tree);

    $this->artisan('laneshift:add streaming --lane=reports --route=/other/* --force --no-tidy')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toContain("'/other/*'")->not->toContain('/lane-demo/streaming')
        ->and(file_get_contents(base_path('lanes/reports/'.addFile($kind, 'streaming'))))->toContain('"/other/"');
})->with('lane kinds');

it('says how to finish a Go lane added with --no-tidy, warns about database sessions, and only then about cwd', function () {
    addPublish();
    $this->artisan('laneshift:install')->assertSuccessful();
    $this->artisan('laneshift:add cache --lane=go --no-tidy')->expectsOutputToContain('cd lanes/go && go mod tidy')->doesntExpectOutputToContain('does not run lanes/go')->assertSuccessful();
    $this->artisan('laneshift:add sessions --lane=go --no-tidy')->expectsOutputToContain('var db *sql.DB')->assertSuccessful();
    $this->artisan('laneshift:add sessions --lane=rust')->expectsOutputToContain('DATABASE_URL')->assertSuccessful();
});

it('gives an old empty Rust manifest the crates the generated file names', function () {
    addPublish();
    $this->artisan('laneshift:install')->assertSuccessful();
    copy(__DIR__.'/Fixtures/old-lanes/rust-install.rs.stub', base_path('lanes/rust/src/main.rs'));
    file_put_contents(base_path('lanes/rust/Cargo.toml'), "[package]\nname = \"lane-rust\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[dependencies]\n");
    $this->artisan('laneshift:add validation --lane=rust')->expectsOutputToContain('has no `// laneshift:features:calls` line')->assertSuccessful();
    $toml = file_get_contents(base_path('lanes/rust/Cargo.toml'));
    expect($toml)->toContain('serde_json = ', 'laneshift_lib = ');
    $this->artisan('laneshift:add validation --lane=rust')->assertSuccessful();
    expect(file_get_contents(base_path('lanes/rust/Cargo.toml')))->toBe($toml);
});

it('builds REDIS_URL from the app Redis settings for the lanes', function (array $connection, ?string $url) {
    config(['database.redis.default' => $connection]);
    expect(Laneshift\ExportExtras::redisUrl())->toBe($url);
})->with([
    'host and port' => [['host' => '127.0.0.1', 'port' => '6390', 'database' => '0', 'password' => null], 'redis://127.0.0.1:6390/0'],
    'password and db' => [['host' => 'redis', 'port' => 6379, 'database' => 3, 'password' => 'p@ss:/word'], 'redis://:p%40ss%3A%2Fword@redis:6379/3'],
    'tls' => [['scheme' => 'tls', 'host' => 'r.example', 'username' => 'u', 'password' => 'p'], 'rediss://u:p@r.example:6379/0'],
    'url' => [['url' => 'redis://:s@10.0.0.1:6000/2', 'host' => '127.0.0.1', 'database' => '0'], 'redis://:s@10.0.0.1:6000/2'],
    'unix socket' => [['host' => '/tmp/redis.sock'], null],
    'no host' => [['database' => 0], null],
]);

// ---- the real thing: build what was generated ----
// Needs network for the published crate and module, so these only run with LANESHIFT_SLOW=1.

function addSlow(object $test, string $kind): void
{
    if (! getenv('LANESHIFT_SLOW') || ! shell_exec('which '.($kind === 'go' ? 'go' : 'cargo'))) {
        $test->markTestSkipped('set LANESHIFT_SLOW=1 (and have go / cargo) to build');
    }
}

/** A fresh config and one lane of this kind: `laneshift:install`'s, or one from `laneshift:make:lane`. Returns its name. */
function addFresh(object $test, string $kind, string $how): string
{
    addClean();
    addPublish();
    config(['laneshift.routes' => []]);
    if ($how === 'install') {
        $test->artisan('laneshift:install')->assertSuccessful()->run();

        return $kind;
    }
    $test->artisan("laneshift:make:lane $kind built --route=/built/*")->assertSuccessful()->run();

    return 'built';
}

function addBuild(string $kind, string $lane): void
{
    $d = escapeshellarg(base_path("lanes/$lane"));
    $cmd = $kind === 'go'
        ? "cd $d && go mod tidy 2>&1 && go vet ./... 2>&1 && test -z \"\$(gofmt -l .)\" && go build -o /dev/null . 2>&1"
        : "cd $d && CARGO_TARGET_DIR=".escapeshellarg(sys_get_temp_dir().'/laneshift-add-target').' cargo check 2>&1';
    $o = [];
    exec($cmd, $o, $c);
    expect($c)->toBe(0, "lanes/$lane\n".implode("\n", $o));
}

it('builds every supported feature, alone and all together', function (string $kind, string $how) {
    addSlow($this, $kind);
    // flags read through helpers only `make:lane` lanes have
    $features = $how === 'install' ? array_values(array_diff(ADD_CODE, ['flags-maintenance'])) : ADD_CODE;
    foreach ([...array_map(fn ($f) => [$f], $features), $features] as $set) {
        $lane = addFresh($this, $kind, $how);
        foreach ($set as $feature) {
            $this->artisan("laneshift:add $feature --lane=$lane --no-tidy")->assertSuccessful()->run();
            expect(file_exists(base_path("lanes/$lane/".addFile($kind, $feature))))->toBeTrue($feature);
        }
        addBuild($kind, $lane);
    }
})->with('lane kinds')->with(['install', 'make']);

it('prints lines that compile in a lane made before the markers', function (string $kind, string $how) {
    addSlow($this, $kind);
    $lane = addFresh($this, $kind, $how);
    $main = base_path("lanes/$lane/".($kind === 'go' ? 'main.go' : 'src/main.rs'));
    $old = file_get_contents(__DIR__."/Fixtures/old-lanes/$kind-$how.".($kind === 'go' ? 'go' : 'rs').'.stub');
    file_put_contents($main, $old);
    if ($kind === 'rust' && $how === 'install') {
        file_put_contents(base_path("lanes/$lane/Cargo.toml"), "[package]\nname = \"lane-rust\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[dependencies]\n");
    }
    $features = array_values(array_diff(ADD_CODE, ['flags-maintenance']));
    $this->artisan("laneshift:add $features[0] --lane=$lane --no-tidy")->assertSuccessful()->run();

    // paste what the command printed: the same plan, since it left main alone
    $manual = Laneshift\LaneFeature::plan($features[0], Features::all()[$features[0]]['code'], $lane, $kind, Features::all()[$features[0]]['route']['path'], false)['manual'];
    expect($manual)->not->toBeEmpty();
    $src = $old;
    foreach ($manual as $m) {
        $anchor = $kind === 'go' ? '/^\s*log\.Printf\(/m' : (str_starts_with($m['insert'], 'mod ') ? '/^fn main\(\)/m' : '/^\s*let path = .*\n/m');
        expect(preg_match($anchor, $src, $at, PREG_OFFSET_CAPTURE))->toBe(1);
        // the `let path` line stays above the calls, everything else goes above its anchor
        $pos = $at[0][1] + ($kind === 'rust' && ! str_starts_with($m['insert'], 'mod ') ? strlen($at[0][0]) : 0);
        $src = substr_replace($src, $m['insert']."\n", $pos, 0);
        $m['replace'] && $src = str_replace($m['replace'][0], $m['replace'][1], $src);
    }
    file_put_contents($main, $src);

    // with the markers pasted in, the rest register themselves
    foreach (array_slice($features, 1) as $feature) {
        $this->artisan("laneshift:add $feature --lane=$lane --no-tidy")->assertSuccessful()->run();
    }
    if ($kind === 'go') {
        exec('gofmt -w '.escapeshellarg($main)); // pasted lines are not indented
    }
    addBuild($kind, $lane);
})->with('lane kinds')->with(['install', 'make']);
