<?php

namespace App\Support;

/** The lanes the demo pages list and call, and the cart count in the header. Most pages are rendered by PHP; the shop splits its pages by path (config/shop-flow.json). */
class Lane
{
    /** php plus every configured lane. */
    public static function all(): array
    {
        return ['php', ...array_keys(config('laneshift.lanes'))];
    }

    public static function cartCount(): int
    {
        return (int) array_sum((array) session('cart', []));
    }
}
