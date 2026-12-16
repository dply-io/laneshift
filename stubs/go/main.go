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
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Hello from Go! path=%s\n", r.URL.Path)
	})
	log.Printf("go lane listening on %s:%s", host, port)
	log.Fatal(http.ListenAndServe(host+":"+port, nil))
}
