package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func laneErrors(t *testing.T, base, lane string) (errors, requests float64) {
	t.Helper()
	_, body := fetch(t, "GET", base+"/__laneshift/stats")
	var doc struct {
		Lanes map[string]map[string]any `json:"lanes"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	l := doc.Lanes[lane]
	errs, _ := l["errors"].(float64)
	reqs, _ := l["requests"].(float64)
	return errs, reqs
}

// A request that failed over to PHP still gets a page, but it is an error for the lane that failed.
func TestFailoverCountsAsLaneError(t *testing.T) {
	php, rust := answer("php", 200), answer("rust", 503)
	defer php.Close()
	srv, _ := newProxyServer(t, pins, map[string]string{"php": php.URL, "rust": rust.URL}, `,"fallback_lane":"rust","fallback_failover":"php"`, consoleLocal)

	for i := 0; i < 2; i++ {
		if resp, body := fetch(t, "GET", srv.URL+"/page"); resp.StatusCode != 200 || body != "php GET" {
			t.Fatalf("visitor must still get the page: %d %q", resp.StatusCode, body)
		}
	}
	if errs, reqs := laneErrors(t, srv.URL, "rust"); errs != 2 || reqs != 2 {
		t.Errorf("rust errors/requests = %v/%v, want 2/2 after two failovers", errs, reqs)
	}
	if errs, _ := laneErrors(t, srv.URL, "php"); errs != 0 {
		t.Errorf("php errors = %v, want 0 (PHP answered fine)", errs)
	}

	// A lane that is down (connection refused) counts too.
	rust.Close()
	if resp, _ := fetch(t, "GET", srv.URL+"/page2"); resp.StatusCode != 200 {
		t.Fatalf("connect failover: %d", resp.StatusCode)
	}
	if errs, _ := laneErrors(t, srv.URL, "rust"); errs != 3 {
		t.Errorf("rust errors = %v, want 3", errs)
	}
}

// A healthy fallback lane is not an error, and a lane's own 5xx with no failover configured still counts once.
func TestNoFailoverNoExtraErrors(t *testing.T) {
	php, rust := answer("php", 200), answer("rust", 200)
	defer php.Close()
	defer rust.Close()
	srv, _ := newProxyServer(t, pins, map[string]string{"php": php.URL, "rust": rust.URL}, `,"fallback_lane":"rust","fallback_failover":"php"`, consoleLocal)
	fetch(t, "GET", srv.URL+"/page")
	if errs, reqs := laneErrors(t, srv.URL, "rust"); errs != 0 || reqs != 1 {
		t.Errorf("errors/requests = %v/%v, want 0/1", errs, reqs)
	}
}

// A forced lane fails over to PHP the same way: header on the response, error on the forced lane.
func TestForcedLaneFailover(t *testing.T) {
	php, rust := answer("php", 200), answer("rust", 503)
	defer php.Close()
	defer rust.Close()
	srv, _ := newProxyServer(t, `{"path":"/x","lane":"php"}`, map[string]string{"php": php.URL, "rust": rust.URL},
		`,"allow_force_lane":true,"fallback_failover":"php"`, consoleLocal)

	req, _ := http.NewRequest("GET", srv.URL+"/x", nil)
	req.Header.Set(forceLaneHeader, "rust")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// the route pins /x to php only by route, so the forced lane takes over and then fails over back to php
	if resp.StatusCode != 200 || resp.Header.Get("X-Laneshift-Lane") != "php" || resp.Header.Get("X-Laneshift-Failover") != "rust" || resp.Header.Get("X-Laneshift-Forced") != "rust" {
		t.Errorf("forced failover: %d %v", resp.StatusCode, resp.Header)
	}
	if errs, _ := laneErrors(t, srv.URL, "rust"); errs != 1 {
		t.Errorf("rust errors = %v, want 1", errs)
	}
}
