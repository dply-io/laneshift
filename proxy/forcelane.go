package main

import "net/http"

const forceLaneHeader = "X-Laneshift-Force-Lane"

// forcedLane implements ARCHITECTURE §31 "Forced lane": with allow_force_lane on and a local request (isLocalRequest), the header
// picks php or a configured lane directly. The header is always stripped so lanes never see it.
func forcedLane(cfg *Config, r *http.Request) string {
	v := r.Header.Get(forceLaneHeader)
	r.Header.Del(forceLaneHeader)
	if v == "" || !cfg.AllowForceLane {
		return ""
	}
	if !isLocalRequest(r) { // same rule as the console without a token
		return ""
	}
	if _, ok := cfg.Lanes[v]; !ok {
		return ""
	}
	return v
}
