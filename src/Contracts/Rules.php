<?php

namespace Laneshift\Contracts;

/** Request validation rules (§26 strings) inferred from the DTO, replaced/extended by #[Field(rules:)]. */
final class Rules
{
    private const PRESENCE = ['required', 'nullable', 'sometimes'];

    private const TYPES = ['string', 'integer', 'numeric', 'boolean', 'array', 'email', 'url', 'uuid', 'alpha', 'alpha_num', 'alpha_dash', 'date', 'in', 'digits', 'size'];

    /** Every rule the Go and Rust validators know (`KNOWN` in validation.rs); a lane panics on any other. */
    private const KNOWN = ['required', 'nullable', 'sometimes', 'bail', 'present', 'filled', 'string', 'integer', 'numeric', 'boolean', 'array', 'email', 'url', 'uuid', 'alpha', 'alpha_num', 'alpha_dash', 'date',
        'min', 'max', 'size', 'between', 'in', 'not_in', 'regex', 'not_regex', 'confirmed', 'same', 'different', 'accepted', 'declined', 'digits', 'digits_between', 'exists', 'unique'];

    /** @return list<string> rule names in the string that the lanes would not understand */
    public static function unknown(string $rules): array
    {
        $names = array_map(fn ($r) => strtolower(trim(explode(':', $r, 2)[0])), explode('|', $rules));

        return array_values(array_diff(array_filter($names, 'strlen'), self::KNOWN));
    }

    /** The rule string for one field, without nesting. */
    public static function own(array $f, ?string $explicit): string
    {
        $parts = $explicit === null || $explicit === '' ? [] : explode('|', $explicit);
        $names = array_map(fn ($p) => explode(':', $p, 2)[0], $parts);
        $presence = $f['in'] === 'path' || $f['required'] ? 'required' : ($f['nullable'] ? 'nullable' : 'sometimes');
        $out = array_intersect($names, self::PRESENCE) ? [] : [$presence];
        if (! array_intersect($names, self::TYPES)) {
            $out = array_merge($out, self::typeRules($f['type']));
        }

        return implode('|', array_merge($out, $parts));
    }

    private static function typeRules(array $t): array
    {
        return match ($t['k']) {
            'int' => ['integer'],
            'float' => ['numeric'],
            'string' => ['string'],
            'bool' => ['boolean'],
            'list', 'dto' => ['array'],
            'enum' => [],
        };
    }

    /** enum membership needs the cases, so it is added by the flattening step */
    public static function flatten(array $model, string $dto, string $prefix = '', bool $optionalParent = false, int $depth = 0): array
    {
        $out = [];
        foreach ($model['dtos'][$dto]['fields'] ?? [] as $f) {
            $path = $prefix.$f['name'];
            $own = $f['rules'] ?? self::own($f + ['in' => $f['in'] ?? 'body'], null);
            if ($optionalParent) {
                $own = preg_replace('/^required\b/', 'sometimes', $own);
            }
            $t = $f['type'];
            if ($t['k'] === 'enum') {
                $e = $model['enums'][$t['ref']] ?? null;
                if ($e && ! preg_match('/(^|\|)in:/', $own)) {
                    $own .= ($e['backing'] === 'int' ? '|integer' : '|string').'|in:'.implode(',', array_column($e['cases'], 'value'));
                }
            }
            $out[$path] = $own;
            $opt = $optionalParent || ! $f['required'];
            if ($t['k'] === 'dto' && $depth < 6) {
                $out += self::flatten($model, $t['ref'], $path.'.', $opt, $depth + 1);
            } elseif ($t['k'] === 'list') {
                $i = $t['items'];
                if ($i['k'] === 'dto' && $depth < 6) {
                    $out += self::flatten($model, $i['ref'], $path.'.*.', $opt, $depth + 1);
                } elseif ($i['k'] === 'enum' && isset($model['enums'][$i['ref']])) {
                    $e = $model['enums'][$i['ref']];
                    $out[$path.'.*'] = ($e['backing'] === 'int' ? 'integer' : 'string').'|in:'.implode(',', array_column($e['cases'], 'value'));
                } elseif ($i['k'] !== 'dto') {
                    $out[$path.'.*'] = implode('|', self::typeRules($i));
                }
            }
        }

        return $out;
    }
}
