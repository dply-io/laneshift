# Dev server

One command starts PHP, your lanes and the proxy, with all their output in one place. Use it for local work.

::: info At a glance
- **Does:** starts PHP, your lanes and the proxy together and shows their output in one place.
- **Need it when:** you are working on the app on your own machine.
- **Start with:** `php artisan laneshift:dev`
:::

## Do this

See [Before you start](/quick-start#before-you-start) (the proxy has to be built and on your `PATH`), then:

```bash
php artisan laneshift:dev
```

## Check it works

Open `http://127.0.0.1:8080`. Each log line starts with `[php]`, `[rust]`, `[go]` or `[proxy]`. Only lanes that a route uses are started.

::: warning Common mistakes
- **A lane did not start** — `laneshift:dev` only starts lanes that a route uses. Add a route that points at it. [Limits](/reference/limits#dev-server)
:::

## Try it

Filter the log by lane or follow one request id.

<TryIt>

<DevLogPlayer/>

</TryIt>

:::: details How it matches Laravel

`php artisan laneshift:dev` starts `artisan serve`, every lane in use and the proxy with one multiplexed log. Each line is prefixed with the process name, `[php]`, `[rust]`, `[go]`, `[proxy]`.

Flags: `--no-serve` skips `artisan serve`, `--no-proxy` skips the proxy. Commands and working directories come from `dev` in `config/laneshift.php`.

::::
