<?php

use App\Http\Controllers\Widgets\DoctorController;
use Illuminate\Support\Facades\Route;

// docs widget DoctorLab: real laneshift:doctor output (php lane)
Route::get('/lane/php/doctor', DoctorController::class)->middleware('throttle:30,1,widgets-artisan');
