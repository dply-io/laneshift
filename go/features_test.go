package laneshift

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFeatureBucketMatchesPHPCrc32(t *testing.T) {
	users := []string{"1", "2", "42", "ñandú", "7f3a-uuid", "", "99999"}
	got := php(t, map[string]any{"op": "feature_bucket", "name": "new-search", "users": users})["buckets"].([]any)
	for i, u := range users {
		if float64(Bucket("new-search", u)) != got[i].(float64) {
			t.Errorf("bucket(%q) go=%d php=%v", u, Bucket("new-search", u), got[i])
		}
	}
}

func TestFeaturesSharedWithLaravel(t *testing.T) {
	flush(t)
	ctx := t.Context()
	f := NewFeatures(NewCache(testRDB, rlPrefix), "go")

	// Laravel writes, Go evaluates.
	php(t, rlCmd(map[string]any{"op": "feature_set", "name": "beta", "flag": map[string]any{"enabled": true, "percentage": 50, "users": []string{"7"}, "lanes": []string{"go", "rust"}}}))
	fl, ok, err := f.Get(ctx, "beta")
	if err != nil || !ok || !fl.Enabled || fl.Percentage != 50 || len(fl.Users) != 1 || fl.Users[0] != "7" || len(fl.Lanes) != 2 {
		t.Fatalf("%+v %v %v", fl, ok, err)
	}
	on, off := 0, 0
	for i := 1; i <= 200; i++ {
		id := fmt.Sprint(i)
		want := Bucket("beta", id) < 50 || id == "7"
		if got := f.Enabled(ctx, "beta", Who{UserID: id}); got != want {
			t.Fatalf("user %s: got %v want %v", id, got, want)
		}
		if want {
			on++
		} else {
			off++
		}
	}
	if on < 60 || off < 60 {
		t.Fatalf("rollout looks unbalanced: on=%d off=%d", on, off)
	}
	if f.Enabled(ctx, "beta", Who{UserID: "7", Lane: "php"}) != true {
		t.Fatal("listed user is on in every lane")
	}
	if f.Enabled(ctx, "beta", Who{UserID: "8", Lane: "php"}) {
		t.Fatal("lane filter ignored")
	}
	if f.Enabled(ctx, "beta", Who{}) {
		t.Fatal("guest must be off below 100%")
	}

	// bare booleans and missing flags
	php(t, rlCmd(map[string]any{"op": "feature_set", "name": "plain", "flag": true}))
	if !f.Enabled(ctx, "plain", Who{}) || f.Enabled(ctx, "ghost", Who{UserID: "1"}) {
		t.Fatal("bool shorthand / missing flag")
	}

	// Go writes, Laravel reads the exact array
	if err := f.Set(ctx, "from-go", Flag{Enabled: true, Percentage: 25, Users: []string{"1", "2"}, Lanes: []string{"go"}}); err != nil {
		t.Fatal(err)
	}
	got := php(t, rlCmd(map[string]any{"op": "feature_get", "name": "from-go"}))["flag"].(map[string]any)
	if got["enabled"] != true || got["percentage"].(float64) != 25 || fmt.Sprint(got["users"]) != "[1 2]" || fmt.Sprint(got["lanes"]) != "[go]" {
		t.Fatalf("laravel sees %v", got)
	}
	f.Delete(ctx, "from-go")
	if php(t, rlCmd(map[string]any{"op": "feature_get", "name": "from-go"}))["flag"] != nil {
		t.Fatal("delete not visible to laravel")
	}
}

func TestFlagRules(t *testing.T) {
	cases := []struct {
		f    Flag
		w    Who
		want bool
	}{
		{Flag{Enabled: false, Percentage: 100, Users: []string{"1"}}, Who{UserID: "1"}, false},
		{Flag{Enabled: true, Percentage: 100}, Who{}, true},
		{Flag{Enabled: true, Percentage: 0}, Who{UserID: "1"}, false},
		{Flag{Enabled: true, Percentage: 0, Users: []string{"1"}}, Who{UserID: "1"}, true},
		{Flag{Enabled: true, Percentage: 100, Lanes: []string{"rust"}}, Who{Lane: "go"}, false},
		{Flag{Enabled: true, Percentage: 100, Lanes: []string{"go"}}, Who{Lane: "go"}, true},
	}
	for i, c := range cases {
		if got := c.f.On("x", c.w); got != c.want {
			t.Errorf("case %d: got %v", i, got)
		}
	}
}

func TestFeatureRequireMiddleware(t *testing.T) {
	flush(t)
	f := NewFeatures(NewCache(testRDB, rlPrefix), "go")
	h := f.Require("gated", nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("on")) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 404 { // Laravel and Rust have no flag gate; 404 is deliberate: an unreleased route looks absent
		t.Fatalf("off: %d", rec.Code)
	}
	f.Set(t.Context(), "gated", Flag{Enabled: true, Percentage: 100})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || rec.Body.String() != "on" {
		t.Fatalf("on: %d %s", rec.Code, rec.Body)
	}
}
