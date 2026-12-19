<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use InvalidArgumentException;
use Laneshift\Canary;
use Laneshift\RouteMap;

class CanaryCommand extends Command
{
    protected $signature = 'laneshift:canary {action=list : list|set|promote|rollback} {route? : route path (e.g. /api/v2/*) or route key} {percent? : for set, 0-100}';

    protected $description = 'Show or change the live canary rollout of a route (state lives in Redis; the proxy reads it)';

    public function handle(RouteMap $map): int
    {
        if ($errors = $map->validate()) {
            array_map($this->error(...), $errors);

            return self::FAILURE;
        }
        $canary = new Canary($map);
        try {
            if ($this->argument('action') === 'list') {
                return $this->list($canary);
            }
            if (! in_array($a = $this->argument('action'), ['set', 'promote', 'rollback'], true) || ! $this->argument('route')) {
                throw new InvalidArgumentException('Usage: laneshift:canary list | set <route> <percent> | promote <route> | rollback <route>');
            }
            $r = $canary->find($this->argument('route'));
            if ($a === 'set') {
                $p = $this->argument('percent');
                if ($p === null || ! ctype_digit($p)) {
                    throw new InvalidArgumentException('percent must be an integer 0-100');
                }
                $canary->set($r, (int) $p);
            } else {
                $canary->{$a}($r);
            }
            $this->info("$a {$r['path']}: now ".$canary->effective($r).'% to '.$r['canary']['lane']);
        } catch (\Throwable $e) {
            $this->error($e->getMessage());

            return self::FAILURE;
        }

        return self::SUCCESS;
    }

    private function list(Canary $canary): int
    {
        $rows = [];
        foreach ($canary->routes() as $r) {
            $s = $canary->state($r);
            $rows[] = [$r['path'], $r['lane'].' -> '.$r['canary']['lane'], $r['canary']['percent'].'%', $r['canary']['sticky'] ?? 'session', $s['percent'] === null ? '-' : $s['percent'].'%',
                $s['rolled_back_at'] ? 'rolled back '.date('H:i:s', $s['rolled_back_at']).' ('.$s['reason'].')' : 'active', substr(Canary::routeKey($r), 0, 8)];
        }
        $rows ? $this->table(['route', 'lanes', 'config', 'sticky', 'live', 'state', 'key'], $rows) : $this->line('No route has a canary option.');

        return self::SUCCESS;
    }
}
