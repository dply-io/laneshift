<?php

use App\Http\Controllers\Widgets\SanctumMintController;
use Illuminate\Support\Facades\Route;

// docs widget SanctumTokenLab: PHP mints, rust/go verify
Route::post('/lane/php/widgets/sanctum/mint', [SanctumMintController::class, 'mint'])->middleware(['auth', 'throttle:60,1']);
