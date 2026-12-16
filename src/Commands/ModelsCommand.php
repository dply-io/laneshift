<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Illuminate\Database\Eloquent\Model;
use Laneshift\Models\Generator;
use ReflectionClass;
use RuntimeException;

class ModelsCommand extends Command
{
    protected $signature = 'laneshift:models {--model=* : Model class(es) instead of scanning models.paths} {--stdout : Print instead of writing}';

    protected $description = 'Generate Rust and Go structs from Eloquent models and the DB schema';

    public function handle(): int
    {
        $classes = $this->option('model') ?: self::discover(config('laneshift.models.paths', []));
        if (! $classes) {
            $this->error('No Eloquent models found (set laneshift.models.paths or pass --model).');

            return self::FAILURE;
        }
        foreach ($classes as $class) {
            $why = match (true) {
                ! class_exists($class) => "Model class $class not found; pass the full class name, such as App\\Models\\User.",
                ! is_subclass_of($class, Model::class) || (new ReflectionClass($class))->isAbstract() => "$class is not an Eloquent model that can be created.",
                default => null,
            };
            if ($why) {
                $this->error($why);

                return self::FAILURE;
            }
        }
        $gen = new Generator($classes);
        try {
            $rust = $gen->rust();
            $go = $gen->go(config('laneshift.models.go_package', 'models'));
        } catch (RuntimeException $e) {
            $this->error($e->getMessage());

            return self::FAILURE;
        }
        if ($this->option('stdout')) {
            $this->line($rust);
            $this->line($go);

            return self::SUCCESS;
        }
        foreach ([config('laneshift.models.rust') => $rust, config('laneshift.models.go') => $go] as $path => $src) {
            @mkdir(dirname($path), 0775, true);
            file_put_contents($path, $src);
            $this->info("Wrote $path");
        }

        return self::SUCCESS;
    }

    /** @return class-string<Model>[] */
    public static function discover(array $paths): array
    {
        $found = [];
        foreach ($paths as $dir) {
            foreach (is_dir($dir) ? new \RecursiveIteratorIterator(new \RecursiveDirectoryIterator($dir)) : [] as $file) {
                if ($file->getExtension() !== 'php') {
                    continue;
                }
                $src = file_get_contents($file->getPathname());
                if (! preg_match('/^namespace\s+([^;]+);/m', $src, $ns) || ! preg_match('/^(?:final\s+|abstract\s+)?class\s+(\w+)/m', $src, $cl)) {
                    continue;
                }
                $class = $ns[1].'\\'.$cl[1];
                if (! class_exists($class) && ! (@include_once $file->getPathname()) && ! class_exists($class)) {
                    continue;
                }
                if (is_subclass_of($class, Model::class) && ! (new ReflectionClass($class))->isAbstract()) {
                    $found[] = $class;
                }
            }
        }
        sort($found);

        return $found;
    }
}
