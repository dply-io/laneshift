<?php

// stdin JSON -> tag(json_decode(..., true)): the PHP value a lane's JSON should arrive as.
function t(mixed $v): mixed
{
    return match (true) {
        $v === null, is_bool($v) => $v,
        is_int($v) => ['i' => (string) $v],
        is_float($v) => ['f' => var_export($v, true)],
        is_string($v) => ['s' => $v],
        is_array($v) => ['a' => array_map(fn ($k, $e) => [t($k), t($e)], array_keys($v), array_values($v))],
    };
}
ini_set('serialize_precision', '-1');
echo json_encode(t(json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR)), JSON_UNESCAPED_UNICODE);
