package laneshift

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/redis/go-redis/v9"
)

// ErrorBags is the validation error bag set: bag name -> field -> messages.
type ErrorBags map[string]map[string][]string

// SessionState is the Inertia-relevant slice of a Laravel session, read once
// per request. ID is the session id ("" for guests).
type SessionState struct {
	ID               string
	Errors           ErrorBags
	Old              map[string]any
	Flash            map[string]any
	ClearHistory     bool
	PreserveFragment bool

	double, isJSON bool
	// cookie store: this request's copy of the data, and whether the browser needs it back
	cookie       *Array
	dirty, https bool
}

// SessionFlash is what WriteFlash stores for the next request.
type SessionFlash struct {
	Errors ErrorBags
	Old    map[string]any
	Flash  map[string]any
}

var errInertiaSessionWrite = errors.New("laneshift: inertia session writes need the redis or file session driver, or SessionState.WriteFlash/Commit for cookie")

// ---- payload (de)serialization: pure, testable without redis ----

// unwrapPayload undoes the cache store's second serialize() when present.
func unwrapPayload(v []byte) (inner []byte, double bool) {
	if n, err := PHPUnserialize(v); err == nil {
		if s, ok := n.(string); ok {
			return []byte(s), true
		}
	}
	return v, false
}

// parseSession decodes the inner payload into a PHP-style array tree.
func (m *SessionManager) parseSession(inner []byte) (a *Array, isJSON bool, err error) {
	t := bytes.TrimSpace(inner)
	isJSON = m.Cfg.Serialization == "json" || (len(t) > 0 && t[0] == '{')
	a, err = m.decode(inner)
	if err != nil {
		return nil, false, err
	}
	if isJSON {
		for i, v := range a.Values {
			a.Values[i] = inertiaNormJSON(v)
		}
	}
	return a, isJSON, nil
}

func inertiaNormJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		a := &Array{}
		for _, k := range keys {
			a.Keys = append(a.Keys, k)
			a.Values = append(a.Values, inertiaNormJSON(x[k]))
		}
		return a
	case []any:
		a := &Array{}
		for i, e := range x {
			a.Keys = append(a.Keys, int64(i))
			a.Values = append(a.Values, inertiaNormJSON(e))
		}
		return a
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	}
	return v
}

func denormJSON(v any) any {
	switch x := v.(type) {
	case *Array:
		list := true
		for i, k := range x.Keys {
			if n, ok := k.(int64); !ok || n != int64(i) {
				list = false
			}
		}
		if list && x.Len() > 0 {
			l := make([]any, x.Len())
			for i, e := range x.Values {
				l[i] = denormJSON(e)
			}
			return l
		}
		m := map[string]any{}
		for i, k := range x.Keys {
			m[fmt.Sprint(k)] = denormJSON(x.Values[i])
		}
		return m
	case *Object:
		return denormJSON(x.Props)
	}
	return v
}

// laravel protected properties lost their \0*\0 prefix when read.
var mangledClasses = map[string]bool{`Illuminate\Support\ViewErrorBag`: true, `Illuminate\Support\MessageBag`: true}

func remangle(v any) any {
	switch x := v.(type) {
	case *Array:
		n := &Array{}
		for i, k := range x.Keys {
			n.Keys = append(n.Keys, k)
			n.Values = append(n.Values, remangle(x.Values[i]))
		}
		return n
	case *Object:
		props := remangle(x.Props).(*Array)
		for i, k := range props.Keys { // put back the markers the reader stripped
			if i < len(x.Raw) {
				if rs, ok := x.Raw[i].(string); ok && strings.HasPrefix(rs, "\x00") && strings.HasSuffix(rs, "\x00"+fmt.Sprint(k)) {
					props.Keys[i] = rs
				}
			}
		}
		if mangledClasses[x.Class] {
			for i, k := range props.Keys {
				if s, ok := k.(string); ok && !strings.HasPrefix(s, "\x00") {
					props.Keys[i] = "\x00*\x00" + s
				}
			}
		}
		return &Object{Class: x.Class, Props: props, Raw: x.Raw}
	}
	return v
}

