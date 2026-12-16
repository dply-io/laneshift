<?php

use Illuminate\Support\Facades\Event;
use Laneshift\Bridge\RunLaneJob;

it('ships the job class the lanes serialize, and hands a PHP job to its listener', function () {
    $got = [];
    Event::listen('lane-job.ping', function (array $data) use (&$got) {
        $got[] = $data;
    });
    (new RunLaneJob('php', 'ping', ['from' => 'go']))->handle();

    // as the Rust crate writes it: `args`, and no `payload`
    $rust = 'O:27:"Laneshift\Bridge\RunLaneJob":3:{s:4:"lane";s:3:"php";s:7:"handler";s:4:"ping";s:4:"args";a:1:{s:4:"from";s:4:"rust";}}';
    unserialize($rust)->handle();

    expect($got)->toBe([['from' => 'go'], ['from' => 'rust']])
        ->and(fn () => (new RunLaneJob('php', 'unknown'))->handle())->toThrow(LogicException::class);
});
