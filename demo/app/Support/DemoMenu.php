<?php

namespace App\Support;

use Illuminate\Support\Facades\Route;

/** config/demo-pages.php -> the JSON the shared header (demo mega-menu, breadcrumb) and the hub read. */
class DemoMenu
{
    public static function data(): array
    {
        $cfg = config('demo-pages');
        $docs = realpath(base_path('../docs')) ?: '';
        $pages = [];
        $proven = self::proven();
        foreach ($cfg['pages'] as $p) {
            $g = $p['guard'] ?? null; // pages that land later are listed only once their route / class exists
            if ($g && ! (isset($g['route']) ? Route::has($g['route']) : class_exists($g['class']))) {
                continue;
            }
            unset($p['guard']);
            if (isset($proven[$p['key']])) {
                $p['lanes'] = $proven[$p['key']];   // what scripts/verify-lanes.mjs proved against the live stack, not what a person typed
            }
            $page = isset($p['docs']) ? explode('#', $p['docs'])[0] : null; // a link may name a section
            if ($page && ! is_file("$docs/$page.md") && ! is_file("$docs/$page/index.md")) {
                unset($p['docs']);
            }
            $pages[] = $p;
        }
        $groups = [];
        foreach ($cfg['groups'] as $k => [$label, $blurb]) {
            $groups[] = ['key' => $k, 'label' => $label, 'blurb' => $blurb];
        }

        return [
            'groups' => $groups,
            'start' => $cfg['start'],
            'pages' => $pages,
        ];
    }

    /** @return array<string,list<string>> page key => lanes whose checks all passed; written by `node scripts/verify-lanes.mjs --write-lanes` */
    public static function proven(): array
    {
        $f = config_path('demo-lanes.json');

        return is_file($f) ? (json_decode(file_get_contents($f), true) ?: []) : [];
    }

    /** Lane badges for the page at this path (or key), for the page header. */
    public static function lanesFor(string $path, ?string $key = null): ?array
    {
        foreach (self::data()['pages'] as $p) {
            if (($key && $p['key'] === $key) || $p['href'] === $path) {
                return $p['lanes'];
            }
        }

        return null;
    }

    /** @return array<string,string> symbol key => inner svg of site/public/art/demo-iso.svg (built by scripts/art/demo-iso.mjs) */
    private static function symbols(): array
    {
        static $sym;
        if ($sym === null) {
            $sym = [];
            foreach (['site/public/art', 'site/dist/art'] as $d) { // source first: run.sh exports pages before it rebuilds dist
                if (is_file($f = base_path("../$d/demo-iso.svg"))) {
                    preg_match_all('#<symbol id="dmi-([^"]+)"[^>]*>(.*?)</symbol>#s', file_get_contents($f), $m, PREG_SET_ORDER);
                    foreach ($m as $x) {
                        $sym[$x[1]] = $x[2];
                    }
                    break;
                }
            }
        }

        return $sym;
    }

    /** Inline isometric icon (inline, not <use>: the page's .iso CSS cannot reach into a <use> shadow tree). */
    public static function icon(string $key, string $extra = ''): string
    {
        return '<svg class="dm-ico iso'.$extra.'" viewBox="0 0 64 54" aria-hidden="true"><g class="ic">'.(self::symbols()[$key] ?? '').'</g></svg>';
    }

    public static function hero(): string
    {
        return self::symbols()['hero'] ?? '';
    }
}
