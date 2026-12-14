<?php
// Helper for check-samples.mjs: prints config/laneshift.php as JSON, or, given a sample route map, its problems.
[, $root] = $argv;
function env($key, $default = null) { return $default; }
function storage_path($p = '') { return "/app/storage/$p"; }
function base_path($p = '') { return "/app/$p"; }
function app_path($p = '') { return "/app/app/$p"; }
$package = require "$root/config/laneshift.php";
// read by the package but not in the published file
$extra = ['pins' => [], 'rate_limit' => ['default' => []]];

if (! isset($argv[2])) {
    echo json_encode($package + $extra);
    exit;
}

require "$root/src/RouteMap.php";
$sample = require $argv[2];
$errors = [];
foreach (array_diff(array_keys($sample), array_keys($package + $extra)) as $key) {
    $errors[] = "no config key laneshift.$key";
}
foreach ($sample['routes'] ?? [] as $i => $route) {
    foreach (array_diff(array_keys($route), ['path', 'lane', 'methods', 'shadow', 'rate_limit', 'pinned', 'canary', 'cache']) as $key) {
        $errors[] = "routes.$i: unknown key '$key'";
    }
}
echo json_encode(array_merge($errors, (new Laneshift\RouteMap(array_replace($package, $sample)))->validate()));
