<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\ExportExtras;
use Laneshift\RouteMap;
use RuntimeException;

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
        try {
            self::write($map, $path);
        } catch (RuntimeException $e) {
            $this->error($e->getMessage());

            return self::FAILURE;
        }
        $this->info("Wrote $path");

        return self::SUCCESS;
    }

    /** The one writer of config.json (export-config and dev), so doctor agrees with both. */
    public static function write(RouteMap $map, string $path): void
    {
        // before anything touches it: chmod 0600 on a directory makes everything in it unreachable
        if (file_exists($path) && ! is_file($path)) {
            throw new RuntimeException("Cannot write $path: it is not a file (--path takes a file name, such as config.json)");
        }
        @mkdir(dirname($path), 0775, true);
        // Keep the secrets out of git. Only our own directory: a '*' ignore next to a custom --path would hide its siblings.
        $ignore = dirname($path).'/.gitignore';
        if (dirname($path) === dirname(self::defaultPath()) && ! is_file($ignore)) {
            file_put_contents($ignore, "*\n!.gitignore\n");
        }
        // disks/broadcast carry secrets: owner-only file, created restrictive before anything is written.
        $json = ExportExtras::json($map);
        if (! @touch($path) || ! @chmod($path, 0600) || @file_put_contents($path, $json) === false) {
            throw new RuntimeException("Cannot write $path: ".(error_get_last()['message'] ?? 'permission denied'));
        }
    }

    public static function defaultPath(): string
    {
        return storage_path('laneshift/config.json');
    }
}
