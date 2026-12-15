<?php

namespace App\Support;

/** The shop's path -> lane table (config/shop-flow.json): config/laneshift.php builds its routes from it and every lane's strip renders it. */
class ShopFlow
{
    public static function all(): array
    {
        return json_decode(file_get_contents(base_path('config/shop-flow.json')), true);
    }

    public static function find(string $id): array
    {
        return collect(self::all())->firstWhere('id', $id);
    }

    /** "GET /shop", "POST /cart/*", "GET|POST /checkout" */
    public static function label(array $s): string
    {
        return implode('|', $s['methods']).' '.$s['rule'];
    }
}
