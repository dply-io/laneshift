package laneshift

import (
	"context"
	"hash/crc32"
	"net/http"
)

// FeaturePrefix is the cache key prefix of a shared flag: `<cache_prefix>laneshift:feature:<name>`.
const FeaturePrefix = "laneshift:feature:"

// Flag is one shared feature flag, stored forever in the Laravel cache as a PHP array:
//
//	['enabled' => bool, 'percentage' => int 0..100, 'users' => string[], 'lanes' => string[]]
//
// A bare cached boolean is shorthand for {enabled: b, percentage: 100}. Missing flag = off.
type Flag struct {
	Enabled    bool
	Percentage int
	Users      []string // always on for these user ids (while Enabled)
	Lanes      []string // when non-empty, only on in these lanes
}

// Who identifies the evaluation subject.
type Who struct {
	UserID string // "" = guest
	Lane   string
}

// Bucket is the rollout bucket 0..99 of a user for a flag: crc32("<name>:<user>") % 100, the same
// expression PHP evaluates (crc32 is the IEEE polynomial in both languages).
func Bucket(name, userID string) int {
	return int(crc32.ChecksumIEEE([]byte(name+":"+userID)) % 100)
}

// On evaluates the flag: disabled → off; listed user → on; lane filter; then percentage rollout by
// Bucket (guests are only on at 100%).
func (f Flag) On(name string, w Who) bool {
	if !f.Enabled {
		return false
	}
	if w.UserID != "" {
		for _, u := range f.Users {
			if u == w.UserID {
				return true
			}
		}
	}
	if len(f.Lanes) > 0 {
		in := false
		for _, l := range f.Lanes {
			in = in || l == w.Lane
		}
		if !in {
			return false
		}
	}
	switch {
	case f.Percentage >= 100:
		return true
	case f.Percentage <= 0 || w.UserID == "":
		return false
	}
	return Bucket(name, w.UserID) < f.Percentage
}

// Features reads and writes shared flags in the Laravel cache.
type Features struct {
	Cache *Cache
	Lane  string // default lane for Enabled
}

func NewFeatures(c *Cache, lane string) *Features { return &Features{Cache: c, Lane: lane} }

// strList is array_map('strval', array_values((array) $v)).
func strList(v any) []string {
	var values []any
	switch x := v.(type) {
	case nil:
	case *Array:
		values = x.Values
	default:
		values = []any{x}
	}
	out := make([]string, 0, len(values))
	for _, x := range values {
		if _, ok := x.(*Array); ok {
			out = append(out, "Array")
			continue
		}
		out = append(out, phpString(x))
	}
	return out
}

// Get returns the flag; ok is false when it does not exist.
func (f *Features) Get(ctx context.Context, name string) (Flag, bool, error) {
	v, ok, err := f.Cache.Get(ctx, FeaturePrefix+name)
	if err != nil || !ok {
		return Flag{}, false, err
	}
	switch x := v.(type) {
	case bool:
		return Flag{Enabled: x, Percentage: 100}, true, nil
	case *Array:
		en, _ := x.Get("enabled")
		pc, _ := x.Get("percentage")
		us, _ := x.Get("users")
		ln, _ := x.Get("lanes")
		// as Laneshift\Flags::normalize casts them
		pct := 100
		if pc != nil {
			pct = min(100, max(0, phpToInt(pc)))
		}
		return Flag{Enabled: phpToBool(en), Percentage: pct, Users: strList(us), Lanes: strList(ln)}, true, nil
	}
	return Flag{}, false, nil
}

func strArray(s []string) *Array {
	a := &Array{}
	for i, x := range s {
		a.Keys = append(a.Keys, int64(i))
		a.Values = append(a.Values, x)
	}
	return a
}

// Set writes the flag the way a Laravel app does with Cache::forever.
func (f *Features) Set(ctx context.Context, name string, fl Flag) error {
	a := &Array{}
	a.Set("enabled", fl.Enabled)
	a.Set("percentage", int64(fl.Percentage))
	a.Set("users", strArray(fl.Users))
	a.Set("lanes", strArray(fl.Lanes))
	return f.Cache.Forever(ctx, FeaturePrefix+name, a)
}

func (f *Features) Delete(ctx context.Context, name string) error {
	_, err := f.Cache.Forget(ctx, FeaturePrefix+name)
	return err
}

// Enabled evaluates a flag for who (Lane defaults to the Features lane). Errors read as off.
func (f *Features) Enabled(ctx context.Context, name string, who Who) bool {
	fl, ok, err := f.Get(ctx, name)
	if err != nil || !ok {
		return false
	}
	if who.Lane == "" {
		who.Lane = f.Lane
	}
	return fl.On(name, who)
}

// Require 404s requests while the flag is off for whoFn(r) (nil whoFn = guest in this lane).
func (f *Features) Require(name string, whoFn func(*http.Request) Who) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var who Who
			if whoFn != nil {
				who = whoFn(r)
			}
			if !f.Enabled(r.Context(), name, who) {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
