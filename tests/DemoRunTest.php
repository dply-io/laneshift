<?php

require_once __DIR__.'/Fixtures/free_port.php';

/** Runs demo/run.sh's own wait_for(), without starting the demo. */
function waitFor(int $seconds, string ...$services): string
{
    $script = file_get_contents(__DIR__.'/../demo/run.sh');
    preg_match('/^wait_for\(\) \{.*?^\}/ms', $script, $m);
    expect($m)->not->toBeEmpty();
    // the proxy must be started only after the wait
    expect(strpos($script, "\nwait_for 60 "))->toBeLessThan(strpos($script, "\nstart proxy "));

    return (string) shell_exec('bash -c '.escapeshellarg("set -euo pipefail\n{$m[0]}\nwait_for $seconds ".implode(' ', $services)."\necho done").' 2>&1');
}

it('demo script waits for a service that listens late and names one that never does', function () {
    $port = freePort();
    $late = proc_open([PHP_BINARY, '-r', "usleep(700000); \$s = stream_socket_server('tcp://127.0.0.1:$port'); usleep(3000000);"], [], $pipes);
    $start = microtime(true);
    expect(waitFor(10, "php:$port"))->toBe("done\n")->and(microtime(true) - $start)->toBeGreaterThan(0.6);
    proc_terminate($late);

    expect(waitFor(1, 'go:'.freePort()))->toContain('still waiting for go; starting the proxy anyway')->toContain('done');
});
