# SSE and WebSocket passthrough

Live updates (server-sent events) and WebSockets pass through the proxy. Use it when a page should get data the moment it happens.

::: info At a glance
- **Does:** passes server-sent events and WebSockets through the proxy without breaking them.
- **Need it when:** a page should get data the moment it happens.
- **Start with:** route the path to a lane, for example `['path' => '/events*', 'lane' => 'rust']`.
:::

## Set it up in 5 minutes

You need the starter lanes (`php artisan laneshift:install`).

1. Preview, which writes nothing: `php artisan laneshift:add streaming --dry-run`
2. Apply it: `php artisan laneshift:add streaming`. It adds one rule to `routes` in `config/laneshift.php` and runs `laneshift:export-config`:

   ```text
   ['path' => '/lane-demo/streaming/*', 'lane' => 'rust']
   ```

   Use `--route=/events/*` for your real path. It also writes `lanes/<lane>/feature_streaming.go` or `lanes/<lane>/src/feature_streaming.rs` (five server-sent events, 200 ms apart, standard library only, so no dependency is added) and registers it at the lane's `// laneshift:features` marker (see [`laneshift:add`](/features/add#lane-code)).
3. Check it: `php artisan laneshift:routes` prints

   ```text
   +---+------------------------+---------+------+---------+--------+
   | # | path                   | methods | lane | options | source |
   +---+------------------------+---------+------+---------+--------+
   | 1 | /lane-demo/streaming/* | *       | rust |         | config |
   +---+------------------------+---------+------+---------+--------+
   ```
4. See it working: `curl -N http://127.0.0.1:8080/lane-demo/streaming/x`. Read with `fetch` from a generated Go lane and a generated Rust lane, the answer was `200 text/event-stream` and five chunks arrived about 200 ms apart (Go: 0, 202, 403, 604, 809 ms; Rust: 1, 203, 408, 610, 811 ms), `data: event 1` to `data: event 5`.
5. Undo: delete the lane file and the registration line the command printed, delete the route line from `routes` and run `php artisan laneshift:export-config`.

## Do this

Route the path like any other:

```php
// config/laneshift.php, in 'routes'
['path' => '/events*', 'lane' => 'rust'],
```

Then stream from whichever lane you chose:

::: code-group
```php [PHP]
return response()->stream(function () {
    echo "data: hello\n\n";
}, 200, ['Content-Type' => 'text/event-stream']);
```
```rust [Rust]
// needs futures-util = "0.3"
use axum::response::sse::{Event, Sse};
use futures_util::stream::{self, Stream};
use std::convert::Infallible;

async fn events() -> Sse<impl Stream<Item = Result<Event, Infallible>>> {
    Sse::new(stream::iter([Ok(Event::default().data("hello"))]))
}
```
```go [Go]
func events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "data: hello\n\n")
	w.(http.Flusher).Flush()
}
```
:::

## Check it works

```bash
curl -N -i http://127.0.0.1:8080/events
```

`-N` turns off curl's own buffering, so each event shows up as it is sent. With the short example you see the headers and `data: hello`:

```text
HTTP/1.1 200 OK
Content-Type: text/event-stream
X-Accel-Buffering: no
X-Laneshift-Lane: rust

data: hello
```

