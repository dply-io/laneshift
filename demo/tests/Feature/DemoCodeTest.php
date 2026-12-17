<?php

namespace Tests\Feature;

use App\Support\DemoCode;
use Tests\TestCase;

/** The "Code used" panels: every demo page has one, every snippet is cut from a real file and is not empty. */
class DemoCodeTest extends TestCase
{
    public function test_every_demo_page_has_a_code_panel(): void
    {
        foreach (config('demo-pages.pages') as $p) {
            $this->assertNotEmpty(config('demo-code.'.$p['key']), 'no "Code used" entry for the demo page '.$p['key'].' in config/demo-code.php');
        }
        foreach (array_keys(config('demo-code')) as $k) {
            $this->assertContains($k, array_column(config('demo-pages.pages'), 'key'), "demo-code.php has an entry for $k, which is not a demo page");
        }
    }

    public function test_every_snippet_is_cut_from_a_real_file_and_not_empty(): void
    {
        foreach (array_keys(config('demo-code')) as $key) {
            foreach (DemoCode::page($key) as $ex) {
                $this->assertNotEmpty($ex['lanes'], "$key / {$ex['title']} has no lane");
                foreach ($ex['lanes'] as $lane => $d) {
                    $at = "$key / {$ex['title']} / $lane";
                    $this->assertNull($d['error'], "$at: {$d['error']}");
                    $this->assertGreaterThan(20, strlen(trim($d['code']['code'])), "$at: snippet is empty");
                    $this->assertGreaterThanOrEqual($d['code']['start'], $d['code']['end'], $at);
                    $this->assertLessThan(120, $d['code']['end'] - $d['code']['start'], "$at: snippet is too long to be one handler");
                    $this->assertNotEmpty($d['rule']['text'], "$at: no route rule");
                    // what the panel prints is what the file says
                    $file = file(base_path($d['code']['file']), FILE_IGNORE_NEW_LINES);
                    $this->assertStringContainsString(trim($file[$d['code']['end'] - 1]), $d['code']['code'], $at);
                }
            }
        }
    }

    public function test_only_fixed_source_files_can_be_cut(): void
    {
        foreach (['.env', '../.env', 'config/app.php', 'storage/logs/laravel.log', '/etc/hosts'] as $bad) {
            try {
                DemoCode::cut($bad, 'a');
                $this->fail("$bad was readable");
            } catch (\RuntimeException) {
                $this->assertTrue(true);
            }
        }
    }

    public function test_the_route_rule_is_the_first_match(): void
    {
        $this->assertStringContainsString("'lane' => 'rust'", DemoCode::rule('GET', '/lane/rust/session')['text']);
        $this->assertStringContainsString("'path' => '/search*'", DemoCode::rule('GET', '/search')['text']);
        $this->assertStringContainsString('fallback_lane', DemoCode::rule('GET', '/lane/php/session')['text']);
    }

    public function test_the_panel_renders_the_code_once_per_tab_with_a_file_and_line_range(): void
    {
        $html = $this->get('/demo/session')->assertOk()->getContent();
        $this->assertStringContainsString('Code used', $html);
        $this->assertStringContainsString('public function session(', $html);
        $this->assertStringContainsString('async fn session_info(', $html);
        $this->assertStringContainsString('func (a *app) session(', $html);
        $this->assertMatchesRegularExpression('#lanes/rust/src/main\.rs:\d+-\d+#', $html);
        $this->assertStringContainsString('/demo/code.css', $html);
    }

    public function test_demo_and_demo_slash_land_on_the_demo_home(): void
    {
        $this->get('/demo')->assertRedirect('/demo/home');
        $this->get('/demo/')->assertRedirect('/demo/home');
        // under php -S the folder public/demo/ exists: the artisan router must let a folder through to Laravel, files still served statically
        $router = file_get_contents(base_path('server.php'));
        $this->assertStringContainsString('is_file($publicPath.$uri)', $router);
        $this->assertStringNotContainsString('file_exists(', $router);
        $this->assertDirectoryExists(public_path('demo'));
    }

    public function test_titles_are_not_escaped_twice(): void
    {
        $html = $this->get('/demo/sanctum')->assertOk()->getContent();
        $this->assertStringNotContainsString('&amp;lt;', $html);
        $this->assertStringContainsString('GET /lane/&lt;lane&gt;/protected', $html);
    }
}
