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
            ->and($dep)->toContain('laneshift_lib = { package = "laneshift", version = "'.Laneshift\LaneFeature::version().'" }', 'tokio =', 'http = "1"');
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
    $this->artisan('laneshift:add streaming --lane=reports --route=/reports/*')->expectsOutputToContain('already answers /reports/')->assertSuccessful();
    expect(file_exists(base_path('lanes/reports/feature_streaming.go')))->toBeFalse();

    $this->artisan('laneshift:install')->assertSuccessful();
    $this->artisan('laneshift:add flags-maintenance --lane=go')->expectsOutputToContain('laneshift:make:lane')->assertSuccessful();
    expect(file_exists(base_path('lanes/go/feature_flags_maintenance.go')))->toBeFalse();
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

// The real thing: every feature in one Go lane and one Rust lane, then `go build` / `cargo check`. Needs network for
// the published crate and module, so it only runs with LANESHIFT_SLOW=1 (as the other build tests do).
it('builds a lane with every supported feature added', function (string $kind) {
    if (! getenv('LANESHIFT_SLOW') || ! shell_exec('which '.($kind === 'go' ? 'go' : 'cargo'))) {
        $this->markTestSkipped('set LANESHIFT_SLOW=1 (and have go / cargo) to build');
    }
    addPublish();
    $this->artisan("laneshift:make:lane $kind built --route=/built/*")->assertSuccessful();
    foreach (ADD_CODE as $feature) {
        $this->artisan("laneshift:add $feature --lane=built --no-tidy")->assertSuccessful();
    }
    $d = base_path('lanes/built');
    $cmd = $kind === 'go'
        ? "cd $d && go mod tidy 2>&1 && go vet ./... 2>&1 && test -z \"\$(gofmt -l .)\" && go build -o /dev/null . 2>&1"
        : "cd $d && CARGO_TARGET_DIR=".sys_get_temp_dir().'/laneshift-add-target cargo check 2>&1';
    exec($cmd, $o, $c);
    expect($c)->toBe(0, implode("\n", $o));
})->with('lane kinds');
