# Go lane file

The whole Go lane behind the snippets in [Send work](/send-work). Do the [set-up](/send-work#set-up) first, save this file, then start `php artisan laneshift:dev` again.

```go
// lanes/go/main.go
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	cfg, err := laneshift.LoadConfig("../../storage/laneshift/config.json")
	must(err)
	rdb, err := cfg.NewRedis()
	must(err)
	sessions, err := laneshift.NewSessionManager(cfg, rdb, nil)
	must(err)
	cache := laneshift.NewCacheFromConfig(rdb, cfg)
	queue := laneshift.NewQueue(cfg, rdb, nil, "go")
	events, err := laneshift.NewBroadcast(cfg)
	if err != nil {
		log.Println("broadcast:", err)
	}

	go func() {
		must(queue.Work(context.Background(), "go", func(ctx context.Context, job *laneshift.Job) error {
			log.Printf("go ran %s %s", job.Handler, job.Args)
			return nil
		}))
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"lane":"go"}`)
	})
	mux.HandleFunc("GET /go/whoami", func(w http.ResponseWriter, r *http.Request) {
		s := laneshift.FromContext(r.Context())
		if s == nil {
			fmt.Fprintln(w, "go sees a guest")
			return
		}
		fmt.Fprintln(w, "go sees user", s.UserID)
	})
	mux.HandleFunc("GET /go/call", func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequest("GET", "http://127.0.0.1:8080/rust/whoami", nil)
		must(err)
		req.Header.Set("Cookie", r.Header.Get("Cookie"))
		res, err := http.DefaultClient.Do(req)
		must(err)
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		fmt.Fprintf(w, "go got: %s", body)
	})
	mux.HandleFunc("GET /go/jobs", func(w http.ResponseWriter, r *http.Request) {
		data := map[string]any{"from": "go"}
		_, err := queue.PushTo(r.Context(), "rust", "rust", "Ping", "ping", data, 0)
		must(err)
		_, err = queue.PushTo(r.Context(), "default", "php", "Ping", "ping", data, 0)
		must(err)
		fmt.Fprintln(w, "queued")
	})
	mux.HandleFunc("GET /go/cache-put", func(w http.ResponseWriter, r *http.Request) {
		must(cache.Put(r.Context(), "from-go", "hello from go", 10*time.Minute))
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /go/cache-get", func(w http.ResponseWriter, r *http.Request) {
		for _, key := range []string{"from-php", "from-go", "from-rust", "number"} {
			v, ok, err := cache.Get(r.Context(), key)
			fmt.Fprintln(w, key, v, ok, err)
		}
	})
	mux.HandleFunc("GET /go/broadcast", func(w http.ResponseWriter, r *http.Request) {
		must(events.Event(r.Context(), []string{"orders"}, "shipped", map[string]any{"from": "go"}, ""))
		fmt.Fprintln(w, "sent")
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "7002"
	}
	log.Fatal(http.ListenAndServe("127.0.0.1:"+port, sessions.Middleware(mux)))
}
```