// encodeSession is the inverse of unwrapPayload+parseSession.
func encodeSession(a *Array, isJSON, double bool) ([]byte, error) {
	var inner []byte
	var err error
	if isJSON {
		inner, err = json.Marshal(denormJSON(a))
	} else {
		inner, err = PHPSerialize(remangle(a))
	}
	if err != nil || !double {
		return inner, err
	}
	return PHPSerialize(string(inner))
}

// ---- array helpers (Laravel dot notation) ----

func dotGet(a *Array, key string) (any, bool) {
	if v, ok := a.Get(key); ok {
		return v, true
	}
	cur := any(a)
	for _, seg := range strings.Split(key, ".") {
		arr, ok := cur.(*Array)
		if !ok {
			return nil, false
		}
		if cur, ok = arr.Get(seg); !ok {
			return nil, false
		}
	}
	return cur, true
}

func (a *Array) del(key string) {
	for i, k := range a.Keys {
		if fmt.Sprint(k) == key {
			a.Keys = append(a.Keys[:i], a.Keys[i+1:]...)
			a.Values = append(a.Values[:i], a.Values[i+1:]...)
			return
		}
	}
}

func dotForget(a *Array, key string) {
	a.del(key)
	segs := strings.Split(key, ".")
	cur := a
	for _, seg := range segs[:len(segs)-1] {
		v, _ := cur.Get(seg)
		next, ok := v.(*Array)
		if !ok {
			return
		}
		cur = next
	}
	cur.del(segs[len(segs)-1])
}

func dotSet(a *Array, key string, v any) {
	segs := strings.Split(key, ".")
	cur := a
	for _, seg := range segs[:len(segs)-1] {
		x, _ := cur.Get(seg)
		next, ok := x.(*Array)
		if !ok {
			next = &Array{}
			cur.Set(seg, next)
		}
		cur = next
	}
	cur.Set(segs[len(segs)-1], v)
}

