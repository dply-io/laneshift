<?php

use Illuminate\Support\Facades\Http;
use Laneshift\Contracts\Differ;
use Laneshift\Contracts\Generator;
use Laneshift\Contracts\Normalize;
use Laneshift\Contracts\OpenApi;
use Laneshift\Contracts\Reader;
use Laneshift\Contracts\Tester;
use Laneshift\RouteMap;

function model(): array
{
    return Reader::read(config('laneshift'));
}

it('reads contracts into a model with types, rules and errors', function () {
    $m = model();
    $f = $m['operations']['shop.widget.find'];
    expect($f['name'])->toBe('FindWidget')
        ->and($f['request'])->toBe('FindWidgetRequest')
        ->and($f['rules'])->toBe(['id' => 'required|integer|min:1', 'page' => 'sometimes|integer'])
        ->and($f['errors'][0])->toMatchArray(['status' => 404, 'code' => 'widget.not_found'])
        ->and($m['enums']['Color']['cases'])->toBe([['name' => 'Red', 'value' => 'red'], ['name' => 'Blue', 'value' => 'blue']]);
    $c = $m['operations']['shop.widget.create'];
    expect($c['rules'])->toMatchArray(['label' => 'required|string|min:3', 'color' => 'required|string|in:red,blue', 'parts' => 'required|array|min:1', 'parts.*.sku' => 'required|string', 'parts.*.qty' => 'required|integer'])
        ->and(collect($m['dtos']['FindWidgetRequest']['fields'])->firstWhere('name', 'id')['in'])->toBe('path')
        ->and(collect($m['dtos']['FindWidgetRequest']['fields'])->firstWhere('name', 'page')['in'])->toBe('query')
        ->and(collect($m['dtos']['CreateWidgetRequest']['fields'])->firstWhere('name', 'label')['in'])->toBe('body')
        ->and(collect($m['dtos']['FindWidgetResponse']['fields'])->firstWhere('name', 'label')['nullable'])->toBeTrue();
});

it('rejects bad contracts', function () {
    $dir = storage_path('laneshift/bad');
    @mkdir($dir, 0775, true);
    file_put_contents("$dir/Bad.php", <<<'PHP'
    <?php
    namespace BadContracts;
    use Laneshift\Attributes\Contract;
    #[Contract('x.y.z', method: 'POST', path: '/x/{nope}', response: BadRes::class, sideEffects: 'writes', shadow: true)]
    final class BadReq { public int|string $a; public array $list; }
    final class BadRes { public int $a; }
    PHP);
    config()->set('laneshift.contracts.paths', [$dir]);
    expect(fn () => Reader::read(config('laneshift')))->toThrow(InvalidArgumentException::class, 'shadow needs shadowSafe');
});

it('emits OpenAPI 3.1 with schemas, status codes and rules', function () {
    $doc = OpenApi::build(model());
    expect($doc['openapi'])->toBe('3.1.0')
        ->and($doc['paths']['/t/widgets/{id}']['get']['operationId'])->toBe('shop.widget.find')
        ->and(array_keys($doc['paths']['/t/widgets/{id}']['get']['responses']))->toBe([200, 422, 404])
        ->and($doc['paths']['/t/widgets']['post']['responses'])->toHaveKey('201')
        ->and($doc['components']['schemas']['FindWidgetResponse']['properties']['label']['type'])->toBe(['string', 'null'])
        ->and($doc['components']['schemas']['Color']['enum'])->toBe(['red', 'blue'])
        ->and($doc['components']['schemas']['FindWidgetResponse']['required'])->toContain('weight');
});

it('serves #[Handles] classes from PHP with Laravel-shaped errors', function () {
    $this->getJson('/t/widgets/5?page=2')->assertOk()->assertExactJson(['id' => 5, 'label' => null, 'color' => 'blue', 'weight' => 2.0, 'parts' => [], 'tags' => ['a']]);
    $this->getJson('/t/widgets/500')->assertStatus(404)->assertExactJson(['message' => 'Widget 500 was not found.', 'code' => 'widget.not_found']);
    $this->getJson('/t/widgets/abc')->assertStatus(422)->assertJsonPath('errors.id.0', 'The id field must be an integer.')->assertJsonPath('message', 'The id field must be an integer.');
    $this->postJson('/t/widgets', ['label' => 'ab', 'color' => 'green', 'parts' => [['sku' => 'a']]])->assertStatus(422)
        ->assertJsonValidationErrors(['label', 'color', 'parts.0.qty']);
    $this->postJson('/t/widgets', ['label' => 'abc', 'color' => 'red', 'parts' => [['sku' => 's', 'qty' => 2]]])->assertCreated()
        ->assertJsonPath('parts.0.qty', 2)->assertJsonPath('color', 'red');
});

