<?php

namespace Laneshift\Dev;

use Symfony\Component\Process\Process;

/** Runs named shell commands and multiplexes their output as `[name] line`. */
class Supervisor
{
    /** @var array<string, Process> */
    private array $procs = [];

    private array $partial = [];

    /** @var array<string, array{for: array<string,string>, timeout: float}> not started yet */
    private array $waiting = [];

    private bool $stop = false;

    /** @param callable(string):void $write */
    public function __construct(private $write) {}

    /**
     * @param  array<string,string>  $waitFor  name => "host:port" that must accept a connection before this one
     *                                         starts, or $timeout seconds pass
     */
    public function add(string $name, string $command, ?string $cwd = null, array $env = [], array $waitFor = [], float $timeout = 60): void
    {
        if ($waitFor) {
            $this->waiting[$name] = ['for' => $waitFor, 'timeout' => $timeout];
        }
        // exec so stop() signals the real server, not an intermediate sh (skipped for compound commands)
        if (! preg_match('/[;&|]/', $command)) {
            $command = 'exec '.$command;
        }
        $p = Process::fromShellCommandline($command, $cwd && is_dir($cwd) ? $cwd : null, $env ?: null, null, null);
        $this->procs[$name] = $p;
    }

    public function stop(): void
    {
        $this->stop = true;
    }

    /** Blocks until every process exits or stop() is called. Returns name => exit code. */
    public function run(): array
    {
        foreach (array_diff_key($this->procs, $this->waiting) as $p) {
            $p->start();
        }
        $since = microtime(true);
        while (! $this->stop && ($this->waiting || array_filter($this->procs, fn ($p) => $p->isRunning()))) {
            $this->startReady(microtime(true) - $since);
            $this->drain();
            usleep(50_000);
        }
        // taken before stopping: once a parent dies its children are reparented and can't be found
        $children = $this->descendants(array_filter(array_map(fn ($p) => $p->getPid(), $this->procs)));
        foreach ($this->procs as $p) {
            if ($p->isRunning()) {
                $p->stop(3);
            }
        }
        // `go run` and friends do not pass the signal on, and would keep their port
        if ($children) {
            exec('kill '.implode(' ', $children).' 2>/dev/null');
        }
        $this->drain(true);

        return array_map(fn ($p) => $p->getExitCode(), $this->procs);
    }

    private function startReady(float $elapsed): void
    {
        foreach ($this->waiting as $name => &$w) {
            foreach ($w['for'] as $dep => $address) {
                // one that exited will never answer: do not wait for it
                if (isset($this->procs[$dep]) && $this->procs[$dep]->isStarted() && ! $this->procs[$dep]->isRunning()) {
                    unset($w['for'][$dep]);
                } elseif ($socket = @stream_socket_client('tcp://'.$address, $errno, $error, 0.2)) {
                    fclose($socket);
                    unset($w['for'][$dep]);
                }
            }
            if ($w['for'] && $elapsed < $w['timeout']) {
                continue;
            }
            if ($w['for']) {
                ($this->write)($this->line('laneshift', 'still waiting for '.implode(', ', array_keys($w['for']))." after {$w['timeout']}s; starting $name anyway"));
            }
            unset($this->waiting[$name]);
            $this->procs[$name]->start();
        }
        unset($w);
    }

    /** @return int[] every process below the given ones; none on Windows */
    private function descendants(array $pids): array
    {
        if (PHP_OS_FAMILY === 'Windows' || ! $pids) {
            return [];
        }
        exec('ps -A -o pid=,ppid=', $rows);
        $tree = [];
        foreach ($rows as $row) {
            [$pid, $parent] = array_map('intval', preg_split('/\s+/', trim($row)));
            $tree[$parent][] = $pid;
        }
        $found = [];
        for ($queue = array_values($pids); $queue;) {
            foreach ($tree[array_shift($queue)] ?? [] as $child) {
                $found[] = $queue[] = $child;
            }
        }

        return $found;
    }

    private function drain(bool $final = false): void
    {
        foreach ($this->procs as $name => $p) {
            if (! $p->isStarted()) {
                continue;
            }
            $this->emit($name, $p->getIncrementalOutput());
            $this->emit($name, $p->getIncrementalErrorOutput(), 'err');
            if ($final) {
                foreach ($this->partial[$name] ?? [] as $k => $rest) {
                    if ($rest !== '') {
                        ($this->write)($this->line($name, $rest));
                    }
                }
                $this->partial[$name] = [];
            }
        }
    }

    private function emit(string $name, string $chunk, string $stream = 'out'): void
    {
        if ($chunk === '') {
            return;
        }
        $buf = ($this->partial[$name][$stream] ?? '').$chunk;
        $lines = explode("\n", $buf);
        $this->partial[$name][$stream] = array_pop($lines);
        foreach ($lines as $l) {
            ($this->write)($this->line($name, rtrim($l, "\r")));
        }
    }

    private function line(string $name, string $l): string
    {
        return sprintf('[%s] %s', $name, $l);
    }
}
