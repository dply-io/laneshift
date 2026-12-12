<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\Dev\Supervisor;
use Laneshift\Maintenance;
use Laneshift\RouteMap;

class DevCommand extends Command
{
    protected $signature = 'laneshift:dev {--no-serve : Do not start `php artisan serve`} {--no-proxy : Do not start the proxy}';

    protected $description = 'Run artisan serve, the lane services and the proxy with one multiplexed log';

    public function handle(RouteMap $map): int
    {
        if ($errors = $map->validate()) {
            array_map(fn ($e) => $this->error($e), $errors);

            return self::FAILURE;
        }
        $cfg = config('laneshift');
        $config = ExportConfigCommand::defaultPath();
        ExportConfigCommand::write($map, $config);

        $php = parse_url($map->phpUrl());
        $listen = $cfg['proxy']['listen'];
        $sup = new Supervisor(fn ($l) => $this->line($l));

        if (! $this->option('no-serve')) {
            $sup->add('php', sprintf('%s artisan serve --host=%s --port=%d', escapeshellarg(PHP_BINARY),
                $php['host'], $php['port'] ?? 8000), base_path());
        }
        $used = array_unique(array_column($map->routes(), 'lane'));
        foreach ($cfg['dev']['lanes'] ?? [] as $name => $d) {
            if (! in_array($name, $used, true) || ! isset($map->lanes()[$name])) {
                continue;
            }
            $sup->add($name, $d['command'], $d['cwd'] ?? base_path(), [
                'PORT' => (string) (parse_url($map->lanes()[$name]['url'], PHP_URL_PORT) ?: 80),
                'LANESHIFT_CONFIG' => $config, 'LANESHIFT_LANE' => $name,
                // lanes run from their own cwd, so the relative default would miss `artisan down`
                'LANESHIFT_DOWN_FILE' => Maintenance::file(),
            ]);
        }
        if (! $this->option('no-proxy') && ! empty($cfg['dev']['proxy']['command'])) {
            $cmd = strtr($cfg['dev']['proxy']['command'], [
                '{config}' => escapeshellarg($config), '{listen}' => escapeshellarg($listen), '{php}' => escapeshellarg($map->phpUrl()),
            ]);
            $sup->add('proxy', $cmd, $cfg['dev']['proxy']['cwd'] ?? base_path());
        }

        if (function_exists('pcntl_async_signals')) {
            pcntl_async_signals(true);
            foreach ([SIGINT, SIGTERM] as $sig) {
                pcntl_signal($sig, fn () => $sup->stop());
            }
        }
        $this->info("laneshift dev: http://$listen (Ctrl-C to stop)");
        $codes = $sup->run();

        return in_array(true, array_map(fn ($c) => $c > 0 && $c < 128, $codes), true) ? self::FAILURE : self::SUCCESS;
    }
}
