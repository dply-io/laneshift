<?php

namespace Laneshift\Commands;

use Composer\InstalledVersions;
use Illuminate\Console\Command;
use Laneshift\Compose\Generator;
use Laneshift\RouteMap;

class ComposeCommand extends Command
{
    protected $signature = 'laneshift:compose {--force : Overwrite existing files} {--stdout : Print instead of writing}';

    protected $description = 'Generate docker-compose and Dockerfiles for the php, rust, go lanes and the proxy';

    public function handle(RouteMap $map): int
    {
        if ($map->validate()) {
            $this->error('Invalid config; run laneshift:doctor');

            return self::FAILURE;
        }
        $lanes = [];
        foreach (['rust', 'go'] as $kind) { // the runtimes with a Dockerfile
            $cwd = config("laneshift.dev.lanes.$kind.cwd");
            $dir = $cwd ? ltrim(str_replace(base_path(), '', $cwd), '/') : "lanes/$kind";
            if (! isset($map->lanes()[$kind]) || ! is_dir(base_path($dir))) {
                $this->line("skip  $kind lane (no lane config or no $dir/ project; try `laneshift:make:lane $kind <name>`)");

                continue;
            }
            $bin = null;
            if ($kind === 'rust') {
                // cargo names the binary after [package] name (or the first [[bin]] name)
                $toml = @file_get_contents(base_path("$dir/Cargo.toml")) ?: '';
                if (! preg_match('/^name\s*=\s*"([^"]+)"/m', $toml, $m)) {
                    $this->error("$dir/Cargo.toml has no package name");

                    return self::FAILURE;
                }
                $bin = $m[1];
            }
            $lanes[$kind] = ['dir' => $dir, 'bin' => $bin];
        }
        $db = config('database.connections.'.config('database.default'), []);
        $sqlite = ($db['driver'] ?? '') === 'sqlite' && str_starts_with((string) $db['database'], base_path().'/')
            ? substr($db['database'], strlen(base_path()) + 1) : null;
        // the proxy built in the image is the released one that matches this package
        $installed = InstalledVersions::isInstalled('dply-io/laneshift') ? (string) InstalledVersions::getPrettyVersion('dply-io/laneshift') : '';
        $files = Generator::generate($map, $lanes, is_dir(base_path('proxy')), sqlite: $sqlite,
            reverb: InstalledVersions::isInstalled('laravel/reverb'),
            proxyVersion: preg_match('/^v?(\d+\.\d+\.\d+)$/', $installed, $v) ? "v$v[1]" : 'latest');
        foreach ($files as $path => $src) {
            if ($this->option('stdout')) {
                $this->line("# --- $path\n$src");

                continue;
            }
            if (file_exists(base_path($path)) && ! $this->option('force')) {
                $this->line("skip  $path (exists, use --force)");

                continue;
            }
            @mkdir(dirname(base_path($path)), 0775, true);
            file_put_contents(base_path($path), $src);
            $this->info("wrote $path");
        }
        // the port the compose file maps: ${LANESHIFT_PORT:-8080}
        $this->option('stdout') || $this->line('Next: `docker compose -f '.Generator::COMPOSE.' up --build` then open http://localhost:'.(env('LANESHIFT_PORT') ?: 8080));

        return self::SUCCESS;
    }
}
