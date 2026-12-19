# Livewire stays on PHP

Livewire pages keep running on PHP while your other routes move to Rust or Go. You do not have to do anything, except in the one case below.

::: info At a glance
- **Does:** keeps Livewire pages on PHP by themselves while your other routes move.
- **Need it when:** a Blade page embeds a Livewire component such as `<livewire:stats />`.
- **Start with:** add the page to `'pins'` in `config/laneshift.php`, then `php artisan laneshift:export-config`.
:::

## Set it up in 5 minutes

Only a Blade page that embeds a Livewire component needs this. Name the page:

1. Preview, which writes nothing: `php artisan laneshift:add livewire --route=/dashboard --dry-run`
2. Apply it: `php artisan laneshift:add livewire --route=/dashboard`. It adds `'pins' => ['/dashboard']` to `config/laneshift.php` and runs `laneshift:export-config`. Without `--route` it changes nothing and says which page it needs.
3. Check it: `grep -A4 '"pins"' storage/laneshift/config.json` shows the page with `"reason": "livewire"`.
4. Undo: remove `'/dashboard'` from `pins` and run `php artisan laneshift:export-config`.

## Do this

If a Blade page embeds a component (`<livewire:stats />`), pin that page to PHP, then run `php artisan laneshift:export-config`:

```php
// config/laneshift.php
'pins' => ['/dashboard'],
```

This is PHP config only. Rust and Go lanes need no code.

You need the pin only when something would send that page to a lane: a route rule whose glob covers it (`/dash*`), or `fallback_lane` set to `rust` or `go`. With the default `fallback_lane` of `php` and no such rule, a Blade page is already served by PHP and needs no pin. Livewire's own routes and every page route that is a Livewire component (`Route::get('/counter', Counter::class)`) are pinned for you.

Run it end to end in a throwaway app with Livewire installed: `composer require livewire/livewire`, a component made with Livewire's `make:livewire counter` command, a Blade view with `<livewire:counter />` served at `/dashboard`, `'fallback_lane' => 'rust'` in `config/laneshift.php`, then the `'pins'` line above, `php artisan laneshift:export-config` and `php artisan laneshift:dev`.

## Check it works

```bash
php artisan laneshift:doctor
```

Look for `✔ Livewire routes stay on php`. Without the `pins` line, `/dashboard` answered `404` from `X-Laneshift-Lane: rust` in that app. With it the page comes from PHP, and a `wire:click` request to `/livewire-<hash>/update` answers with `X-Laneshift-Lane: php` and `X-Laneshift-Pinned: livewire` (a pin you wrote in `pins` carries the same `livewire` header).

The doctor prints (your lane lines and pin count may differ):

```text
✔ config valid
✔ APP_KEY present
✔ session driver 'redis' supported
✔ table failed_jobs
✔ table migrations
✔ contracts generated files in sync
✔ lane rust health (http://127.0.0.1:7001)
✔ lane go health (http://127.0.0.1:7002)
✔ Livewire routes stay on php (5 pinned)
✔ exported config.json in sync
All good
```

