<?php

namespace Laneshift\Bridge;

use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use LogicException;

/**
 * A queued job addressed to a lane. The Rust and Go libraries serialize this exact class name; their workers read the
 * jobs on their own queue. A job for `php` fires the event `lane-job.<handler>` with the job's data.
 * An app with its own `"Laneshift\\Bridge\\": "app/Bridge/"` mapping keeps using its own copy.
 */
class RunLaneJob implements ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable;

    // Go fills `payload`, Rust fills `args`
    public mixed $payload = []; // mixed: a lane's job data may be a scalar or null

    public mixed $args = [];

    public function __construct(public string $lane = 'php', public string $handler = '', mixed $payload = [])
    {
        $this->payload = $this->args = $payload;
    }

    public function handle(): void
    {
        if ($this->lane !== 'php') {
            $this->release(5); // not ours: put it back for the lane that owns it

            return;
        }
        if (! app('events')->hasListeners($event = "lane-job.{$this->handler}")) {
            throw new LogicException("RunLaneJob: nothing listens for $event");
        }
        event($event, [$this->payload !== [] ? $this->payload : $this->args]);
    }
}
