<?php
// Canary demo: the php side of the Rust-canary route (Go's lives in lanes/go/round3_proxy.go).
use Illuminate\Support\Facades\Route;

// The stable side of the rust canary (the proxy sends a slice of /demo/canary-live/hit-rust to rust instead).
Route::get('/demo/canary-live/hit-rust', fn () => response()->json(['lane' => 'php', 'ok' => true]));
Route::get('/demo/canary-live/hit-node', fn () => response()->json(['lane' => 'php', 'ok' => true]));