it('wires contract lane/shadow/cache into the route map like #[Lane]', function () {
    $m = RouteMap::fromConfig();
    $r = collect($m->routes())->firstWhere('path', '/t/widgets/*');
    expect($r)->toMatchArray(['lane' => 'rust', 'methods' => ['GET'], 'shadow' => true, 'cache' => ['ttl' => 30, 'tags' => ['widgets']]])
        ->and($r['source']['kind'])->toBe('contract')
        ->and($m->laneFor('/t/widgets/9'))->toBe('rust')
        ->and($m->laneFor('/t/widgets', 'POST'))->toBe('php');
    $this->artisan('laneshift:routes')->expectsOutputToContain('Widgets.php')->assertSuccessful();
});

it('generates and checks artifacts', function () {
    $this->artisan('laneshift:contracts:generate', ['--check' => true])->assertFailed();
    $this->artisan('laneshift:contracts:generate')->assertSuccessful();
    expect(storage_path('laneshift/contracts/openapi.json'))->toBeFile()
        ->and(storage_path('laneshift/contracts/php/CreateWidgetRequest.php'))->toBeFile();
    $this->artisan('laneshift:contracts:generate', ['--check' => true])->assertSuccessful();
    file_put_contents(storage_path('laneshift/contracts/openapi.json'), '{}');
    $this->artisan('laneshift:contracts:generate', ['--check' => true])->assertFailed();
    $php = file_get_contents(storage_path('laneshift/contracts/php/CreateWidgetRequest.php'));
    expect($php)->toContain("'parts.*.qty' => 'required|integer'")->toContain("OPERATION = 'shop.widget.create'");
});

function mutated(callable $f): array
{
    $doc = json_decode(json_encode(OpenApi::build(model())), true);

    return $f($doc);
}

it('reports breaking changes between schema versions', function () {
    $old = json_decode(json_encode(OpenApi::build(model())), true);
    expect(Differ::diff($old, $old))->toBe([]);

    $new = $old;
    unset($new['components']['schemas']['FindWidgetResponse']['properties']['weight']);
    $new['components']['schemas']['FindWidgetResponse']['properties']['mass'] = ['type' => 'number'];
    $new['components']['schemas']['CreateWidgetRequest']['properties']['size'] = ['type' => 'integer'];
    $new['components']['schemas']['CreateWidgetRequest']['required'][] = 'size';
    $new['components']['schemas']['FindWidgetResponse']['properties']['id']['type'] = 'string';
    $new['components']['schemas']['FindWidgetResponse']['properties']['color'] = ['$ref' => '#/components/schemas/Color'];
    $new['components']['schemas']['Color']['enum'] = ['red'];
    $new['paths']['/t/widgets/{id}']['get']['responses']['410'] = $new['paths']['/t/widgets/{id}']['get']['responses']['404'];
    unset($new['paths']['/t/widgets/{id}']['get']['responses']['404']);
    $new['paths']['/t/widgets']['post']['responses']['200'] = $new['paths']['/t/widgets']['post']['responses']['201'];
    unset($new['paths']['/t/widgets']['post']['responses']['201']);
    $msgs = collect(Differ::diff($old, $new))->where('level', 'breaking')->pluck('message')->implode("\n");
    expect($msgs)->toContain('response field weight removed (renamed to mass?)')
        ->toContain('new required request field size')
        ->toContain('response field id type changed integer -> string')
        ->toContain('error status 404 removed')
        ->toContain('success status changed 201 -> 200')
        ->and(Differ::breaking(Differ::diff($old, $new)))->toBeTrue();
    // additive changes are not breaking
    $add = $old;
    $add['components']['schemas']['FindWidgetResponse']['properties']['extra'] = ['type' => 'string'];
    $add['components']['schemas']['CreateWidgetRequest']['properties']['opt'] = ['type' => 'string'];
    expect(Differ::breaking(Differ::diff($old, $add)))->toBeFalse();
});

