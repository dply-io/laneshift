<?php

namespace Laneshift\Models;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Str;

/** Eloquent model + DB schema -> Rust / Go struct source (contract §8). */
class Generator
{
    // kind => [rust, go]; capitalised ones are declared in stubs/models/prelude.*
    private const TYPES = [
        'int' => ['i64', 'int64'],
        'bool' => ['Bool', 'bool'],
        'float' => ['f64', 'float64'],
        'string' => ['String', 'string'],
        'datetime' => ['DateTime', 'DateTime'],
        'date' => ['Date', 'Date'],
        'rawdatetime' => ['String', 'DateTimeString'],
        'rawdate' => ['String', 'DateString'],
        'json' => ['Json', 'JSON'],
        'decimal' => ['Decimal', 'Decimal'],
    ];

    private const RUST_KEYWORDS = ['type', 'match', 'ref', 'mod', 'use', 'fn', 'impl', 'struct', 'enum', 'loop', 'move', 'box', 'where', 'async', 'await', 'dyn', 'in', 'let', 'self', 'super', 'trait', 'static', 'return', 'crate', 'as', 'break', 'const', 'continue', 'else', 'extern', 'false', 'true', 'for', 'if', 'mut', 'pub', 'unsafe', 'while'];

    /** @param class-string<Model>[] $models */
    public function __construct(private array $models) {}

    /** @return array<int, array{name:string,table:string,fields:array}> */
    public function describe(): array
    {
        $out = [];
        foreach ($this->models as $class) {
            /** @var Model $m */
            $m = new $class;
            $casts = $m->getCasts();
            $hidden = $m->getHidden();
            $fields = [];
            $driver = $m->getConnection()->getDriverName();
            if (! $columns = $m->getConnection()->getSchemaBuilder()->getColumns($m->getTable())) {
                throw new \RuntimeException("Model $class: table '{$m->getTable()}' not found (run `php artisan migrate`, or leave the model out with --model).");
            }
            foreach ($columns as $c) {
                $name = $c['name'];
                $type = strtolower($c['type_name'] ?? '');
                $cast = $casts[$name] ?? (in_array($name, $m->getDates(), true) ? 'datetime' : null);
                $kind = $cast ? self::castKind($cast) : null;
                $scale = $kind === 'decimal' ? (int) (explode(':', $cast)[1] ?? 2) : 0;
                // No cast: Eloquent prints what the database returns. SQLite returns a decimal as a number.
                $kind ??= match ($column = self::columnKind($type, $c['type'] ?? '')) {
                    'datetime' => 'rawdatetime',
                    'date' => 'rawdate',
                    'decimal' => $driver === 'sqlite' ? 'float' : 'string',
                    default => $column,
                };
                $fields[] = ['column' => $name, 'kind' => $kind, 'scale' => $scale, 'select' => self::select($driver, $name, $type, $kind), 'nullable' => (bool) $c['nullable'], 'hidden' => in_array($name, $hidden, true)];
            }
            $out[] = ['name' => class_basename($class), 'table' => $m->getTable(), 'fields' => $fields];
        }

        return $out;
    }

    /** One column of a model's `COLUMNS`: `sqlx::Any` rejects a whole result set over a declared type it does not know. */
    private static function select(string $driver, string $name, string $type, string $kind): string
    {
        $mysql = in_array($driver, ['mysql', 'mariadb'], true);
        $q = $mysql ? "`$name`" : "\"$name\"";
        $expr = match (true) {
            $driver === 'sqlite' && $kind === 'float' => "CAST($q AS REAL)",
            $driver === 'sqlite' && (bool) preg_match('/date|time|bool/', $type) => "+$q",
            $driver === 'pgsql' && ! preg_match('/^(int2|int4|int8|bool|float4|float8|text|varchar|bpchar)$/', $type) => "$q::text",
            $mysql && (bool) preg_match('/date|time|decimal|json|enum/', $type) => "CAST($q AS CHAR)",
            default => $q,
        };

        return $expr === $q ? $q : "$expr AS $q";
    }

    public static function castKind(string $cast): ?string
    {
        $base = strtolower(explode(':', $cast)[0]);

        return match (true) {
            in_array($base, ['int', 'integer']) => 'int',
            in_array($base, ['bool', 'boolean']) => 'bool',
            in_array($base, ['float', 'double', 'real']) => 'float',
            $base === 'decimal' => 'decimal',
            in_array($base, ['datetime', 'immutable_datetime', 'timestamp', 'custom_datetime', 'immutable_custom_datetime']) => 'datetime',
            in_array($base, ['date', 'immutable_date']) => 'date',
            in_array($base, ['array', 'json', 'object', 'collection', 'encrypted:array', 'encrypted:json']) => 'json',
            in_array($base, ['string', 'encrypted', 'hashed']) => 'string',
            default => null, // enum / custom cast class: fall back to the column type
        };
    }

    public static function columnKind(string $typeName, string $full): string
    {
        $t = strtolower($typeName);
        if ($t === 'tinyint' && str_contains($full, '(1)') || in_array($t, ['bool', 'boolean', 'bit'])) {
            return 'bool';
        }

        return match (true) {
            (bool) preg_match('/int|serial/', $t) => 'int',
            (bool) preg_match('/^(float|double|real|float4|float8)/', $t) => 'float',
            (bool) preg_match('/^(decimal|numeric|money)/', $t) => 'decimal',
            (bool) preg_match('/^(datetime|timestamp)/', $t) => 'datetime',
            $t === 'date' => 'date',
            in_array($t, ['json', 'jsonb']) => 'json',
            default => 'string',
        };
    }

