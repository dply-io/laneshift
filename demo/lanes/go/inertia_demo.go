package main

// Inertia demo (feature 32), Go lane: GET /lane/go/inertia and POST /lane/go/inertia/items.
// Same page as PHP's /demo/inertia: items in Redis, validation errors and a toast through the shared session.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

const (
	inertiaKey  = "demo:inertia:items"
	inertiaBase = "/lane/go/inertia"
)

type inertiaDemo struct {
	a  *app
	in *laneshift.Inertia
}

func newInertiaDemo(a *app) *inertiaDemo {
	d := &inertiaDemo{a: a}
	var manifest map[string]struct {
		File string   `json:"file"`
		CSS  []string `json:"css"`
	}
	if b, err := os.ReadFile("public/build/manifest.json"); err == nil {
		_ = json.Unmarshal(b, &manifest)
	}
	d.in = laneshift.NewInertia(laneshift.InertiaConfig{
		PublicDir: "public",
		Sessions:  a.h.Raw().Sessions,
		RootView: func(pageJSON string, page *laneshift.InertiaPage) string {
			e := manifest["resources/js/inertia.js"]
			var head strings.Builder
			for _, c := range e.CSS {
				fmt.Fprintf(&head, "<link rel=\"stylesheet\" href=\"/build/%s\">\n", c)
			}
			if e.File != "" {
				fmt.Fprintf(&head, "<script type=\"module\" src=\"/build/%s\"></script>\n", e.File)
			}
			return head.String() + d.in.Tag(pageJSON) // goes into the exported shell (page)
		},
		// shared props: auth.user from the shared session, through the user hook
		Share: func(req *laneshift.InertiaRequest, s *laneshift.Session) *laneshift.InertiaProps {
			var user any
			if s != nil && s.UserID != "" {
				user = d.user(s.UserID)
			}
			return laneshift.NewInertiaProps().Set("auth", map[string]any{"user": user})
		},
	})
	return d
}

func (d *inertiaDemo) user(id string) any {
	var uid int64
	var name, email string
	n, _ := strconv.ParseInt(id, 10, 64)
	if err := d.a.db.QueryRow("SELECT id, name, email FROM users WHERE id = ?", n).Scan(&uid, &name, &email); err != nil {
		return nil
	}
	return map[string]any{"id": uid, "name": name, "email": email}
}

func (d *inertiaDemo) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+inertiaBase, d.page)
	mux.HandleFunc("POST "+inertiaBase+"/items", d.store)
}

func (d *inertiaDemo) items(r *http.Request) []map[string]any {
	var out []map[string]any
	if v, ok, _ := d.a.h.Raw().Cache.Get(r.Context(), inertiaKey); ok {
		if s, ok := v.(string); ok {
			_ = json.Unmarshal([]byte(s), &out)
		}
	}
	return out
}

// Lanes cannot create a session: send the visitor through PHP once (it sets the cookie and comes back).
func (d *inertiaDemo) needSession(w http.ResponseWriter, req *laneshift.InertiaRequest, back string) {
	d.in.Send(w, req, d.in.Location("/demo/inertia/start?to="+url.QueryEscape(back), req))
}

