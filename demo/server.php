<?php

// The router `php artisan serve` (php -S) uses: Laravel's own (vendor/laravel/framework/.../resources/server.php) with one change.
// The framework hands any EXISTING path to php -S, a folder included, and php -S answers a folder without an index file 404.
// /demo/ is the static folder public/demo/ (assets), so /demo and /demo/ would 404 instead of reaching the route that sends them to /demo/home.
$publicPath = getcwd();

$uri = urldecode(
    parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH) ?? ''
);

if ($uri !== '/' && is_file($publicPath.$uri)) {
    return false;
}

$formattedDateTime = date('D M j H:i:s Y');

$requestMethod = $_SERVER['REQUEST_METHOD'];
$remoteAddress = $_SERVER['REMOTE_ADDR'].':'.$_SERVER['REMOTE_PORT'];

file_put_contents('php://stdout', "[$formattedDateTime] $remoteAddress [$requestMethod] URI: $uri\n");

require_once $publicPath.'/index.php';
