<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\Models\Generator;
use Laneshift\RouteMap;
use Symfony\Component\Console\Output\OutputInterface;

class MakeLaneCommand extends Command
{
    protected $signature = 'laneshift:make:lane {kind : rust|go} {name : project name, created at lanes/<name>}
        {--route= : Route glob the lane serves, e.g. /reports/* (default /<name>/*)}
        {--force : Overwrite existing files}
        {--dry-run : Print the files and the config wiring without writing anything}';

    protected $description = 'Scaffold a Rust or Go lane project wired to config, health route, maintenance mode, flags and models';

    public function handle(): int
    {
        [$kind, $name] = [$this->argument('kind'), $this->argument('name')];
        $route = $this->option('route') ?: "/$name/*";
        if (! in_array($kind, ['rust', 'go'], true)) {
            $this->error('kind must be rust or go');

            return self::FAILURE;
        }
        if (! preg_match('/^[a-z][a-z0-9_-]*$/', $name)) {
            $this->error('name must be lowercase letters, digits, - or _');

            return self::FAILURE;
        }
        // the route is written into PHP, Go and Rust string literals: no quotes, backslashes, `$` or braces
        if (! preg_match('#^/[A-Za-z0-9._~%!&()+,;=:@/-]*/\*$#D', $route)) {
            $this->error('--route must look like /reports/* (a path prefix ending in /*, without quotes, spaces, \\, $ or braces)');

            return self::FAILURE;
        }
        // models whose table is not migrated yet are skipped (laneshift:models can add them later)
        $classes = array_values(array_filter(ModelsCommand::discover(config('laneshift.models.paths', [])), function ($c) {
            try {
                $m = new $c;

                return $m->getConnection()->getSchemaBuilder()->hasTable($m->getTable());
            } catch (\Throwable) {
                return false;
            }
        }));
        $gen = new Generator($classes);
        $vars = [
            '__NAME__' => $name, '__SLUG__' => $name, '__ROUTE__' => $route, '__PREFIX__' => rtrim($route, '*'),
            '__MODELS_MOD__' => $classes && $kind === 'rust' ? 'mod models;' : '',
            '__MODELS_DEPS__' => $classes && $kind === 'rust'
                ? "serde = { version = \"1\", features = [\"derive\"] }\nchrono = \"0.4\"\nsqlx = { version = \"0.9\", default-features = false, features = [\"derive\"] }"
                    .(in_array(config('app.timezone'), ['', 'UTC', null], true) ? '' : "\nchrono-tz = \"0.10\"")
                : '',
        ];
        $stubs = dirname(__DIR__, 2).'/stubs/lane/'.$kind;
        $files = $kind === 'rust'
            ? ['Cargo.toml.stub' => 'Cargo.toml', 'src/main.rs.stub' => 'src/main.rs', 'src/laneshift.rs.stub' => 'src/laneshift.rs']
            : ['go.mod.stub' => 'go.mod', 'main.go.stub' => 'main.go', 'laneshift.go.stub' => 'laneshift.go'];
        $out = [];
        foreach ($files as $stub => $to) {
            $out[$to] = strtr(file_get_contents("$stubs/$stub"), $vars);
        }
        if ($kind === 'rust' && $classes) {
            $out['src/models.rs'] = $gen->rust();
        }
        if ($kind === 'go') {
            $out['models/models.go'] = $classes ? $gen->go('models') : "// Run `php artisan laneshift:models` to fill this in.\npackage models\n";
        }
        $dir = base_path("lanes/$name");
        foreach ($out as $to => $src) {
            $src = rtrim(preg_replace("/\n{3,}/", "\n\n", $src))."\n";
            if ($this->option('dry-run')) {
                $this->output->writeln("# --- lanes/$name/$to\n$src", OutputInterface::OUTPUT_RAW);

                continue;
            }
            if (file_exists("$dir/$to") && ! $this->option('force')) {
                $this->line("skip  lanes/$name/$to (exists)");

                continue;
            }
            @mkdir(dirname("$dir/$to"), 0775, true);
            file_put_contents("$dir/$to", $src);
            $this->info("wrote lanes/$name/$to");
        }
        if ($this->option('dry-run')) {
            $this->line("dry run: nothing written; config/laneshift.php would get routes[] = ['path' => '$route', 'lane' => '$kind'] and dev.lanes.$kind.cwd = lanes/$name");

            return self::SUCCESS;
        }
        $this->wireConfig($kind, $name, $route);
        $this->line('Models: '.($classes ? count($classes).' model(s) written' : 'none found; run `php artisan laneshift:models` later (it writes config laneshift.models.'.$kind.')'));
        $this->line("Next: `php artisan laneshift:export-config && php artisan laneshift:dev`, then GET ".rtrim($route, '*').'x and /__laneshift/health');

        if ($pins = \Laneshift\Livewire::pins()) {
            $clash = \Laneshift\Livewire::conflicts(new RouteMap(['routes' => [['path' => $route, 'lane' => $kind]]]), $pins);
            $this->line($clash ? '<comment>Livewire: '.$clash[0].'</comment>' : 'Livewire: this lane serves JSON/fragments for Livewire pages; Livewire routes stay on php (docs/features/livewire.md)');
        }

        return self::SUCCESS;
    }

    /** Adds the route and points dev.lanes.<kind>.cwd at the new project, when config/laneshift.php is the published default shape. */
    private function wireConfig(string $kind, string $name, string $route): void
    {
        $file = config_path('laneshift.php');
        $src = is_file($file) ? file_get_contents($file) : null;
        $entry = "['path' => '$route', 'lane' => '$kind']";
        // a commented-out example of the same route does not count
        $routed = $src !== null && preg_match('#^(?![ \t]*(?://|\#|\*)).*'.preg_quote("'path' => '$route'", '#').'#m', $src, $m, PREG_OFFSET_CAPTURE);
        if ($routed) {
            $line = substr_count($src, "\n", 0, $m[0][1]) + 1;
            $this->info("Route $route is already in config/laneshift.php (line $line), so nothing was added to routes. Make sure dev.lanes.$kind.cwd is base_path('lanes/$name') so laneshift:dev runs this project.");

            return;
        }
        if ($src === null || ! preg_match('/^\s*\'routes\' => \[\s*\n/m', $src)) {
            $this->warn("Wire it by hand in config/laneshift.php: routes[] = $entry; dev.lanes.$kind.cwd = base_path('lanes/$name')");

            return;
        }
        $src = preg_replace('/^(\s*\'routes\' => \[\s*\n)/m', "\$1        $entry,\n", $src, 1);
        $src = str_replace("base_path('lanes/$kind')", "base_path('lanes/$name')", $src);
        file_put_contents($file, $src);
        $this->info("wired config/laneshift.php: $entry, dev.lanes.$kind.cwd -> lanes/$name");
    }
}
