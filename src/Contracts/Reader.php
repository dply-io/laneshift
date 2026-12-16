<?php

namespace Laneshift\Contracts;

use BackedEnum;
use InvalidArgumentException;
use Laneshift\Attributes\Contract;
use Laneshift\Attributes\Doc;
use Laneshift\Attributes\Field;
use Laneshift\Attributes\Handles;
use Laneshift\Attributes\MapError;
use Laneshift\Attributes\Nullable;
use Laneshift\Attributes\Routes;
use ReflectionClass;
use ReflectionEnum;
use ReflectionNamedType;
use ReflectionProperty;

/**
 * Reflects the #[Contract] classes under `laneshift.contracts.paths` into the model every generator reads (§31B):
 * ['operations' => [id => op], 'dtos' => [Name => dto], 'enums' => [Name => enum]]. Plain arrays, JSON-able.
 */
final class Reader
{
    private const SCALARS = ['int' => 'int', 'float' => 'float', 'string' => 'string', 'bool' => 'bool'];

    private array $model = ['operations' => [], 'dtos' => [], 'enums' => []];

    /** @var list<string> */
    private array $problems = [];

    /** @var array<string,string> DTO/enum short name => FQCN, to catch collisions */
    private array $names = [];

    /** @var array<string,bool> DTO alias => used on the request side */
    private array $side = [];

    public static function read(array $config): array
    {
        $r = new self;
        $classes = self::discover((array) ($config['contracts']['paths'] ?? []));
        $handlers = [];
        foreach ($classes as $c) {
            foreach ((new ReflectionClass($c))->getAttributes(Handles::class) as $a) {
                $handlers[$a->newInstance()->id] = $c;
            }
        }
        foreach ($classes as $c) {
            if ((new ReflectionClass($c))->getAttributes(Contract::class)) {
                $r->operation($c, $handlers);
            }
        }
        foreach (array_diff_key($handlers, $r->model['operations']) as $id => $h) {
            $r->problems[] = "$h: #[Handles('$id')] has no #[Contract('$id')]";
        }
        if ($r->problems) {
            throw new InvalidArgumentException("Invalid contracts:\n - ".implode("\n - ", $r->problems));
        }
        ksort($r->model['operations']);
        ksort($r->model['dtos']);
        ksort($r->model['enums']);

        return $r->model;
    }

    /** Route-map rules from the contracts' lane/shadow/canary/cache/rateLimit (§31B), same shape as part A. */
    public static function routes(array $config): array
    {
        try {
            $model = self::read($config);
        } catch (InvalidArgumentException $e) {
            return ['rules' => [], 'warnings' => [$e->getMessage()]];
        }
        $rules = [];
        foreach ($model['operations'] as $op) {
            if ($op['route'] === null) {
                continue;
            }
            foreach (Routes::globs($op['path']) as $path) {
                $rules[] = ['path' => $path, 'methods' => [$op['method']]] + $op['route'] + ['source' => ['kind' => 'contract', 'file' => $op['source']['file'], 'line' => $op['source']['line'], 'target' => $op['id']]];
            }
        }

        return ['rules' => $rules, 'warnings' => []];
    }

    /** @return list<class-string> */
    public static function discover(array $paths): array
    {
        $out = [];
        foreach ($paths as $dir) {
            if (! is_dir($dir)) {
                continue;
            }
            $files = new \RegexIterator(new \RecursiveIteratorIterator(new \RecursiveDirectoryIterator($dir, \FilesystemIterator::SKIP_DOTS)), '/\.php$/');
            $list = array_map(fn ($f) => $f->getPathname(), iterator_to_array($files, false));
            sort($list);
            foreach ($list as $file) {
                $src = file_get_contents($file);
                $ns = preg_match('/^namespace\s+([^;\s]+)\s*;/m', $src, $m) ? $m[1].'\\' : '';
                preg_match_all('/^(?:(?:final|abstract|readonly)\s+)*(?:class|enum)\s+(\w+)/m', $src, $mm);
                foreach ($mm[1] as $name) {
                    $fq = $ns.$name;
                    if (! class_exists($fq) && ! enum_exists($fq)) {
                        require_once $file;
                    }
                    if (class_exists($fq)) {
                        $out[] = $fq;
                    }
                }
            }
        }

        return array_values(array_unique($out));
    }

