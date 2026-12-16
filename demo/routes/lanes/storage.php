<?php

use App\Http\Controllers\LaneStorageController;
use Illuminate\Support\Facades\Route;

// The php side of the storage contract the rust and go lanes serve under /lane/<l>/ (see scripts/verify-lanes.mjs).
Route::post('/lane/php/upload', [LaneStorageController::class, 'upload']);
Route::get('/lane/php/uploads', [LaneStorageController::class, 'uploads']);
Route::post('/lane/php/uploads/delete', [LaneStorageController::class, 'delete']);
Route::get('/lane/php/signed/{path}', [LaneStorageController::class, 'signed'])->where('path', '.*')->name('lane.php.signed');
Route::get('/lane/php/s3/presign', [LaneStorageController::class, 'presign']);