`X-Accel-Buffering: no` is added by the proxy. With the longer [full example](#full-examples) one event arrives each second for five seconds, not all at the end. Measured against a real run, the five blocks arrived at +1.0 s, +2.0 s, +3.0 s, +4.0 s and +5.0 s in each of the PHP, Rust and Go versions:

```text
id: 1
event: tick
data: {"n":1}

id: 2
event: tick
data: {"n":2}
```

For a WebSocket route (`['path' => '/ws', 'lane' => 'rust']` with the `echo` handler in the full example), open the browser console on any page of your app and run:

```js
const ws = new WebSocket('ws://127.0.0.1:8080/ws')
ws.onopen = () => ws.send('hello')
ws.onmessage = (m) => console.log(m.data)   // hello
```

::: warning Common mistakes
- **Other `Upgrade` values get `400`** — only a single `Upgrade: websocket` without a body is tunnelled. [Limits](/reference/limits#sse-and-websocket-passthrough)
- **SSE arrives in one burst** — something in front buffers it, or PHP is not flushing. Send `X-Accel-Buffering: no`. [Limits](/reference/limits#sse-and-websocket-passthrough)
- **A stream drops after 5 minutes of silence** — send keep-alives or raise `--stream-idle-timeout`. [Doctor troubleshooting](/features/doctor#troubleshooting)
:::

## Try it

Watch events and WebSocket frames pass through the proxy.

<TryIt>

<StreamProxy/>

</TryIt>

:::: details How it matches Laravel

The proxy streams. Lanes need no change, and neither does the route map: a route that answers with a stream just works.

| Traffic | What the proxy does |
|---|---|
| **SSE**: `Accept: text/event-stream` request or `Content-Type: text/event-stream` response | Flushes after every write, adds `X-Accel-Buffering: no` so an nginx or Caddy in front does not buffer either, and skips [shadowing](/features/shadow). |
| **WebSocket**: one `Upgrade: websocket` request without a body | Replays the handshake to the lane, requires a `101` with `Upgrade: websocket`, then hijacks the connection and pipes bytes both ways. A non-101 answer is relayed as a normal response. Any other `Upgrade` is rejected with `400`. |

There is no server read or write timeout (they are absolute and would cut long streams). These apply instead:

| Flag | Default | Limit |
|---|---|---|
| `--dial-timeout` | `5s` | Connecting to a lane. |
| `--header-timeout` | `1m` | Waiting for a lane's response headers. |
| `--ws-handshake-timeout` | `10s` | A lane answering a WebSocket upgrade. |
| `--stream-idle-timeout` | `5m` | An SSE stream or WebSocket with no bytes either way; it is closed. `0` = never. |

Send a comment line (`: ping`) or a WebSocket ping more often than the idle timeout on quiet streams. When the timeout hits, the proxy ends the stream without an error message: the client sees the stream finish (the access log line shows its life as `duration_ms`). You can see it by starting the proxy with `-stream-idle-timeout 500ms` and streaming from a lane that sends an event only every second.

### Full examples

::: code-group
```php [PHP]
// routes/web.php: PHP can stream too; the proxy flushes what it gets, so flush on your side as well.
Route::get('/events', fn () => response()->stream(function () {
    foreach (range(1, 5) as $i) {
        echo "id: $i\nevent: tick\ndata: {\"n\":$i}\n\n";
        ob_flush();
        flush();
        sleep(1);
    }
}, 200, ['Content-Type' => 'text/event-stream', 'Cache-Control' => 'no-cache']));
```
```rust [Rust]
use axum::{
    extract::ws::{Message, WebSocket, WebSocketUpgrade},
    response::{sse::{Event, KeepAlive, Sse}, IntoResponse},
};
use futures_util::stream;
use std::{convert::Infallible, time::Duration};

async fn events() -> impl IntoResponse {
    let ticks = stream::unfold(1u32, |n| async move {
        if n > 5 {
            return None;
        }
        tokio::time::sleep(Duration::from_secs(1)).await;
        Some((Ok::<_, Infallible>(Event::default().id(n.to_string()).event("tick").data(format!("{{\"n\":{n}}}"))), n + 1))
    });
    Sse::new(ticks).keep_alive(KeepAlive::default())
}

async fn echo(up: WebSocketUpgrade) -> impl IntoResponse {
    up.on_upgrade(|mut sock: WebSocket| async move {
        while let Some(Ok(Message::Text(t))) = sock.recv().await {
            if sock.send(Message::Text(t)).await.is_err() {
                break;
            }
        }
    })
}
```
```go [Go]
import (
	"fmt"
	"net/http"
	"time"
)

func events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	fl.Flush()
	for n := 1; n <= 5; n++ {
		select {
		case <-r.Context().Done(): // the client (or the proxy) went away
			return
		case <-time.After(time.Second):
		}
		fmt.Fprintf(w, "id: %d\nevent: tick\ndata: {\"n\":%d}\n\n", n, n)
		fl.Flush()
	}
}
```
:::

The Rust sample needs `axum = { version = "0.8", features = ["ws"] }` and `futures-util = "0.3"`. The Go standard library has no WebSocket server; use a library that does the standard RFC 6455 handshake. `demo/lanes/go/stream.go` is a dependency-free example (text, ping and close frames only).

Both kinds are routed like any other path:

```php
['path' => '/events*', 'lane' => 'rust'],
['path' => '/ws/*',    'lane' => 'go'],
```

The access log marks these requests with `kind` `sse` or `websocket`, and their duration is the life of the stream. The lane still receives `X-Laneshift-Request-Id` and `traceparent` on the handshake.

::: warning Gotchas
- Only a single `Upgrade: websocket` without a body is tunnelled. Other protocols get `400`.
- The proxy does not look inside a tunnel: cookies and CSRF are checked once, on the handshake, by your lane.
- Compression, a CDN or another reverse proxy in front of `laneshift-proxy` can still buffer SSE. `X-Accel-Buffering: no` covers nginx and Caddy; check the others.
- PHP-FPM holds a worker for as long as a stream stays open. Prefer a lane for long-lived streams.
:::

::::