    public function rust(): string
    {
        $zone = (string) config('app.timezone', 'UTC');
        $o = "// @generated by `php artisan laneshift:models` - do not edit.\n#![allow(dead_code)]\nuse serde::{Deserialize, Serialize};\n\n"
            ."/// `config('app.timezone')`.\n"
            .(in_array($zone, ['', 'UTC'], true)
                ? 'const APP_TIMEZONE: chrono::Utc = chrono::Utc;'
                // chrono-tz's variant names: Etc/GMT-5 is Etc__GMTMinus5, America/Port-au-Prince is America__Port_au_Prince
                : 'const APP_TIMEZONE: chrono_tz::Tz = chrono_tz::Tz::'.str_replace(['/', '+', '-'], ['__', 'Plus', '_'], preg_replace('/-(?=\d)/', 'Minus', $zone)).';')
            ."\n\n".file_get_contents(dirname(__DIR__, 2).'/stubs/models/prelude.rs');
        foreach ($this->describe() as $m) {
            $o .= "\n#[derive(Debug, Clone, Serialize, Deserialize, sqlx::FromRow)]\npub struct {$m['name']} {\n";
            foreach ($m['fields'] as $f) {
                $ty = self::TYPES[$f['kind']][0].($f['kind'] === 'decimal' ? "<{$f['scale']}>" : '');
                $ty = $f['nullable'] ? "Option<$ty>" : $ty;
                $id = in_array($f['column'], self::RUST_KEYWORDS) ? 'r#'.$f['column'] : $f['column'];
                $attr = $f['hidden'] ? "    #[serde(skip_serializing)]\n" : '';
                $o .= "$attr    pub $id: $ty,\n";
            }
            $columns = addcslashes(implode(', ', array_column($m['fields'], 'select')), '"\\');
            $o .= "}\n\nimpl {$m['name']} {\n    pub const TABLE: &'static str = \"{$m['table']}\";\n"
                ."    /// Select list `sqlx::Any` can read: `format!(\"select {} from {}\", Self::COLUMNS, Self::TABLE)`.\n"
                ."    pub const COLUMNS: &'static str = \"$columns\";\n}\n";
        }

        return $o;
    }

    public function go(string $package = 'models'): string
    {
        $models = $this->describe();
        $fields = collect($models)->pluck('fields')->flatten(1);
        $o = "// Code generated by `php artisan laneshift:models`. DO NOT EDIT.\n\npackage $package\n\n";
        if ($fields->pluck('kind')->intersect(['datetime', 'date', 'rawdatetime', 'rawdate', 'json', 'decimal'])->isNotEmpty()) {
            $zone = (string) config('app.timezone', 'UTC') ?: 'UTC';
            $imports = ['"database/sql/driver"', '"fmt"', '"strconv"', '"time"'];
            if ($zone !== 'UTC') {
                $imports[] = '_ "time/tzdata"'; // the compose images ship no zone files
            }
            $o .= "import (\n\t".implode("\n\t", $imports)."\n)\n\n// appTimezone is config('app.timezone').\nconst appTimezone = \"$zone\"\n\n"
                .file_get_contents(dirname(__DIR__, 2).'/stubs/models/prelude.go')."\n";
            foreach ($fields->where('kind', 'decimal')->pluck('scale')->unique()->sort() as $s) {
                $o .= "// Decimal$s is a `decimal:$s` cast.\ntype Decimal$s string\n\nfunc (d *Decimal$s) Scan(v any) error {\n\tx, err := decimal(v, $s)\n\t*d = Decimal$s(x)\n\treturn err\n}\n\n";
            }
        }
        foreach ($models as $m) {
            $o .= "type {$m['name']} struct {\n";
            $rows = [];
            foreach ($m['fields'] as $f) {
                $ty = self::TYPES[$f['kind']][1].($f['kind'] === 'decimal' ? $f['scale'] : '');
                if ($f['nullable'] && $f['kind'] !== 'json') { // a nil JSON already holds null
                    $ty = '*'.$ty;
                }
                $rows[] = [self::goName($f['column']), $ty, sprintf('`db:"%s" json:"%s"`', $f['column'], $f['hidden'] ? '-' : $f['column'])];
            }
            [$w1, $w2] = [max(array_map(fn ($r) => strlen($r[0]), $rows)), max(array_map(fn ($r) => strlen($r[1]), $rows))]; // gofmt alignment
            foreach ($rows as $r) {
                $o .= "\t".str_pad($r[0], $w1).' '.str_pad($r[1], $w2).' '.$r[2]."\n";
            }
            $o .= "}\n\nfunc ({$m['name']}) TableName() string { return \"{$m['table']}\" }\n\n";
        }

        return rtrim($o)."\n";
    }

    public static function goName(string $col): string
    {
        return collect(explode('_', $col))->map(fn ($p) => in_array(strtolower($p), ['id', 'url', 'uuid', 'ip', 'api']) ? strtoupper($p) : Str::ucfirst($p))->implode('');
    }
}
