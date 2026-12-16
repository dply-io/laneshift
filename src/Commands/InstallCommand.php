<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Illuminate\Filesystem\Filesystem;

class InstallCommand extends Command
{
    protected $signature = 'laneshift:install {--force : Overwrite existing files}';

    protected $description = 'Publish config/laneshift.php and scaffold lanes/rust and lanes/go';

    public function handle(Filesystem $fs): int
    {
        $stubs = dirname(__DIR__, 2).'/stubs';
        $files = [
            dirname(__DIR__, 2).'/config/laneshift.php' => config_path('laneshift.php'),
            "$stubs/rust/Cargo.toml" => base_path('lanes/rust/Cargo.toml'),
            "$stubs/rust/src/main.rs" => base_path('lanes/rust/src/main.rs'),
            "$stubs/go/go.mod" => base_path('lanes/go/go.mod'),
            "$stubs/go/main.go" => base_path('lanes/go/main.go'),
        ];
        foreach ($files as $from => $to) {
            if ($fs->exists($to) && ! $this->option('force')) {
                $this->line("skip  $to (exists)");
                if ($to === config_path('laneshift.php') && ($missing = self::missingKeys(require $from, require $to))) {
                    $this->warn('      your config has no '.implode(', ', $missing).': copy them from vendor/dply-io/laneshift/config/laneshift.php');
                }

                continue;
            }
            $fs->ensureDirectoryExists(dirname($to));
            $fs->copy($from, $to);
            $this->info("wrote $to");
        }
        $fs->ensureDirectoryExists(storage_path('laneshift'));
        $this->line('Next: add routes to config/laneshift.php, then `php artisan laneshift:dev`.');

        return self::SUCCESS;
    }

    /** Dotted keys the package config has and the published one does not. Lists (routes, paths) are the app's own. */
    private static function missingKeys(array $package, array $published, string $prefix = ''): array
    {
        $missing = [];
        foreach ($package as $key => $value) {
            if (! array_key_exists($key, $published)) {
                $missing[] = $prefix.$key;
            } elseif (is_array($value) && is_array($published[$key]) && ! array_is_list($value)) {
                array_push($missing, ...self::missingKeys($value, $published[$key], "$prefix$key."));
            }
        }

        return $missing;
    }
}