::: warning Common mistakes
- **A Blade page with `<livewire:... />` goes to the wrong lane** — the router cannot see inside the view. List the page in `pins`. [The one case that is yours](#the-one-case-that-is-yours)
- **A lane tries to dispatch a Livewire event or take an upload** — it cannot. Use a broadcast, and keep `WithFileUploads` on PHP. [Not covered](#not-covered)
:::

## Try it

Pick a set of routes, change the fallback lane, and see which requests stay on PHP.

<TryIt>

<LivewirePins/>

</TryIt>

:::: details How it matches Laravel

A Livewire component is a PHP object. Its state lives on the server, travels to the browser as a signed snapshot, and every `wire:click` posts that snapshot back to `/livewire/update` to be hydrated, changed and rendered by PHP. Rust and Go cannot do that, so laneshift does not try: **Livewire traffic is pinned to PHP**, and the rest of the page can still be fast.

### What is pinned, and why

The proxy keeps a list of pins. A request that matches one goes to PHP before the route map, the canary, shadowing and the [fallback lane](/features/shadow#fallback-lane) are even looked at. (Login, logout and password routes are pinned too: see [sessions](/features/sessions).) Two kinds of Livewire pin:

- **Built in, always on** (compiled into the proxy, so an old or broken `config.json` cannot unpin them): `/livewire*/update`, `/livewire*/upload-file`, `/livewire*/preview-file/*`, and Livewire's JavaScript, `/livewire*/livewire.js`, `livewire.min.js`, `livewire.min.js.map`, `livewire.csp.min.js` (and its `.map`), and Livewire 4's `/livewire*/js/*` and `/livewire*/css/*`. The `*` also matches Livewire 3.6's hashed prefix, `/livewire-<hash>/update`.
- **Exported from your router.** `php artisan laneshift:export-config` reads the real router and writes `pins` into `config.json`: every route Livewire registered (at its actual URI, so `Livewire::setUpdateRoute()` is followed) and every page route whose action is a Livewire component (`Route::get('/counter', Counter::class)`, Volt pages, any class that extends `Livewire\Component`). `{param}` becomes `*`.

A pinned response carries `X-Laneshift-Lane: php` and `X-Laneshift-Pinned: livewire`. Even a route-map rule that sends a pinned path to Rust is ignored by the proxy (the edge rate limit of that rule still applies); `laneshift:doctor` tells you the rule is wrong.

::: info Livewire 3 and 4
Livewire 4 (checked with 4.4.13) adds `GET /livewire-<hash>/js/{component}.js`, `css/{component}.css` and `css/{component}.global.css`, which a component with its own script or style loads. They are pinned like the other Livewire routes: exported from the real route list, built into the proxy, and part of the generated nginx, Apache, Caddy and Traefik rules. Livewire 3 needs nothing extra. In a Livewire 4 app with `fallback_lane` set to `rust`, the page, `livewire.js`, `js/counter.js`, `css/counter.css` and the `wire:click` update POST (driven by Chrome) all answered `200` from `X-Laneshift-Lane: php` with `X-Laneshift-Pinned: livewire`.
:::

### The one case that is yours

A Blade page that embeds `<livewire:stats />` is an ordinary route: the router cannot see inside the view. List it yourself:

```php
// config/laneshift.php
'pins' => ['/dashboard'],           // or ['path' => '/dashboard', 'methods' => ['GET']]
```

Forget it and, with `fallback_lane` set to `rust`, `/dashboard` would be sent to Rust, which has no idea what a Blade view is. The widget under Try it has a preset for exactly that.

### Doctor and suggest

```
✘ route '/counter*' → rust matches Livewire route /counter; the proxy pins it to php anyway, so narrow the rule (e.g. '/counter/api/*') or remove it
✔ Livewire routes stay on php (9 pinned)
```

`laneshift:doctor` fails when a rule with a non-PHP lane overlaps a Livewire pin (path and method). `laneshift:suggest` does not rank Livewire routes: it lists them as `pinned: Livewire` after the ranked ones (`--json`: entries with `"pinned": "Livewire"` and no score). `laneshift:make:lane` prints the same warning when the new lane's route overlaps a pin.

### What works from a Livewire page

Anything that is not a Livewire route is a normal route, so a lane can serve it. The session cookie and the CSRF token are the ones Laravel already uses: the token Livewire's script carries (`data-csrf`) and the `<meta name="csrf-token">` are the session `_token`, which a lane checks from the `X-CSRF-TOKEN` header ([sessions](/features/sessions)).

```blade
<div wire:ignore x-data="{ rows: [] }"
     x-init="rows = (await (await fetch('/search?q=lamp', {
        headers: { 'X-CSRF-TOKEN': document.querySelector('meta[name=csrf-token]').content, Accept: 'application/json' },
        credentials: 'same-origin' })).json()).results">
  <template x-for="p in rows"><li x-text="p.name"></li></template>
</div>
```

`wire:ignore` keeps Livewire from morphing the Alpine part. Try it in the demo at `/demo/livewire`: a real Livewire v3 counter on PHP next to a product list answered by Rust, with a table of what the proxy did for each request.

### Moving a heavy endpoint to a lane

1. Find the slow call: a `wire:init` loader, a computed property that runs a big query, or an export button. `php artisan laneshift:suggest` lists non-Livewire candidates.
2. Move that work out of the component into a plain route (a controller returning JSON or an HTML fragment).
3. Call it with `fetch()` (or `$wire.$js`) and the CSRF header above; render the result with Alpine or Livewire's `wire:model`.
4. Map the route to a lane, [shadow it](/features/shadow#shadow-requests), then switch it over. Livewire keeps owning the component; the lane owns the number crunching.

### Not covered

Lanes cannot dispatch Livewire events or push into a component (use a [broadcast](/features/storage#broadcasting) and `Echo` listeners), and Livewire file uploads (`WithFileUploads`) stay on PHP.

::::
