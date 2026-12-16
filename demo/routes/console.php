<?php

use Illuminate\Support\Facades\Artisan;

Artisan::command('demo:ping', fn () => $this->info('pong'))->purpose('Sanity check');

// laneshift:export-config plus the keys the package's exporter does not carry yet (rate_limit).
Artisan::command('demo:export-config', function () {
    $this->call('laneshift:export-config');
    $path = storage_path('laneshift/config.json');
    $json = json_decode(file_get_contents($path), true);
    foreach ($json['routes'] as &$exported) {
        foreach (config('laneshift.routes') as $src) {
            if (($src['path'] ?? null) === $exported['path'] && ($src['lane'] ?? null) === $exported['lane']) {
                foreach (['rate_limit', 'canary', 'cache'] as $key) {
                    if (isset($src[$key])) {
                        $exported[$key] = $src[$key];
                    }
                }
            }
        }
    }
    unset($exported);
    if ($c = config('laneshift.console')) {
        $json['console'] = $c;
    }
    if ($rl = config('laneshift.rate_limit')) {
        $json['rate_limit'] = $rl;
    }
    // the file holds secrets: owner-only before anything is written
    touch($path.'.tmp');
    chmod($path.'.tmp', 0600);
    file_put_contents($path.'.tmp', json_encode($json, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
    rename($path.'.tmp', $path);
    $this->info('Added rate_limit to '.$path);
})->purpose('Export the route map for the proxy, including rate limits');
