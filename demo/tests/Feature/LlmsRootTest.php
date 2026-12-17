<?php

namespace Tests\Feature;

use Tests\TestCase;

/** llms.txt and llms-full.txt are served at the site root as well as under /docs/ (where the docs build writes them). */
class LlmsRootTest extends TestCase
{
    public function test_llms_files_are_served_at_the_root(): void
    {
        if (! is_file(base_path('../docs/.vitepress/dist/llms.txt'))) {
            $this->markTestSkipped('docs are not built (cd docs && npm run build)');
        }

        foreach (['/llms.txt' => '# laneshift', '/llms-full.txt' => '<!-- /docs/'] as $path => $starts) {
            $r = $this->get($path);
            $r->assertOk();
            $this->assertStringContainsString('text/plain', $r->headers->get('Content-Type'));
            $this->assertStringStartsWith($starts, $r->baseResponse->getFile()->getContent());
        }
    }
}
