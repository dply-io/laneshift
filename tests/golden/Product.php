<?php

namespace Laneshift\Tests\Golden;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\SoftDeletes;

class Product extends Model
{
    use SoftDeletes;

    protected $guarded = [];

    protected $hidden = ['secret'];

    protected $casts = ['published' => 'boolean', 'meta' => 'array', 'price' => 'decimal:2', 'released_on' => 'date'];
}