func listStrings(v any) []string {
	a, _ := v.(*Array)
	var out []string
	if a != nil {
		for _, e := range a.Values {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func inertiaList(l []string) *Array {
	a := &Array{}
	for i, s := range l {
		a.Keys = append(a.Keys, int64(i))
		a.Values = append(a.Values, s)
	}
	return a
}

// ageFlash is Store::ageFlashData: forget _flash.old keys, old = new, new = [].
func ageFlash(a *Array) bool {
	oldK, _ := dotGet(a, "_flash.old")
	newK, _ := dotGet(a, "_flash.new")
	o, n := listStrings(oldK), listStrings(newK)
	if len(o) == 0 && len(n) == 0 {
		return false
	}
	for _, k := range o {
		dotForget(a, k)
	}
	dotSet(a, "_flash.old", inertiaList(n))
	dotSet(a, "_flash.new", inertiaList(nil))
	return true
}

// toGo converts a decoded PHP value to plain Go (maps/lists).
func toGo(v any) any {
	switch x := v.(type) {
	case *Array:
		return denormJSON(toGoArr(x))
	case *Object:
		return toGo(x.Props)
	}
	return v
}

func toGoArr(a *Array) *Array {
	n := &Array{Keys: a.Keys}
	for _, v := range a.Values {
		switch y := v.(type) {
		case *Array:
			n.Values = append(n.Values, toGoArr(y))
		case *Object:
			n.Values = append(n.Values, toGoArr(y.Props))
		default:
			n.Values = append(n.Values, v)
		}
	}
	return n
}

func toMap(v any) map[string]any {
	m, _ := toGo(v).(map[string]any)
	return m
}

func inertiaTruthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case string:
		return x != "" && x != "0"
	}
	return false
}

// parseErrors reads a ViewErrorBag object, or `{bag: {format, messages}}` from a JSON session.
func parseErrors(v any) ErrorBags {
	if o, ok := v.(*Object); ok {
		v, _ = o.Props.Get("bags")
	}
	ba, _ := v.(*Array)
	if ba == nil {
		return nil
	}
	out := ErrorBags{}
	for i, k := range ba.Keys {
		bag, ok := ba.Values[i].(*Array)
		if o, isObject := ba.Values[i].(*Object); isObject {
			bag, ok = o.Props, true
		}
		if !ok {
			continue
		}
		msgs, _ := bag.Get("messages")
		ma, _ := msgs.(*Array)
		fields := map[string][]string{}
		if ma != nil {
			for j, f := range ma.Keys {
				fields[fmt.Sprint(f)] = listStrings(ma.Values[j])
			}
		}
		out[fmt.Sprint(k)] = fields
	}
	return out
}

// stateFromArray extracts the state and ages the flash data in place; changed
// reports whether the array must be written back.
func stateFromArray(a *Array) (st *SessionState, changed bool) {
	st = &SessionState{}
	if v, ok := a.Get("errors"); ok {
		st.Errors = parseErrors(v)
	}
	if v, ok := a.Get("_old_input"); ok {
		st.Old = toMap(v)
	}
	if v, ok := dotGet(a, "inertia.flash_data"); ok {
		st.Flash = toMap(v)
	}
	if v, ok := dotGet(a, "inertia.clear_history"); ok {
		st.ClearHistory = inertiaTruthy(v)
	}
	if v, ok := dotGet(a, "inertia.preserve_fragment"); ok {
		st.PreserveFragment = inertiaTruthy(v)
	}
	return st, ageFlash(a)
}

// ---- store access ----

func (m *SessionManager) storeWritable() bool {
	return m.Cfg.Driver == "redis" || m.Cfg.Driver == "file"
}

// loadAny reads from whichever store; r is only needed by the cookie store.
func (m *SessionManager) loadAny(ctx context.Context, r *http.Request, id string) (a *Array, isJSON, double bool, err error) {
	var raw []byte
	switch m.Cfg.Driver {
	case "redis":
		if m.Redis == nil {
			return nil, false, false, errors.New("laneshift: redis session driver needs a redis client")
		}
		raw, err = m.Redis.Get(ctx, m.Prefix+id).Bytes()
		if errors.Is(err, redis.Nil) {
			return nil, false, false, ErrNoSession
		}
		if err == nil {
			raw, double = unwrapPayload(raw)
		}
	case "database":
		raw, err = m.readDB(ctx, id)
	case "file":
		raw, err = m.readFile(id)
	case "cookie":
		raw, err = m.readCookie(r, id)
	default:
		err = fmt.Errorf("laneshift: unsupported session driver %q", m.Cfg.Driver)
	}
	if err == nil {
		raw, err = m.open(raw)
	}
	if err != nil {
		return nil, false, false, err
	}
	a, isJSON, err = m.parseSession(raw)
	return a, isJSON, double, err
}

// store writes a redis session; file sessions are rewritten under their lock in mutate.
func (m *SessionManager) store(ctx context.Context, id string, a *Array, isJSON, double bool) error {
	if m.Cfg.Driver != "redis" || m.Redis == nil {
		return errInertiaSessionWrite
	}
	b, err := m.seal(a, isJSON, double)
	if err != nil {
		return err
	}
	// XX: never resurrect a session that logout/expiry deleted since we read it. KeepTTL: like Laravel, the
	// lifetime is refreshed by the PHP lane, not by us. (The read-modify-write itself is not atomic, as in
	// Laravel's own handler; a concurrent PHP save in that window wins or loses whole.)
	ok, err := m.Redis.SetXX(ctx, m.Prefix+id, b, redis.KeepTTL).Result()
	if err == nil && !ok {
		return errors.New("laneshift: session vanished while updating it")
	}
	return err
}

// mutate is read-modify-write (not atomic, same as Laravel's own handler).
func (m *SessionManager) mutate(ctx context.Context, id string, fn func(a *Array, isJSON bool) error) error {
	if m.Cfg.Driver == "file" {
		return m.updateFile(id, func(raw []byte) ([]byte, error) {
			raw, err := m.open(raw)
			if err != nil {
				return nil, err
			}
			a, isJSON, err := m.parseSession(raw)
			if err != nil {
				return nil, err
			}
			if err := fn(a, isJSON); err != nil {
				return nil, err
			}
			return m.seal(a, isJSON, false)
		})
	}
	a, isJSON, double, err := m.loadAny(ctx, nil, id)
	if err != nil {
		return err
	}
	if err := fn(a, isJSON); err != nil {
		return err
	}
	return m.store(ctx, id, a, isJSON, double)
}

// ReadSessionState loads the session named by the request cookie. A request
// without a session yields an empty state, not an error. With the cookie store
// the aged flash data reaches the browser through Commit.
func ReadSessionState(ctx context.Context, m *SessionManager, r *http.Request) (*SessionState, error) {
	id, err := m.SessionID(r)
	if err != nil {
		return &SessionState{}, nil
	}
	return readSessionState(ctx, m, r, id)
}

// ReadSessionStateByID reads errors, old input, Inertia flash data and flags,
// ages the Laravel flash data and writes it back when it changed (redis and file
// stores; with the database driver aging is skipped). The cookie store needs the
// request: use ReadSessionState.
func ReadSessionStateByID(ctx context.Context, m *SessionManager, id string) (*SessionState, error) {
	return readSessionState(ctx, m, nil, id)
}

func readSessionState(ctx context.Context, m *SessionManager, r *http.Request, id string) (*SessionState, error) {
	a, isJSON, double, err := m.loadAny(ctx, r, id)
	if errors.Is(err, ErrNoSession) {
		return &SessionState{}, nil
	}
	if err != nil {
		return nil, err
	}
	st, changed := stateFromArray(a)
	st.ID, st.isJSON, st.double = id, isJSON, double
	switch {
	case m.Cfg.Driver == "cookie":
		st.cookie, st.dirty, st.https = a, changed, r.Header.Get("X-Forwarded-Proto") == "https"
	case changed && m.Cfg.Driver == "redis":
		if err := m.store(ctx, id, a, isJSON, double); err != nil {
			return st, err
		}
	case changed && m.Cfg.Driver == "file":
		if err := m.mutate(ctx, id, func(a *Array, _ bool) error { ageFlash(a); return nil }); err != nil {
			return st, err
		}
	}
	return st, nil
}

// ---- flash writer ----

func phpify(v any) any {
	switch x := v.(type) {
	case nil, bool, string, int64, float64:
		return x
	case int:
		return int64(x)
	case json.Number:
		return inertiaNormJSON(x)
	case map[string]any, []any:
		return normPHP(inertiaNormJSON(x))
	case *Array:
		return x
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var g any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	_ = dec.Decode(&g)
	return normPHP(inertiaNormJSON(g))
}

func normPHP(v any) any {
	if a, ok := v.(*Array); ok {
		n := &Array{Keys: a.Keys}
		for _, e := range a.Values {
			n.Values = append(n.Values, normPHP(e))
		}
		return n
	}
	return phpify(v)
}

func mapToArray(m map[string]any) *Array {
	a, _ := inertiaNormJSON(m).(*Array)
	return normPHP(a).(*Array)
}

// viewErrorBag builds Illuminate\Support\ViewErrorBag with protected-property mangling.
func viewErrorBag(b ErrorBags) *Object {
	names := make([]string, 0, len(b))
	for n := range b {
		names = append(names, n)
	}
	sort.Strings(names)
	bags := &Array{}
	for _, n := range names {
		fields := make([]string, 0, len(b[n]))
		for f := range b[n] {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		msgs := &Array{}
		for _, f := range fields {
			msgs.Keys = append(msgs.Keys, f)
			msgs.Values = append(msgs.Values, inertiaList(b[n][f]))
		}
		mb := &Object{Class: `Illuminate\Support\MessageBag`, Props: &Array{
			Keys:   []any{"\x00*\x00messages", "\x00*\x00format"},
			Values: []any{msgs, ":message"}}}
		bags.Keys = append(bags.Keys, n)
		bags.Values = append(bags.Values, mb)
	}
	return &Object{Class: `Illuminate\Support\ViewErrorBag`, Props: &Array{
		Keys: []any{"\x00*\x00bags"}, Values: []any{bags}}}
}

// applyFlash writes the flash values and lists their keys in _flash.old (the
// post-aging form: the next request sees them as flashed by the previous one).
func applyFlash(a *Array, in SessionFlash, isJSON bool) error {
	var keys []string
	if len(in.Errors) > 0 {
		if isJSON { // Store::prepareErrorBagForSerialization
			bags := map[string]any{}
			for name, fields := range in.Errors {
				bags[name] = map[string]any{"format": ":message", "messages": fields}
			}
			a.Set("errors", mapToArray(bags))
		} else {
			a.Set("errors", viewErrorBag(in.Errors))
		}
		keys = append(keys, "errors")
	}
	if in.Old != nil {
		a.Set("_old_input", mapToArray(in.Old))
		keys = append(keys, "_old_input")
	}
	if len(in.Flash) > 0 {
		dotSet(a, "inertia.flash_data", mapToArray(in.Flash))
		keys = append(keys, "inertia.flash_data")
	}
	cur, _ := dotGet(a, "_flash.old")
	list := listStrings(cur)
	for _, k := range keys {
		if !contains(list, k) {
			list = append(list, k)
		}
	}
	dotSet(a, "_flash.old", inertiaList(list))
	if nw, _ := dotGet(a, "_flash.new"); nw == nil {
		dotSet(a, "_flash.new", inertiaList(nil))
	}
	return nil
}

// WriteFlash stores errors, old input and flash data for the next request
// (redis and file stores; the cookie store needs SessionState.WriteFlash).
func WriteFlash(ctx context.Context, m *SessionManager, sessionID string, in SessionFlash) error {
	if !m.storeWritable() {
		return errInertiaSessionWrite
	}
	return m.mutate(ctx, sessionID, func(a *Array, isJSON bool) error { return applyFlash(a, in, isJSON) })
}

// WriteFlash is WriteFlash for every store that can be written: the cookie store puts it on resp.
func (st *SessionState) WriteFlash(ctx context.Context, m *SessionManager, resp *InertiaResponse, in SessionFlash) error {
	if m.Cfg.Driver != "cookie" {
		return WriteFlash(ctx, m, st.ID, in)
	}
	if st.cookie == nil {
		return ErrNoSession
	}
	if err := applyFlash(st.cookie, in, st.isJSON); err != nil {
		return err
	}
	return st.putCookie(m, resp)
}

func (st *SessionState) putCookie(m *SessionManager, resp *InertiaResponse) error {
	st.dirty = true
	b, err := m.seal(st.cookie, st.isJSON, false)
	if err != nil {
		return err
	}
	return m.setSessionCookie(resp.Headers, st.ID, b, st.https)
}

// Commit applies what a finished response asks of the session: drop the keys it
// consumed (Forget) and keep the flashed data for the next request (Reflash).
// A version-change response (X-Inertia-Version set) also keeps errors and old input.
// With the cookie store this is also what puts the aged data on the response.
func (st *SessionState) Commit(ctx context.Context, m *SessionManager, resp *InertiaResponse) error {
	if st == nil || st.ID == "" || m == nil || resp == nil || (!resp.Reflash && len(resp.Forget) == 0 && !st.dirty && resp.PreviousURL == "") {
		return nil
	}
	apply := func(a *Array, isJSON bool) error {
		for _, k := range resp.Forget {
			dotForget(a, k)
		}
		if resp.PreviousURL != "" {
			dotSet(a, "_previous.url", resp.PreviousURL)
			var route any
			if resp.PreviousRoute != "" {
				route = resp.PreviousRoute
			}
			dotSet(a, "_previous.route", route)
		}
		if !resp.Reflash {
			return nil
		}
		in := SessionFlash{Flash: st.Flash}
		if resp.Headers.Get("X-Inertia-Version") != "" {
			in.Errors, in.Old = st.Errors, st.Old
		}
		if len(in.Flash) == 0 && len(in.Errors) == 0 && in.Old == nil {
			return nil
		}
		return applyFlash(a, in, isJSON)
	}
	if m.Cfg.Driver == "cookie" {
		if st.cookie == nil {
			return ErrNoSession
		}
		if err := apply(st.cookie, st.isJSON); err != nil {
			return err
		}
		return st.putCookie(m, resp)
	}
	if !m.storeWritable() {
		return errInertiaSessionWrite
	}
	return m.mutate(ctx, st.ID, apply)
}
