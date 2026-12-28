package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "7002"
	}
	host := os.Getenv("HOST") // 0.0.0.0 in a container
	if host == "" {
		host = "127.0.0.1"
	}
	http.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"lane":"go"}`)
	})
	// `php artisan down`: laneshift:dev and compose set the file; the default is for `go run .` in lanes/go.
	// Health stays up. No `except`, secret or cache driver here: use the laneshift module's Maintenance for those.
	down := os.Getenv("LANESHIFT_DOWN_FILE")
	if down == "" {
		down = "../../storage/framework/down"
	}
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Hello from Go! path=%s\n", r.URL.Path)
	})
	mux := http.DefaultServeMux
	var handler http.Handler = mux
	// laneshift:features (`php artisan laneshift:add <feature>` inserts one line above this one per feature)
	log.Printf("go lane listening on %s:%s", host, port)
	log.Fatal(http.ListenAndServe(host+":"+port, maintenance(down, handler)))
}

// maintenance answers 503 for everything except the health check while the `php artisan down` file is there.
func maintenance(down string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(down); err == nil && r.URL.Path != "/__laneshift/health" {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}
