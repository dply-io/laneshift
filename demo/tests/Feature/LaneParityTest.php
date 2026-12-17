<?php

namespace Tests\Feature;

use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * Shared state behind the lane endpoints (canary, flags) reads the same from /lane/php, /lane/rust and /lane/go.
 * Needs the whole stack (`./run.sh`); skipped when LANESHIFT_URL (default http://localhost:8080) does not answer.
 */
class LaneParityTest extends TestCase
{
    private string $base;

    protected function setUp(): void
    {
        parent::setUp();
        $this->base = rtrim(getenv('LANESHIFT_URL') ?: 'http://localhost:8080', '/');
        if (! @fopen($this->base.'/__laneshift/health', 'r')) {
            $this->markTestSkipped("no stack at {$this->base} (run ./run.sh)");
        }
    }

    /** php plus every other lane the running proxy knows. */
    private function lanes(): array
    {
        return array_values(array_unique(['php', ...Http::withToken(config('laneshift.console.token') ?? 'demo')->get($this->base.'/__laneshift/fallback')->json('lanes')]));
    }

    /** The canary pages' state endpoints: same answer from every lane, and a write in one is read by the others. */
    public function test_canary_state_is_the_same_in_every_lane(): void
    {
        $path = '/demo/canary-live/hit';
        $lanes = $this->lanes();
        $state = function (string $l) use ($path) {
            $r = Http::get($this->base."/lane/$l/canary/state", ['path' => $path]);
            $this->assertSame(200, $r->status(), "$l state");
            $this->assertSame($l, $r->json('lane'));

            return \Illuminate\Support\Arr::except($r->json(), ['lane']);
        };
        $act = fn (string $l, string $action, array $body = []) => Http::withHeaders(['X-Laneshift-Demo' => '1'])->post($this->base."/lane/$l/canary/$action", ['path' => $path] + $body);
        $before = $state('php')['effective'];

        foreach ($lanes as $writer) {
            foreach ([['set', ['percent' => 37], 37], ['promote', [], 100], ['rollback', [], 0]] as [$action, $body, $want]) {
                $r = $act($writer, $action, $body);
                $this->assertSame(200, $r->status(), "$writer $action");
                $this->assertSame($want, $r->json('effective'), "$writer $action");
                $php = $state('php');
                foreach ($lanes as $l) {
                    $this->assertEquals($php, $state($l), "$l differs after $writer $action");
                }
                $this->assertSame($action === 'rollback' ? 'manual' : null, $php['live']['reason']);
            }
            $this->assertSame(422, $act($writer, 'set', ['percent' => 101])->status(), "$writer range");
            $this->assertSame(400, Http::post($this->base."/lane/$writer/canary/set", ['path' => $path, 'percent' => 5])->status(), "$writer needs the header");
            $this->assertSame(404, Http::get($this->base."/lane/$writer/canary/state", ['path' => '/nope'])->status());
        }
        $act('php', 'set', ['percent' => $before]);
    }

    /** A flag set off must read off from every lane (the ops page renders its table from the lane it is on). */
    public function test_a_disabled_flag_reads_off_in_every_lane(): void
    {
        $set = fn (bool $on) => Http::withHeaders(['X-Laneshift-Demo' => '1'])->post($this->base.'/lane/php/features', ['name' => 'dark-banner', 'enabled' => $on, 'percentage' => 100])->throw();
        foreach ([false, true] as $on) {
            $set($on);
            foreach ($this->lanes() as $l) {
                $flag = collect(Http::get($this->base."/lane/$l/features")->json('flags'))->firstWhere('name', 'dark-banner');
                $this->assertSame($on, $flag['enabled'], "$l enabled");
            }
            $row = collect(Http::get($this->base.'/lane/rust/flags')->json('flags'))->firstWhere('name', 'dark-banner');
            $this->assertSame($on, $row['active'], 'rust /flags active');
        }
    }
}
