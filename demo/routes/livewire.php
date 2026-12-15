<?php

use Illuminate\Support\Facades\Route;

// Feature 30. Livewire's own routes are pinned to PHP by laneshift:export-config. The counter fragment is signed by PHP and bound to the request's origin.
Route::get('/demo/livewire', fn () => view('demo.livewire'))->name('demo.livewire');
Route::get('/demo/livewire/counter', fn () => \Illuminate\Support\Facades\Blade::render('<livewire:counter />'));
