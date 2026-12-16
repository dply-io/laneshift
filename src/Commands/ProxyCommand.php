<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\Proxy\Generator;
use Laneshift\RouteMap;

class ProxyCommand extends Command
{
    protected $signature = 'laneshift:proxy {target=caddy : caddy|nginx|traefik|apache} {--write : Write to storage/laneshift/proxy/ instead of printing} {--https-host=* : Host name served through a TLS front (sends X-Forwarded-Proto https)}';

    protected $description = 'Generate Caddy/Nginx/Traefik/Apache rules from the route map';

    public function handle(RouteMap $map): int
    {
        if ($map->validate()) {
            $this->error('Invalid config; run laneshift:doctor');

            return self::FAILURE;
        }
        $target = $this->argument('target');
        if (! isset(Generator::FILES[$target])) {
            $this->error("Unknown target '$target' (caddy|nginx|traefik|apache)");

            return self::FAILURE;
        }
        $out = Generator::generate($target, $map, config('laneshift.proxy.listen'), $this->option('https-host'));
        if (! $this->option('write')) {
            $this->getOutput()->write($out);

            return self::SUCCESS;
        }
        $file = self::dir().'/'.Generator::FILES[$target];
        @mkdir(dirname($file), 0775, true);
        file_put_contents($file, $out);
        $this->info("Wrote $file");

        return self::SUCCESS;
    }

    public static function dir(): string
    {
        return storage_path('laneshift/proxy');
    }
}
