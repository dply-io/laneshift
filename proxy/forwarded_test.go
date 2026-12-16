package main

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"testing"
)

func fwd(remote string) http.Header {
	in := &http.Request{Method: "GET", URL: &url.URL{Path: "/"}, Host: "laneshift.test", RemoteAddr: remote,
		Header: http.Header{"X-Forwarded-Proto": {"https"}, "X-Forwarded-Host": {"laneshift.test"}}}
	pr := &httputil.ProxyRequest{In: in, Out: in.Clone(in.Context())}
	setForwarded(pr)
	return pr.Out.Header
}

func TestForwardedProtoTrustedOnlyFromLoopback(t *testing.T) {
	if h := fwd("127.0.0.1:5555"); h.Get("X-Forwarded-Proto") != "https" || h.Get("X-Forwarded-Host") != "laneshift.test" {
		t.Errorf("loopback front should be trusted: %v", h)
	}
	if h := fwd("203.0.113.9:5555"); h.Get("X-Forwarded-Proto") != "http" || h.Get("X-Forwarded-Host") != "laneshift.test" && h.Get("X-Forwarded-Host") != "" {
		t.Errorf("remote client must not set scheme: %v", h)
	}
}

func TestClientTraceIDNeverReachesALane(t *testing.T) {
	in := &http.Request{URL: &url.URL{Path: "/"}, Host: "laneshift.test", RemoteAddr: "127.0.0.1:1",
		Header: http.Header{"X-Laneshift-Trace-Id": {"evil"}}}
	pr := &httputil.ProxyRequest{In: in, Out: in.Clone(in.Context())}
	setForwarded(pr)
	if got := pr.Out.Header.Get("X-Laneshift-Trace-Id"); got != "" {
		t.Errorf("leaked: %q", got)
	}
}

func TestForwardedHostRejectsLists(t *testing.T) {
	in := &http.Request{URL: &url.URL{Path: "/"}, Host: "laneshift.test", RemoteAddr: "127.0.0.1:1",
		Header: http.Header{"X-Forwarded-Host": {"evil.example, laneshift.test"}}}
	pr := &httputil.ProxyRequest{In: in, Out: in.Clone(in.Context())}
	setForwarded(pr)
	if got := pr.Out.Header.Get("X-Forwarded-Host"); got != "laneshift.test" { // SetXForwarded's own value (the Host)
		t.Errorf("list leaked: %q", got)
	}
}