it('diff command exits non-zero on breaking changes', function () {
    $this->artisan('laneshift:contracts:generate')->assertSuccessful();
    $path = storage_path('laneshift/contracts/openapi.json');
    $doc = json_decode(file_get_contents($path), true);
    unset($doc['components']['schemas']['FindWidgetResponse']['properties']['tags']);
    file_put_contents(storage_path('laneshift/old.json'), json_encode($doc));
    // old has one field fewer than the current classes -> adding is fine
    $this->artisan('laneshift:contracts:diff', ['old' => storage_path('laneshift/old.json')])->assertSuccessful();
    // the reverse (field present in old, gone in new) breaks
    $this->artisan('laneshift:contracts:diff', ['old' => $path, 'new' => storage_path('laneshift/old.json')])->expectsOutputToContain('response field tags removed')->assertFailed();
});

it('normalizes JSON for lane comparison', function () {
    $a = Normalize::body(['b' => 1.0, 'a' => ['x' => 2, 'id' => 9], 'd' => [['id' => 1, 'k' => 1], ['id' => 2, 'k' => 1]]], ['$.a.id', '$.d[*].id']);
    expect($a)->toBe(['a' => ['x' => 2], 'b' => 1, 'd' => [['k' => 1], ['k' => 1]]]);
});

it('runs the cross-lane matrix over HTTP with forced lanes and flags a differing lane', function () {
    Http::fake(function ($req) {
        $lane = $req->header('X-Laneshift-Force-Lane')[0];
        $id = (int) basename(parse_url($req->url(), PHP_URL_PATH));
        $h = ['X-Laneshift-Forced' => $lane];
        if (str_contains($req->url(), 'abc') || $req->method() === 'POST' && empty($req->data()['label'])) {
            return Http::response(['message' => 'The id field must be an integer.', 'errors' => ['id' => ['The id field must be an integer.']]], 422, $h);
        }
        if ($id > 100) {
            return Http::response(['message' => 'Widget 99999 was not found.', 'code' => 'widget.not_found'], 404, $h);
        }

        return Http::response(['id' => $id, 'weight' => $lane === 'go' ? 3.0 : 2.0], 200, $h);
    });
    $m = Tester::run(model(), 'http://proxy.test', ['php', 'rust', 'go'], null, 'shop.widget.find');
    expect($m['ok'])->toBeFalse();
    $ok = collect($m['rows'])->firstWhere('case', 'unknown id');
    expect($ok['cells']['go']['ok'])->toBeTrue();
    $valid = collect($m['rows'])->firstWhere('case', 'valid sample');
    expect($valid['cells']['php']['ok'])->toBeTrue()->and($valid['cells']['go']['ok'])->toBeFalse()->and($valid['cells']['go']['reason'])->toContain('$.weight');
    Http::assertSent(fn ($r) => $r->hasHeader('X-Laneshift-Force-Lane'));
});

it('fails the matrix when the proxy ignores the forced-lane header', function () {
    Http::fake(['*' => Http::response(['id' => 1], 200)]);
    $m = Tester::run(model(), 'http://proxy.test', ['php', 'rust'], null, 'shop.widget.find');
    expect($m['rows'][0]['cells']['php']['reason'])->toContain('did not honour');
});

it('fails a cell when the proxy failed the forced lane over to PHP', function () {
    Http::fake(function ($req) {
        $lane = $req->header('X-Laneshift-Force-Lane')[0];
        $h = ['X-Laneshift-Forced' => $lane] + ($lane === 'rust' ? ['X-Laneshift-Failover' => 'rust', 'X-Laneshift-Lane' => 'php'] : []);

        return Http::response(['id' => 1], 200, $h);
    });
    $m = Tester::run(model(), 'http://proxy.test', ['php', 'rust'], null, 'shop.widget.find');
    expect($m['rows'][0]['cells']['php']['ok'])->toBeTrue()
        ->and($m['rows'][0]['cells']['rust']['ok'])->toBeFalse()
        ->and($m['rows'][0]['cells']['rust']['reason'])->toContain('failed and PHP answered');
});

it('exports allow_force_lane only when enabled', function () {
    expect(RouteMap::fromConfig()->export())->not->toHaveKey('allow_force_lane');
    config()->set('laneshift.allow_force_lane', true);
    expect(RouteMap::fromConfig()->export()['allow_force_lane'])->toBeTrue();
});