    private function operation(string $class, array $handlers): void
    {
        $rc = new ReflectionClass($class);
        /** @var Contract $c */
        $c = $rc->getAttributes(Contract::class)[0]->newInstance();
        $id = $c->id;
        $p = "contract '$id'";
        if (isset($this->model['operations'][$id])) {
            $this->problems[] = "$p declared twice";

            return;
        }
        if (! preg_match('/^[a-z][a-z0-9]*(\.[a-z][a-z0-9_]*){2,}$/', $id)) {
            $this->problems[] = "$p: id must look like domain.noun.verb";
        }
        if (! in_array($c->sideEffects, ['none', 'idempotent', 'writes'], true)) {
            $this->problems[] = "$p: sideEffects must be none|idempotent|writes";
        }
        if (! in_array(strtoupper($c->method), ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'], true)) {
            $this->problems[] = "$p: method must be GET|POST|PUT|PATCH|DELETE";
        }
        if ($c->shadow && (! $c->shadowSafe || $c->sideEffects === 'writes' || strtoupper($c->method) !== 'GET')) {
            $this->problems[] = "$p: shadow needs shadowSafe: true, sideEffects other than writes, and a GET (§9)";
        }
        $parts = explode('.', $id);
        $name = $c->name ?? self::pascal(end($parts)).self::pascal($parts[count($parts) - 2]);
        $reqClass = $c->request ?? $class;
        $reqRc = new ReflectionClass($reqClass);
        $pathParams = [];
        preg_match_all('/\{(\w+)\}/', $c->path, $pp);
        $pathParams = $pp[1];

        $request = $name.'Request';
        $response = $name.'Response';
        $this->dto($reqClass, $request, true, true, strtoupper($c->method), $pathParams, $p);
        $this->dto($c->response, $response, false, true, null, [], $p);
        foreach ($pathParams as $param) {
            if (! in_array($param, array_column($this->model['dtos'][$request]['fields'], 'name'), true)) {
                $this->problems[] = "$p: path parameter {$param} has no property on ".$reqRc->getShortName();
            }
        }
        $errors = [];
        foreach ($reqRc->getAttributes(MapError::class) as $a) {
            $e = $a->newInstance();
            $errors[] = ['exception' => ltrim($e->exception, '\\'), 'status' => $e->status, 'code' => $e->code, 'message' => $e->message ?? self::reason($e->status)];
            if ($e->status < 400 || $e->status === 422 || $e->status > 599) {
                $this->problems[] = "$p: MapError status {$e->status} (use 4xx/5xx other than 422, which is validation)";
            }
        }
        $route = array_filter([
            'lane' => $c->lane, 'shadow' => $c->shadow ?: null, 'rate_limit' => $c->rateLimit, 'canary' => $c->canary, 'cache' => $c->cache,
        ], fn ($v) => $v !== null);
        $doc = $rc->getAttributes(Doc::class)[0] ?? ($reqRc->getAttributes(Doc::class)[0] ?? null);
        $this->model['operations'][$id] = [
            'id' => $id, 'name' => $name, 'method' => strtoupper($c->method), 'path' => $c->path, 'status' => $c->status,
            'sideEffects' => $c->sideEffects, 'shadowSafe' => $c->shadowSafe, 'timeoutMs' => $c->timeoutMs,
            'doc' => $doc?->newInstance()->text, 'request' => $request, 'response' => $response, 'pathParams' => $pathParams,
            'errors' => $errors, 'rules' => Rules::flatten($this->model, $request),
            'route' => isset($route['lane']) || count($route) > 0 ? $route : null,
            'handler' => $handlers[$id] ?? null,
            'requestClass' => $reqClass, 'responseClass' => $c->response,
            'source' => ['file' => Routes::rel($rc->getFileName()), 'line' => $rc->getStartLine()],
        ];
        if ($route && ! isset($route['lane'])) {
            $this->problems[] = "$p: shadow/canary/cache/rateLimit need lane: on the #[Contract] (the route map entry needs a lane)";
        }
    }

    /** @param  bool  $input  request side (rules, required/defaults); $top = the operation's own DTO (has `in`) */
    private function dto(string $class, string $alias, bool $input, bool $top, ?string $method, array $pathParams, string $ctx): void
    {
        if (isset($this->side[$alias]) && $this->side[$alias] !== $input) {
            $this->problems[] = "$ctx: $alias is used both in a request and in a response; give each side its own class";
        }
        $this->side[$alias] = $input;
        if (isset($this->model['dtos'][$alias])) {
            return;
        }
        if (! class_exists($class)) {
            $this->problems[] = "$ctx: class $class not found";

            return;
        }
        $rc = new ReflectionClass($class);
        $this->claim($alias, $class);
        $dto = ['doc' => ($rc->getAttributes(Doc::class)[0] ?? null)?->newInstance()->text, 'class' => $class, 'fields' => []];
        $this->model['dtos'][$alias] = &$dto;
        $ctor = $rc->getConstructor();
        foreach ($rc->getProperties(ReflectionProperty::IS_PUBLIC) as $prop) {
            if ($prop->isStatic()) {
                continue;
            }
            $dto['fields'][] = $this->field($prop, $ctor, $input, $top, $method, $pathParams, "$ctx / {$rc->getShortName()}::\${$prop->getName()}");
        }
        unset($dto);
    }

    private function field(ReflectionProperty $p, ?\ReflectionMethod $ctor, bool $input, bool $top, ?string $method, array $pathParams, string $ctx): array
    {
        $f = ($p->getAttributes(Field::class)[0] ?? null)?->newInstance();
        $t = $p->getType();
        if (! $t instanceof ReflectionNamedType) {
            $this->problems[] = "$ctx: needs one plain type (no union/intersection/untyped)";
            $t = null;
        }
        $nullable = ($t?->allowsNull() ?? false) || $p->getAttributes(Nullable::class) !== [];
        $type = $t ? $this->type($t->getName(), $f?->items, $ctx, $input) : ['k' => 'string'];
        [$has, $default] = $this->default($p, $ctor);
        $name = $p->getName();
        $in = null;
        if ($input && $top) {
            $in = $f?->in ?? (in_array($name, $pathParams, true) ? 'path' : (in_array($method, ['GET', 'DELETE'], true) ? 'query' : 'body'));
            if (! in_array($in, ['path', 'query', 'body'], true)) {
                $this->problems[] = "$ctx: in must be path|query|body";
            }
            if (in_array($name, $pathParams, true) && $in !== 'path') {
                $this->problems[] = "$ctx: path parameter must be in: 'path'";
            }
            if ($in !== 'body' && in_array($type['k'], ['list', 'dto'], true)) {
                $this->problems[] = "$ctx: lists and nested objects can only travel in the JSON body";
            }
            if ($in === 'path' && ($nullable || $has)) {
                $this->problems[] = "$ctx: a path parameter cannot be nullable or have a default";
            }
        }
        if ($input && $has && in_array($type['k'], ['dto', 'list'], true)) {
            $this->problems[] = "$ctx: defaults are only supported on scalar and enum fields";
        }
        if ($input && ! $top && $has) {
            $this->problems[] = "$ctx: defaults are only supported on the request's own fields";
        }
        $required = $input ? (! $nullable && ! $has) : true;
        $field = [
            'name' => $name, 'type' => $type, 'nullable' => $nullable, 'required' => $required, 'in' => $in,
            'default' => $has ? ['value' => $default] : null,
            'doc' => ($p->getAttributes(Doc::class)[0] ?? null)?->newInstance()->text,
            'example' => $f?->example,
            'rules' => null,
        ];
        if ($input) {
            $field['rules'] = Rules::own($field + ['in' => $in ?? 'body'], $f?->rules);
            foreach (Rules::unknown($field['rules']) as $rule) {
                $this->problems[] = "$ctx: unknown validation rule '$rule' (the Rust and Go lanes do not know it)";
            }
        } elseif ($f?->rules !== null) {
            $this->problems[] = "$ctx: rules only apply to request fields";
        }

        return $field;
    }

    private function type(string $n, ?string $items, string $ctx, bool $input): array
    {
        if (isset(self::SCALARS[$n])) {
            return ['k' => $n];
        }
        if ($n === 'array') {
            if ($items === null) {
                $this->problems[] = "$ctx: array needs #[Field(items: ...)]";

                return ['k' => 'list', 'items' => ['k' => 'string']];
            }

            return ['k' => 'list', 'items' => $this->type($items, null, $ctx, $input)];
        }
        if (enum_exists($n)) {
            $re = new ReflectionEnum($n);
            if (! $re->isBacked()) {
                $this->problems[] = "$ctx: enum $n must be backed";

                return ['k' => 'string'];
            }
            $alias = $re->getShortName();
            $this->claim($alias, $n);
            $this->model['enums'][$alias] ??= [
                'doc' => ($re->getAttributes(Doc::class)[0] ?? null)?->newInstance()->text, 'class' => $n,
                'backing' => (string) $re->getBackingType(),
                'cases' => array_map(fn ($c) => ['name' => $c->getName(), 'value' => $c->getBackingValue()], $re->getCases()),
            ];

            return ['k' => 'enum', 'ref' => $alias];
        }
        if (class_exists($n)) {
            $alias = (new ReflectionClass($n))->getShortName();
            $this->dto($n, $alias, $input, false, null, [], $ctx);

            return ['k' => 'dto', 'ref' => $alias];
        }
        $this->problems[] = "$ctx: unsupported type $n";

        return ['k' => 'string'];
    }

    /** @return array{0:bool,1:mixed} */
    private function default(ReflectionProperty $p, ?\ReflectionMethod $ctor): array
    {
        if ($p->isPromoted() && $ctor) {
            foreach ($ctor->getParameters() as $param) {
                if ($param->getName() === $p->getName()) {
                    return $param->isDefaultValueAvailable() ? [true, self::plain($param->getDefaultValue())] : [false, null];
                }
            }
        }

        return $p->hasDefaultValue() ? [true, self::plain($p->getDefaultValue())] : [false, null];
    }

    private static function plain(mixed $v): mixed
    {
        return $v instanceof BackedEnum ? $v->value : $v;
    }

    private function claim(string $alias, string $class): void
    {
        if (isset($this->names[$alias]) && $this->names[$alias] !== $class) {
            $this->problems[] = "type name $alias is used by both {$this->names[$alias]} and $class; generated code needs unique short names";
        }
        $this->names[$alias] = $class;
    }

    public static function pascal(string $s): string
    {
        return str_replace(' ', '', ucwords(str_replace(['_', '-'], ' ', $s)));
    }

    public static function snake(string $s): string
    {
        return strtolower(preg_replace('/(?<!^)[A-Z]/', '_$0', $s));
    }

    public static function reason(int $status): string
    {
        return \Symfony\Component\HttpFoundation\Response::$statusTexts[$status] ?? 'Error';
    }
}
