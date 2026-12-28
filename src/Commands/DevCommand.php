<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\Dev\Supervisor;
use Laneshift\ExportExtras;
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
        try {
            ExportConfigCommand::write($map, $config);
        } catch (\RuntimeException $e) {
            $this->error($e->getMessage());

            return self::FAILURE;
        }

        $php = parse_url($map->phpUrl());
        $listen = $cfg['proxy']['listen'];
        $sup = new Supervisor(fn ($l) => $this->line($l));

        // what the proxy waits for: an on-demand front sends the first request the moment the proxy listens
        $upstreams = [];
        $address = fn (string $url) => str_replace('0.0.0.0', '127.0.0.1', parse_url($url, PHP_URL_HOST)).':'.(parse_url($url, PHP_URL_PORT) ?: 80);
        if (! $this->option('no-serve')) {
            $upstreams['php'] = str_replace('0.0.0.0', '127.0.0.1', $php['host']).':'.($php['port'] ?? 8000);
            $sup->add('php', sprintf('%s artisan serve --host=%s --port=%d', escapeshellarg(PHP_BINARY),
                $php['host'], $php['port'] ?? 8000), base_path());
        }
        $used = $map->usedLanes();
        // lanes read REDIS_URL only; an app usually sets REDIS_HOST and friends. An exported REDIS_URL is inherited as is.
        $redis = env('REDIS_URL') ? [] : array_filter(['REDIS_URL' => ExportExtras::redisUrl()]);
        foreach ($cfg['dev']['lanes'] ?? [] as $name => $d) {
            if (! in_array($name, $used, true) || ! isset($map->lanes()[$name])) {
                continue;
            }
            $upstreams[$name] = $address($map->lanes()[$name]['url']);
            $port = (string) (parse_url($map->lanes()[$name]['url'], PHP_URL_PORT) ?: 80);
            $sup->add($name, $d['command'], $d['cwd'] ?? base_path(), [
                'PORT' => $port,
                // Laravel Rust and Laravel Go listen where these say, not on PORT
                'SERVER_HOST' => (string) parse_url($map->lanes()[$name]['url'], PHP_URL_HOST),
                'SERVER_PORT' => $port,
                'LANESHIFT_CONFIG' => $config, 'LANESHIFT_LANE' => $name,
                // lanes run from their own cwd, so the relative default would miss `artisan down`
                'LANESHIFT_DOWN_FILE' => Maintenance::file(),
            ] + $redis);
        }
        if (! $this->option('no-proxy') && ! empty($cfg['dev']['proxy']['command'])) {
            $cmd = strtr($cfg['dev']['proxy']['command'], [
                '{config}' => escapeshellarg($config), '{listen}' => escapeshellarg($listen), '{php}' => escapeshellarg($map->phpUrl()),
            ]);
            // local requests may use the console without a token; the proxy keeps it closed otherwise
            $sup->add('proxy', $cmd, $cfg['dev']['proxy']['cwd'] ?? base_path(), ['LANESHIFT_CONSOLE_LOCAL' => '1'], waitFor: $upstreams, timeout: (float) ($cfg['dev']['wait'] ?? 60));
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
