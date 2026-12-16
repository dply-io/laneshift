<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\Contracts\Reader;
use Laneshift\Contracts\Tester;

class ContractsTestCommand extends Command
{
    protected $signature = 'laneshift:contracts:test {--base= : Proxy URL (default http://<laneshift.proxy.listen>)} {--lanes= : Comma list (default php + every configured lane)} {--fixtures= : Fixture dir (default <contracts.out>/fixtures)} {--op= : One operation id} {--record : Store the first lane\'s answers as the expected result} {--json}';

    protected $description = 'Run each contract\'s fixtures against php and every lane through the proxy and print the cross-lane matrix';

    public function handle(): int
    {
        $config = (array) config('laneshift');
        $model = Reader::read($config);
        $lanes = $this->option('lanes') ? array_map('trim', explode(',', $this->option('lanes'))) : array_merge(['php'], array_keys($config['lanes'] ?? []));
        $base = $this->option('base') ?: 'http://'.($config['proxy']['listen'] ?? '127.0.0.1:8080');
        $dir = $this->option('fixtures') ?: rtrim((string) $config['contracts']['out'], '/').'/fixtures';
        $op = $this->option('op');
        if ($op && ! in_array($op, $ids = array_column($model['operations'], 'id'), true)) {
            $this->error("No operation '$op'. Operations: ".(implode(', ', $ids) ?: 'none'));

            return self::FAILURE;
        }
        $m = Tester::run($model, $base, $lanes, $dir, $op, (bool) $this->option('record'));
        if (! $m['rows']) {
            $this->error('No cases ran: there are no contracts under laneshift.contracts.paths, or their fixture files are empty.');

            return self::FAILURE;
        }
        if ($this->option('json')) {
            $this->line(json_encode($m, JSON_UNESCAPED_SLASHES));
        } else {
            $this->table(['operation / case', ...$lanes], array_map(fn ($r) => [$r['op'].' / '.$r['case'], ...array_map(fn ($c) => ($c['ok'] ? '✔ ' : '✘ ').$c['status'], $r['cells'])], $m['rows']));
            foreach ($m['rows'] as $r) {
                foreach ($r['cells'] as $lane => $c) {
                    $c['ok'] || $this->line("<error>✘</error> {$r['op']} / {$r['case']} [$lane]: {$c['reason']}");
                }
            }
            $this->line($m['ok'] ? '<info>All lanes agree</info>' : '<error>Lanes disagree</error>');
        }

        return $m['ok'] ? self::SUCCESS : self::FAILURE;
    }
}
