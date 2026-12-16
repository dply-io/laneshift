<?php

namespace App\Http\Controllers\Widgets;

use App\Http\Controllers\Controller;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Docs widget helper (SanctumTokenLab): the demo app does not install Sanctum, so PHP mints the token the way
 * HasApiTokens::createToken() does (`<id>|<40 random chars><crc32b hex>`, stored as sha256) and the rust and go lanes verify it for real.
 * Tokens belong to the signed-in user and only open the lanes' demo endpoints (/lane/rust/protected, /lane/go/me).
 */
class SanctumMintController extends Controller
{
    public function mint(Request $r)
    {
        if (! Schema::hasTable('personal_access_tokens')) {
            DB::statement('CREATE TABLE personal_access_tokens (id INTEGER PRIMARY KEY AUTOINCREMENT, tokenable_type VARCHAR NOT NULL, tokenable_id INTEGER NOT NULL, name TEXT NOT NULL, token VARCHAR(64) NOT NULL UNIQUE, abilities TEXT, last_used_at DATETIME, expires_at DATETIME, created_at DATETIME, updated_at DATETIME)');
        }
        $abilities = array_values(array_filter((array) $r->input('abilities', ['*']), 'is_string')) ?: ['*'];
        $type = $r->input('tokenable_type') === 'App\\Models\\Admin' ? 'App\\Models\\Admin' : 'App\\Models\\User';
        $exp = $r->input('expires_minutes');
        $entropy = \Illuminate\Support\Str::random(40);
        $plain = $entropy.hash('crc32b', $entropy);
        $now = now()->utc()->format('Y-m-d H:i:s');
        $id = DB::table('personal_access_tokens')->insertGetId([
            'tokenable_type' => $type,
            'tokenable_id' => (int) $r->user()->getAuthIdentifier(),
            'name' => 'docs-widget',
            'token' => hash('sha256', $plain),
            'abilities' => json_encode($abilities),
            'expires_at' => is_numeric($exp) ? now()->utc()->addMinutes((int) $exp)->format('Y-m-d H:i:s') : null,
            'created_at' => $now,
            'updated_at' => $now,
        ]);

        return response()->json(['lane' => 'php', 'token' => "$id|$plain", 'id' => $id, 'abilities' => $abilities, 'tokenable_type' => $type, 'note' => 'minted by PHP like createToken(); shown once, stored as sha256']);
    }
}
