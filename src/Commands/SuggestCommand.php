<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Laneshift\RouteMap;
use Laneshift\Shadow\Report;
use Laneshift\Suggest\Ranker;
use Symfony\Component\Console\Input\ArrayInput;
use Symfony\Component\Console\Output\BufferedOutput;

class SuggestCommand extends Command
{
    protected $signature = 'laneshift:suggest {--limit=15} {--json : Machine-readable output} {--file= : Shadow report file} {--attributes : Print #[Lane] attribute lines for the ranked routes}';

    protected $description = 'Rank the app\'s routes by how safe and valuable they are to move to a lane';

    public function handle(RouteMap $map): int
    {
        if (! ctype_digit($limit = (string) $this->option('limit')) || $limit < 1) {
            return $this->bad("--limit must be a whole number of 1 or more, not '$limit'.");
        }
        if ($this->option('file') && ! is_file($this->option('file'))) {
            return $this->bad("No shadow report at {$this->option('file')}.");
        }
        foreach ((array) config('laneshift.suggest.ignore', []) as $re) {
            if (! is_string($re) || @preg_match($re, '') === false) {
                return $this->bad('laneshift.suggest.ignore: invalid regex '.json_encode($re)." (it needs delimiters, such as '#^admin#').");
            }
        }
        $this->getApplication()->find('route:list')->run(new ArrayInput(['--json' => true]), $buffer = new BufferedOutput);
        $routes = json_decode($buffer->fetch(), true);
        if (! is_array($routes)) {
            $this->error('Could not read route:list --json: '.substr($buffer->fetch(), 0, 300));

            return self::FAILURE;
        }
        $all = Ranker::rank($routes, $map, Report::entries($this->option('file') ?: (string) config('laneshift.shadow.report')), (array) config('laneshift.suggest.ignore', []));
        // Livewire-backed routes are never ranked (ARCHITECTURE §30): listed after the ranked ones, outside --limit.
        $ranked = [...array_slice(array_filter($all, fn ($r) => ! isset($r['pinned'])), 0, (int) $this->option('limit')), ...array_filter($all, fn ($r) => isset($r['pinned']))];
        if ($this->option('json')) {
            $this->line(json_encode($ranked, JSON_UNESCAPED_SLASHES));

            return self::SUCCESS;
        }
        if ($this->option('attributes')) {
            return $this->attributes($ranked);
        }
        $this->table(['score', 'safe', 'value', 'route', 'why'], array_map(fn ($r) => isset($r['pinned']) ? ['-', '-', '-', $r['methods'].' '.$r['route'], 'pinned: Livewire (served by php)'] : [$r['score'], $r['safe'], $r['value'], $r['methods'].' '.$r['route'], implode(', ', $r['why'])], $ranked));
        $this->line('Next: add a route to config/laneshift.php with `shadow => true`, then re-run after traffic.');

        return self::SUCCESS;
    }

    private function bad(string $message): int
    {
        $this->error($message);

        return self::FAILURE;
    }

    /** Where a suggested route's controller lives, and the line to paste above it. */
    private function attributes(array $ranked): int
    {
        foreach ($ranked as $r) {
            [$class, $method] = str_contains($r['action'], '@') ? explode('@', $r['action'], 2) : [$r['action'], '__invoke'];
            if ($class === 'Closure' || ! class_exists($class)) {
                $this->line("// {$r['methods']} {$r['route']}: closure or unknown controller, use config/laneshift.php");

                continue;
            }
            $m = method_exists($class, $method) ? new \ReflectionMethod($class, $method) : null;
            $at = \Laneshift\Attributes\Routes::rel($m ? $m->getFileName() : (new \ReflectionClass($class))->getFileName()).':'.($m ? $m->getStartLine() : 1);
            $this->line("// {$r['methods']} {$r['route']} (score {$r['score']}) -> $at");
            $this->line('#[Lane(\'rust\''.(str_contains($r['methods'], 'GET') && ! str_contains($r['methods'], '|') ? ', shadow: true' : '').')]');
        }

        return self::SUCCESS;
    }
}
