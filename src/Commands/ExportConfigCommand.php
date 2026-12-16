<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\ExportExtras;
use Laneshift\RouteMap;

class ExportConfigCommand extends Command
{
    protected $signature = 'laneshift:export-config {--path= : Output file (default storage/laneshift/config.json)}';

    protected $description = 'Write the route map as JSON for the Rust/Go lanes and the proxy';

    public function handle(RouteMap $map): int
    {
        if ($errors = $map->validate()) {
            foreach ($errors as $e) {
                $this->error($e);
            }

            return self::FAILURE;
        }
        $path = $this->option('path') ?: self::defaultPath();
        self::write($map, $path);
        $this->info("Wrote $path");

        return self::SUCCESS;
    }

    /** The one writer of config.json (export-config and dev), so doctor agrees with both. */
    public static function write(RouteMap $map, string $path): void
    {
        @mkdir(dirname($path), 0775, true);
        // Keep the secrets out of git. Only our own directory: a '*' ignore next to a custom --path would hide its siblings.
        $ignore = dirname($path).'/.gitignore';
        if (dirname($path) === dirname(self::defaultPath()) && ! is_file($ignore)) {
            file_put_contents($ignore, "*\n!.gitignore\n");
        }
        // disks/broadcast carry secrets: owner-only file, created restrictive before anything is written.
        touch($path);
        chmod($path, 0600);
        file_put_contents($path, ExportExtras::json($map));
    }

    public static function defaultPath(): string
    {
        return storage_path('laneshift/config.json');
    }
}