func (d *inertiaDemo) page(w http.ResponseWriter, r *http.Request) {
	t := time.Now()
	w.Header().Set("X-Served-By", "go")
	w.Header().Set("Cache-Control", "no-cache, private") // what PHP sends
	req, err := d.in.Request(r)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if req.Session == nil || req.Session.ID == "" {
		d.needSession(w, req, req.URL)
		return
	}
	all := d.items(r)
	byLane := map[string]int{}
	for _, i := range all {
		l, _ := i["lane"].(string)
		byLane[l]++
	}
	old := map[string]any{}
	if req.Session.Old != nil {
		old = req.Session.Old
	}
	props := laneshift.NewInertiaProps().
		Set("lane", "go").
		Set("base", inertiaBase).
		Set("items", orEmpty(all)).
		Set("total", len(all)).
		Set("server_time", laneshift.InertiaLazy(func() any { return time.Now().UTC().Format("2006-01-02T15:04:05+00:00") })).
		Set("stats", laneshift.InertiaDefer(func() any { return map[string]any{"by_lane": byLane} }, "default")).
		Set("old", old).
		Set("served_ms", float64(time.Since(t).Microseconds()/10)/100)
	resp := d.in.Render(req, "Demo/Items", props)
	if strings.HasPrefix(resp.Headers.Get("Content-Type"), "text/html") { // a full page load, not an Inertia visit: PHP renders the page
		http.Redirect(w, r, "/demo/inertia", http.StatusFound)
		return
	}
	d.in.Send(w, req, resp)
}

func orEmpty(l []map[string]any) []map[string]any {
	if l == nil {
		return []map[string]any{}
	}
	return l
}

func (d *inertiaDemo) store(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Served-By", "go")
	req, err := d.in.Request(r)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if req.Session == nil || req.Session.ID == "" {
		d.needSession(w, req, inertiaBase) // a POST URL cannot be revisited
		return
	}
	if !d.a.h.Raw().Sessions.VerifyCSRF(r, laneshift.FromContext(r.Context())) {
		http.Error(w, "CSRF token mismatch.", 419)
		return
	}
	in := map[string]any{}
	if strings.Contains(r.Header.Get("Content-Type"), "json") {
		_ = json.NewDecoder(r.Body).Decode(&in)
	} else {
		_ = r.ParseForm()
		for k := range r.PostForm {
			in[k] = r.PostForm.Get(k)
		}
	}
	name, qty, errs := validateItem(in)
	flash := laneshift.SessionFlash{}
	if len(errs) == 0 {
		all := append(d.items(r), map[string]any{"id": len(d.items(r)) + 1, "name": name, "qty": qty, "lane": "go"})
		if len(all) > 20 {
			all = all[len(all)-20:]
		}
		b, _ := json.Marshal(all)
		_ = d.a.h.Raw().Cache.Put(r.Context(), inertiaKey, string(b), 300*time.Second)
		flash.Flash = map[string]any{"toast": "Added " + name + " (go lane)"}
	} else {
		flash.Errors = laneshift.ErrorBags{"default": errs}
		flash.Old = map[string]any{"name": in["name"], "qty": in["qty"]}
	}
	if err := laneshift.WriteFlash(r.Context(), d.a.h.Raw().Sessions, req.Session.ID, flash); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	d.in.Send(w, req, d.in.Redirect(req, inertiaBase))
}

// Laravel's messages for name: required|string|min:3|max:40 and qty: required|integer|between:1,99.
func validateItem(in map[string]any) (name string, qty int64, errs map[string][]string) {
	errs = map[string][]string{}
	name, _ = in["name"].(string)
	name = strings.TrimSpace(name)
	switch n := len([]rune(name)); {
	case n == 0:
		errs["name"] = []string{"The name field is required."}
	case n < 3:
		errs["name"] = []string{"The name field must be at least 3 characters."}
	case n > 40:
		errs["name"] = []string{"The name field must not be greater than 40 characters."}
	}
	var q int64
	ok := false
	switch v := in["qty"].(type) {
	case float64:
		q, ok = int64(v), v == float64(int64(v))
	case string:
		if strings.TrimSpace(v) == "" {
			errs["qty"] = []string{"The qty field is required."}
			return
		}
		x, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		q, ok = x, err == nil
	case nil:
		errs["qty"] = []string{"The qty field is required."}
		return
	}
	switch {
	case !ok:
		errs["qty"] = []string{"The qty field must be an integer."}
	case q < 1 || q > 99:
		errs["qty"] = []string{"The qty field must be between 1 and 99."}
	}
	if len(errs) > 0 {
		return "", 0, errs
	}
	return name, q, nil
}
