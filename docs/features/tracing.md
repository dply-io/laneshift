# Tracing and JSON logs

Every request gets one id that shows up in the proxy's log and in each lane's log. Use it to follow a slow or failed request from start to end.

::: info At a glance
- **Does:** gives each request one id that appears in the proxy log and in every lane's log.
- **Need it when:** a request is slow or fails and you need to follow it from start to end.
- **Start with:** add the tracing middleware to each lane, such as `LaneshiftContext` in PHP.
:::

## Set it up in 5 minutes

The lane side is generated; the PHP `LaneshiftContext` middleware is yours to add (below).

1. Preview: `php artisan laneshift:add tracing --dry-run` prints the lane file it would write and every edit.
2. Apply it: `php artisan laneshift:add tracing`. It adds the route `/lane-demo/tracing/*` and writes `lanes/<lane>/feature_tracing.go` or `lanes/<lane>/src/feature_tracing.rs`, registers it at the lane's `// laneshift:features` marker and adds the `laneshift` module or crate (see [`laneshift:add`](/features/add#lane-code)). In a Go lane it wraps every route of the lane in the tracing middleware, so each request gets the proxy's request id and a JSON log line. A Rust starter lane has no middleware layer: the file logs and answers the id on the demo route, and shows the two calls (`TraceContext::from_headers`, `trace::log`) to copy into your own handlers.
3. Check it: `curl -si -H 'X-Laneshift-Request-Id: demo-1' http://127.0.0.1:8080/lane-demo/tracing/x`. On a generated Go and a generated Rust lane the body carried `"request_id":"demo-1"` and a `trace_id`, both lanes echoed `X-Laneshift-Request-Id: demo-1` as a header, and the Rust lane printed a JSON log line holding the same `request_id` (the Go lane prints a `request` log line with a `request_id` for every request). [Check it works](#check-it-works) has the proxy side.
4. Undo: delete the lane file, the registration line and the route line the command printed. The PHP middleware, if you added it, is yours to remove.

## Do this

The proxy does its part by itself: it gives every request an id and writes one JSON line per request to its access log (stdout under `laneshift:dev`). Add this to each lane so the lane's own log lines carry the same id:

::: code-group
```php [PHP]
// app/Http/Middleware/LaneshiftContext.php  (php artisan make:middleware LaneshiftContext)
namespace App\Http\Middleware;

use Closure;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Log;

class LaneshiftContext
{
    public function handle(Request $request, Closure $next)
    {
        Log::shareContext([
            'request_id' => $request->header('X-Laneshift-Request-Id'),
            'traceparent' => $request->header('traceparent'),
        ]);

        return $next($request);
    }
}

// bootstrap/app.php: register it for every request
//   ->withMiddleware(function (Middleware $middleware) {
//       $middleware->append(\App\Http\Middleware\LaneshiftContext::class);
//   })
```
```rust [Rust]
// Cargo.toml: laneshift = { version = "…", features = ["axum"] }
let router = router.layer(axum::middleware::from_fn(laneshift::axum_support::trace_layer));
```
```go [Go]
tr, shutdown, err := laneshift.NewTracingFromConfig(cfg, "go", os.Stdout)
if err != nil {
	return err
}
defer shutdown(context.Background())
return http.ListenAndServe("127.0.0.1:7002", tr.Middleware(mux))
```
:::

`Log::shareContext` needs Laravel 11 or newer. In Go, `cfg` comes from `laneshift.LoadConfig("")` (it reads `LANESHIFT_CONFIG`) and `mux` is your `http.ServeMux`; in Rust, `router` is your axum `Router` (see the full examples below). A [`make:lane`](/features/make-lane) lane has no tracing: add the layer or middleware to it as above, then restart `laneshift:dev`.

## Check it works

```bash
curl -s -D - -o /dev/null http://127.0.0.1:8080/report | grep -iE '^(traceparent|x-laneshift)'   # any route of yours
```

The answer has an `X-Laneshift-Request-Id` header, something like this (a lane that has the tracing layer also returns its own `traceparent`):

```text
Traceparent: 00-406c2a656ab0bc96328ff685bb183f27-15247aff55d3f511-01
X-Laneshift-Lane: rust
X-Laneshift-Request-Id: 1a790e1f1a0f0cad51e6442b25076892
X-Laneshift-Trace-Id: 406c2a656ab0bc96328ff685bb183f27
```

Search your logs for the request id: it is in the proxy's access log and in the lane's log. Under `laneshift:dev` all of them print in one terminal, so `laneshift:dev | grep 1a790e1f1a0f0cad51e6442b25076892` shows the whole request (lines shortened here):

```text
[rust]  {"ts":"…","level":"info","lane":"rust","msg":"building report","request_id":"1a790e1f…","trace_id":"406c2a65…","span_id":"15247aff55d3f511","rows":120}
[rust]  {"ts":"…","level":"info","lane":"rust","msg":"request","request_id":"1a790e1f…","trace_id":"406c2a65…","span_id":"15247aff55d3f511","method":"GET","path":"/report","status":200,"ms":0.13,"parent_span_id":"b5003b89645223f4"}
[proxy] {"ts":"…","request_id":"1a790e1f…","trace_id":"406c2a65…","span_id":"b5003b89645223f4","method":"GET","path":"/report","status":200,"duration_ms":0.573,"lane":"rust","route":"/report","kind":"http"}
```

The lane's `parent_span_id` is the proxy's `span_id`: that is how the two lines belong to one trace. A PHP route shows it in `storage/logs/laravel.log`, on any line logged during the request:

```text
[2026-12-17 14:45:19] local.INFO: building report {"request_id":"0e0c4290ffd8d8fe6dbd6467f3ed01ea","traceparent":"00-31a771fed904ee4ff97568734f501c5c-8369ef35bddf1752-01"}
```

::: warning Common mistakes
- **`"request_id":null` in `laravel.log`** — the request did not come through the proxy (you called PHP's own port), or the middleware is not registered in `bootstrap/app.php`.
- **No `trace_id` in lane logs** — scaffolded lanes have no tracing. Add the layer or middleware. [Limits](/reference/limits#tracing-and-json-logs)
- **Spans are missing** — both lanes export only sampled spans, skip the health probe and any `LANESHIFT_TRACE_SKIP_PATHS`, and Go drops new spans when its queue of 2048 is full. [Limits](/reference/limits#tracing-and-json-logs)
:::

## Try it

Pick a request and see where its time went, lane by lane.

<TryIt>

<TraceWaterfall/>

</TryIt>

:::: details How it matches Laravel

One request, one id, one trace, across the proxy, the lane and whatever the lane calls next.

```
client ─► laneshift-proxy ─► lane ─► PHP / another lane
          │ request id + traceparent │ child span, same trace id
          │ one JSON access-log line │ one JSON log line per request
```

### What travels

| Header | Who sets it | Rule |
|---|---|---|
| `X-Laneshift-Request-Id` | proxy | An inbound valid one is kept, otherwise minted. Lanes mint a UUID if it is missing or malformed (empty, over 128 chars, non-printable). |
| `traceparent` | proxy, then each lane | `00-<32 hex trace>-<16 hex span>-<flags>`. A valid inbound one is joined: same trace id and flags, new span id. Malformed, version `ff` and all-zero ids count as absent. `tracestate` is passed through. |
| `X-Laneshift-Trace-Id`, `X-Laneshift-Lane` | proxy | Echoed to the client. |

A lane continues the trace as a **child span** (new span id, the caller's span as parent, flags kept), echoes `X-Laneshift-Request-Id` and its own `traceparent` on the response, and puts both headers on every outgoing HTTP call. Shadow requests share the trace under their own span.

### Full examples

::: code-group
```php [PHP]
// Laravel needs no package code: read the headers the proxy added and put them in your logs.
// app/Http/Middleware/LaneshiftContext.php
public function handle(Request $request, Closure $next)
{
    Log::shareContext([
        'request_id' => $request->header('X-Laneshift-Request-Id'),
        'traceparent' => $request->header('traceparent'),
    ]);

    return $next($request);
}
```
```rust [Rust]
use axum::{middleware, routing::get, Extension, Json, Router};
use laneshift::trace::{self, TraceContext};
use serde_json::json;

async fn report(Extension(ctx): Extension<TraceContext>) -> Json<serde_json::Value> {
    // one JSON line on stdout: ts, level, lane, msg, request_id, trace_id, span_id + your fields
    trace::log("info", &ctx, "building report", json!({ "rows": 120 }));
    Json(json!({ "request_id": ctx.request_id, "trace_id": ctx.trace_id, "span_id": ctx.span_id }))
}

fn app() -> Router {
    Router::new()
        .route("/report", get(report))
        // adopts or creates the ids, echoes both headers, logs the request, exports a span when OTLP is set
        .layer(middleware::from_fn(laneshift::axum_support::trace_layer))
}

// Calling another service: copy the identity onto the outgoing headers (child span via ctx.child()).
fn outgoing(ctx: &TraceContext) -> http::HeaderMap {
    let mut h = http::HeaderMap::new();
    ctx.child().inject(&mut h);
    h
}
```
```go [Go]
import (
	"context"
	"log"
	"net/http"
	"os"

	laneshift "github.com/dply-io/laneshift/go"
)

func serve(cfg *laneshift.Config, mux *http.ServeMux) error {
	tr, shutdown, err := laneshift.NewTracingFromConfig(cfg, "go", os.Stdout) // JSON logs to stdout; OTLP if configured
	if err != nil {
		return err
	}
	defer shutdown(context.Background()) // flushes queued spans

	client := &http.Client{Transport: tr.RoundTripper(nil)} // client child span + traceparent on outgoing calls

	mux.HandleFunc("GET /report", func(w http.ResponseWriter, r *http.Request) {
		// carries trace_id, span_id and request_id automatically
		laneshift.LoggerFromContext(r.Context()).InfoContext(r.Context(), "building report", "rows", 120)
		req, _ := http.NewRequestWithContext(r.Context(), "GET", "http://127.0.0.1:8000/internal/totals", nil)
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
		}
	})
	log.Println("listening")
	return http.ListenAndServe("127.0.0.1:7002", tr.Middleware(mux)) // sets ids, echoes headers, one access-log line
}
```
:::

### JSON logs

Every lane prints one JSON object per line.

- **Rust** (`trace::log`): `ts`, `level`, `lane`, `msg`, `request_id`, `trace_id`, `span_id` plus your fields. The request line adds `method`, `path`, `status`, `ms`, `parent_span_id`. `trace::recent_logs(Some(id))` returns the last 200 lines, newest last, for a debug page.
- **Go** (`slog`): `time`, `level`, `msg`, `lane`, then `request_id`, `trace_id`, `span_id` whenever the context carries a span. `LANESHIFT_LOG_LEVEL` (`debug|info|warn|error`) sets the level.
- The lane access logs never contain the query string. Both lanes skip `/__laneshift/health`: no log line, no span (the ids are still echoed). Add more exact paths with `LANESHIFT_TRACE_SKIP_PATHS=/ping,/metrics`; Go also reads `tracing.skip_paths` and has `Tracing.SkipPaths`.

### The proxy's access log

`--access-log` is `-` (stdout, default), `off`, or a file that is appended to. One object per request:

`ts, request_id, trace_id, span_id, parent_span_id, method, path, query, status, bytes, duration_ms, lane, route, remote, user_agent, kind, rate_limited, shadow, error`

`kind` is `http`, `sse` or `websocket`. The proxy keeps query parameter **names** but replaces every value with a short hash, so reports stay comparable without storing tokens or personal data.

### OpenTelemetry export

Optional, OTLP/HTTP JSON (`POST <endpoint>/v1/traces`, hex ids, nanosecond strings). It turns on when an endpoint is set.

| Setting | Rust | Go |
|---|---|---|
| Endpoint | `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` (full URL) or `OTEL_EXPORTER_OTLP_ENDPOINT` (`/v1/traces` is appended) | same two variables, or `tracing.otlp_endpoint` |
| Headers | `OTEL_EXPORTER_OTLP_HEADERS` (`k=v,k=v`), or `Otlp::with_headers` | `OTEL_EXPORTER_OTLP_HEADERS` (`k=v,k=v`), or `tracing.otlp_headers` |
| Service name | `OTEL_SERVICE_NAME`, default `laneshift-rust` | `OTEL_SERVICE_NAME`, default `laneshift-go`, or `tracing.service_name` |
| Log level | none | `LANESHIFT_LOG_LEVEL` or `tracing.log_level` |
| `https://` | works (any other scheme logs `otlp disabled` once) | works |
| Skipped paths | `LANESHIFT_TRACE_SKIP_PATHS` | same, or `tracing.skip_paths` |
| Sampling | only spans whose trace flags have bit 0 set | same |

To try it, point the variable at any OTLP/HTTP collector and start the lanes with it (`laneshift:dev` passes its environment on):

```bash
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318 php artisan laneshift:dev
```

After a request, the collector gets `POST /v1/traces` with `Content-Type: application/json`, and its resource has `service.name` = `laneshift-rust` (or `laneshift-go`).

The Go `tracing` section is optional JSON in `config.json`:

```json
{ "tracing": { "service_name": "shop-go", "otlp_endpoint": "http://127.0.0.1:4318", "otlp_headers": { "x-api-key": "..." }, "log_level": "debug", "skip_paths": ["/ping"] } }
```

`laneshift:export-config` does not write that section, so in practice set the environment variables.

::: warning Gotchas
- Both lanes export only sampled spans (trace flags bit 0 set). A new trace is sampled; an inbound `traceparent` with flags `00` is logged but not exported.
- The Go exporter queues up to 2048 spans and **drops** new ones when full rather than slow a request down. Call `shutdown` on exit to flush.
- Rust and Go name the timestamp field differently (`ts` and `time`). Normalise it in your log pipeline.
- The scaffolded lanes from [`make:lane`](/features/make-lane) do not include tracing; add the layer or middleware above.
:::

::::
