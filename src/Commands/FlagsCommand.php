<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\Flags;
use Laneshift\Redis;

class FlagsCommand extends Command
{
    protected $signature = 'laneshift:flags {action=list : list|set|forget} {name?} {value=on : on, off or a rollout percentage 0-100}
        {--users= : Comma-separated user ids that are always on} {--lanes= : Comma-separated lanes (php,rust,go) the flag applies to}';

    protected $description = 'List or change the feature flags shared with the Rust and Go lanes (Laravel cache)';

    public function handle(Flags $flags): int
    {
        $name = $this->argument('name');
        switch ($this->argument('action')) {
            case 'list':
                $rows = array_map(fn ($k, $f) => [$k, $f['enabled'] ? 'on' : 'off', $f['percentage'].'%', implode(',', $f['users']), implode(',', $f['lanes'])], array_keys($all = $flags->all()), $all);
                $rows ? $this->table(['flag', 'state', 'rollout', 'users', 'lanes'], $rows) : $this->line('No flags set.');

                return self::SUCCESS;
            case 'forget':
                if (! $name) {
                    return $this->bad('Name required.');
                }
                if ($e = $this->storeError()) {
                    return $this->bad($e);
                }
                $flags->forget($name);
                $this->info("forget $name");

                return self::SUCCESS;
            case 'set':
                $v = strtolower($this->argument('value'));
                if (! $name || ! ($v === 'on' || $v === 'off' || ctype_digit($v) && $v <= 100)) {
                    return $this->bad('Usage: set <name> [on|off|0-100] [--users=1,2] [--lanes=rust,go]');
                }
                $split = fn ($o) => array_values(array_filter(array_map('trim', explode(',', (string) $this->option($o)))));
                $known = array_unique(['php', ...array_keys((array) config('laneshift.lanes'))]);
                if ($unknown = array_diff($split('lanes'), $known)) {
                    return $this->bad('Unknown lane '.implode(', ', $unknown).'; use '.implode(', ', $known).'.');
                }
                if ($e = $this->storeError()) {
                    return $this->bad($e);
                }
                $flags->set($name, ['enabled' => $v !== 'off', 'percentage' => ctype_digit($v) ? (int) $v : 100, 'users' => $split('users'), 'lanes' => $split('lanes')]);
                $this->info("set $name $v");

                return self::SUCCESS;
        }

        return $this->bad('Action must be list, set or forget.');
    }

    /** set and forget on another store would succeed and be invisible to the lanes; list only shows what PHP wrote. */
    private function storeError(): ?string
    {
        try {
            Redis::assertStore('flags');
        } catch (\RuntimeException $e) {
            return $e->getMessage();
        }

        return null;
    }

    private function bad(string $m): int
    {
        $this->error($m);

        return self::FAILURE;
    }
}
