// Package parity diffs the Go lane against real Laravel 13.48. Cases and the oracle live in
// ../../tests/parity (run notes at the top of oracle.php). Needs PARITY_REDIS_PORT (a throwaway Redis, never your own).
package parity

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	ls "github.com/dply-io/laneshift/go"
	"github.com/redis/go-redis/v9"
)

const (
	key32 = "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	old32 = "base64:Hh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4="
	now   = 1_800_000_000
	dir   = "../../tests/parity"
)

var (
	rdb  *redis.Client
	port string
	ctx  = context.Background()
)

func TestMain(m *testing.M) {
	port = os.Getenv("PARITY_REDIS_PORT")
	if port == "" { // needs tests/parity/php and a throwaway redis: skipped by a plain `go test ./...`
		fmt.Fprintln(os.Stderr, "parity skipped: set PARITY_REDIS_PORT to a throwaway redis")
		os.Exit(0)
	}
	if port == "6379" {
		fmt.Fprintln(os.Stderr, "set PARITY_REDIS_PORT to a throwaway redis (not 6379)")
		os.Exit(1)
	}
	rdb = redis.NewClient(&redis.Options{Addr: "127.0.0.1:" + port})
	os.MkdirAll(dir+"/out", 0o755)
	os.Remove(dir + "/out/go.jsonl")
	os.Exit(m.Run())
}

// ---- reporting ----

type area struct {
	t     *testing.T
	name  string
	n     int
	bad   int
	kinds map[string]int
}

func newArea(t *testing.T, name string) *area {
	a := &area{t: t, name: name, kinds: map[string]int{}}
	t.Cleanup(func() {
		t.Logf("%s: %d cases, %d mismatches %v", name, a.n, a.bad, a.kinds)
		if a.bad > 0 {
			t.Errorf("%s: %d of %d cases differ from Laravel (tests/parity/out/go.jsonl)", name, a.bad, a.n)
		}
	})
	return a
}

func (a *area) check(ok bool, kind string, id any, input, php, got any) {
	a.n++
	if ok {
		return
	}
	a.bad++
	a.kinds[kind]++
	f, _ := os.OpenFile(dir+"/out/go.jsonl", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	defer f.Close()
	b := func(v any) string {
		var buf bytes.Buffer
		e := json.NewEncoder(&buf)
		e.SetEscapeHTML(false)
		if err := e.Encode(v); err != nil {
			return fmt.Sprintf("%#v", v)
		}
		s := strings.TrimSpace(buf.String())
		if len(s) > 400 {
			s = s[:400] + "..."
		}
		return s
	}
	line, _ := json.Marshal(map[string]any{"lane": "go", "area": a.name, "kind": kind, "id": id, "input": b(input), "php": b(php), "got": b(got)})
	f.Write(append(line, '\n'))
}

// guard turns a panic into a result so one bad case does not hide the rest.
func guard(f func()) (panicked string) {
	defer func() {
		if r := recover(); r != nil {
			panicked = fmt.Sprint("panic: ", r)
		}
	}()
	f()
	return
}

// ---- oracle ----

func load[T any](t *testing.T, name string) []T {
	b, err := os.ReadFile(dir + "/cases/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var out []T
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func php(t *testing.T, op string, in, out any) {
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("php", dir+"/oracle.php", op, port)
	cmd.Stdin = bytes.NewReader(b)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	if err := cmd.Run(); err != nil {
		t.Fatalf("php %s: %v %s %s", op, err, so.String(), se.String())
	}
	d := json.NewDecoder(&so)
	d.UseNumber()
	if err := d.Decode(out); err != nil {
		t.Fatalf("php %s: %v", op, err)
	}
}

// ---- tagged values (see oracle.php) ----

func tstr(s string) map[string]any {
	if utf8.ValidString(s) {
		return map[string]any{"s": s}
	}
	return map[string]any{"x": base64.StdEncoding.EncodeToString([]byte(s))}
}

func tag(v any) any {
	switch x := v.(type) {
	case nil, bool:
		return x
	case int64:
		return map[string]any{"i": strconv.FormatInt(x, 10)}
	case int:
		return map[string]any{"i": strconv.Itoa(x)}
	case float64:
		return map[string]any{"f": strconv.FormatFloat(x, 'g', -1, 64)}
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return tag(n)
		}
		f, _ := x.Float64()
		return tag(f)
	case string:
		return tstr(x)
	case []any:
		out := []any{}
		for i, e := range x {
			out = append(out, []any{tag(int64(i)), tag(e)})
		}
		return map[string]any{"a": out}
	case map[string]any:
		a := &ls.Array{}
		for k, e := range x {
			a.Keys, a.Values = append(a.Keys, k), append(a.Values, e)
		}
		return tag(a)
	case *ls.Array:
		out := []any{}
		for i := range x.Keys {
			out = append(out, []any{tag(x.Keys[i]), tag(x.Values[i])})
		}
		return map[string]any{"a": out}
	case *ls.Object:
		p := []any{}
		if x.Props != nil {
			for i := range x.Props.Keys {
				p = append(p, []any{tstr(fmt.Sprint(x.Props.Keys[i])), tag(x.Props.Values[i])})
			}
		}
		return map[string]any{"o": x.Class, "p": p}
	}
	return fmt.Sprintf("untaggable %T", v)
}

func untag(t any) any {
	m, ok := t.(map[string]any)
	if !ok {
		return t
	}
	if s, ok := m["i"].(string); ok {
		n, _ := strconv.ParseInt(s, 10, 64)
		return n
	}
	if s, ok := m["f"].(string); ok {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	if s, ok := m["s"].(string); ok {
		return s
	}
	if s, ok := m["x"].(string); ok {
		b, _ := base64.StdEncoding.DecodeString(s)
		return string(b)
	}
	if c, ok := m["o"].(string); ok {
		p := &ls.Array{}
		for _, kv := range m["p"].([]any) {
			e := kv.([]any)
			p.Keys, p.Values = append(p.Keys, untag(e[0])), append(p.Values, untag(e[1]))
		}
		return &ls.Object{Class: c, Props: p}
	}
	a := &ls.Array{}
	for _, kv := range m["a"].([]any) {
		e := kv.([]any)
		a.Keys, a.Values = append(a.Keys, untag(e[0])), append(a.Values, untag(e[1]))
	}
	return a
}

// same compares two decoded JSON trees; {"f":..} tags compare as floats, plain numbers by value.
func same(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		if s, ok := x["f"].(string); ok {
			t, ok := y["f"].(string)
			f, _ := strconv.ParseFloat(s, 64)
			g, _ := strconv.ParseFloat(t, 64)
			return ok && (math.Float64bits(f) == math.Float64bits(g) || math.IsNaN(f) && math.IsNaN(g))
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !same(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !same(x[i], y[i]) {
				return false
			}
		}
		return true
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		if x.String() == y.String() {
			return true
		}
		// integers must be exact; floats by value
		if !strings.ContainsAny(x.String()+y.String(), ".eE") {
			return false
		}
		f, _ := x.Float64()
		g, _ := y.Float64()
		return f == g
	}
	return reflect.DeepEqual(a, b)
}

// tree re-reads a Go value the way the oracle's JSON is read.
func tree(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return "unmarshalable: " + err.Error()
	}
	return parse(string(b))
}

func parse(s string) any {
	var out any
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	if err := d.Decode(&out); err != nil {
		return "bad json: " + s
	}
	return out
}

// ---- validation ----

type vcase struct {
	ID        int
	Input     string
	Rules     map[string]string
	Pass      bool
	Errors    any
	Validated *string
}

func emptyish(v any) any {
	if m, ok := v.(map[string]any); ok && len(m) == 0 {
		return []any{}
	}
	return v
}

func TestParityValidation(t *testing.T) {
	a := newArea(t, "validation")
	for _, c := range load[vcase](t, "validation") {
		var out ls.Validated
		var errs *ls.ValidationErrors
		p := guard(func() {
			v, err := ls.ValidatorMakeJSON([]byte(c.Input), c.Rules)
			if err != nil {
				panic(err)
			}
			out, errs = v.Validate()
		})
		in := map[string]any{"input": c.Input, "rules": c.Rules}
		switch {
		case p != "":
			a.check(false, "panic", c.ID, in, c.Pass, p)
		case (errs == nil) != c.Pass:
			kind := "lane-rejects-valid"
			if errs == nil {
				kind = "lane-accepts-invalid"
			}
			var got any = "passes"
			if errs != nil {
				got = tree(errs)
			}
			a.check(false, kind, c.ID, in, map[string]any{"pass": c.Pass, "errors": c.Errors}, got)
		case errs != nil:
			m, _ := tree(errs).(map[string]any)
			a.check(same(emptyish(c.Errors), emptyish(m["errors"])), "messages", c.ID, in, c.Errors, m["errors"])
		default:
			want := parse(*c.Validated)
			got := tree(out)
			a.check(same(emptyish(want), emptyish(got)), "validated-data", c.ID, in, want, got)
		}
	}
}

// ---- encryption ----

func TestParityCrypt(t *testing.T) {
	a := newArea(t, "crypt")
	type c struct {
		ID                               int
		Kind, Name, Cipher, Key, Payload string
		Value                            any
		OK                               bool
	}
	var back []map[string]any
	var backCase []c
	for _, x := range load[c](t, "crypt") {
		crypt, err := ls.NewCrypt(x.Key)
		if x.Kind == "previous" {
			crypt, err = ls.NewCrypt(x.Key, old32)
		}
		if err != nil {
			t.Fatal(err)
		}
		crypt.Cipher = strings.ToLower(x.Cipher)
		var got any
		var derr error
		p := guard(func() {
			if x.Kind == "value" {
				got, derr = crypt.Decrypt(x.Payload)
			} else {
				got, derr = crypt.DecryptString(x.Payload)
			}
		})
		in := map[string]any{"cipher": x.Cipher, "name": x.Name, "value": x.Value, "payload": x.Payload}
		if p != "" {
			a.check(false, "panic", x.ID, in, x.OK, p)
			continue
		}
		if x.Kind == "tamper" {
			switch {
			case !x.OK:
				a.check(derr != nil, "tamper-accepted", x.ID, map[string]any{"cipher": x.Cipher, "mutation": x.Name, "payload": x.Payload}, "DecryptException", got)
			case derr != nil:
				a.check(false, "lane-rejects-valid-payload:"+x.Name, x.ID, in, x.Value, derr.Error())
			default:
				a.check(same(x.Value, tag(got)), "value:"+x.Name, x.ID, in, x.Value, tag(got))
			}
			continue
		}
		if derr != nil {
			a.check(false, "decrypt-php-payload", x.ID, in, x.Value, derr.Error())
			continue
		}
		a.check(same(x.Value, tag(got)), "decrypt-php-value", x.ID, in, x.Value, tag(got))
		// the other direction: what Go encrypts, PHP reads
		var enc string
		var eerr error
		if p := guard(func() {
			if x.Kind == "value" {
				enc, eerr = crypt.Encrypt(untag(x.Value))
			} else {
				enc, eerr = crypt.EncryptString(untag(x.Value).(string))
			}
		}); p != "" || eerr != nil {
			a.check(false, "encrypt-error", x.ID, in, "payload", fmt.Sprint(p, eerr))
			continue
		}
		back = append(back, map[string]any{"key": x.Key, "cipher": x.Cipher, "payload": enc, "string": x.Kind != "value"})
		backCase = append(backCase, x)
	}
	var res []struct {
		OK    bool
		Value any
		Error string
	}
	php(t, "decrypt", back, &res)
	for i, r := range res {
		x := backCase[i]
		a.check(r.OK && same(x.Value, r.Value), "php-reads-go", x.ID, map[string]any{"cipher": x.Cipher, "kind": x.Kind, "value": x.Value}, x.Value, []any{r.Value, r.Error})
	}
}

// ---- signed URLs ----

func TestParitySigned(t *testing.T) {
	a := newArea(t, "signed")
	type c struct {
		ID                     int
		Kind, Name, Input, URL string
		Expires                *int64
		Absolute, Valid        bool
		Ignore, Previous       []string
	}
	made := []map[string]any{} // the oracle wants a list, also when every URL matched
	var madeCase []c
	for _, x := range load[c](t, "signed") {
		s, err := ls.NewSigned(key32, x.Previous...)
		if err != nil {
			t.Fatal(err)
		}
		s.Now = func() time.Time { return time.Unix(now, 0) }
		if x.Kind == "make" {
			var exp time.Time
			if x.Expires != nil {
				exp = time.Unix(*x.Expires, 0)
			}
			var got string
			if x.Absolute {
				got = s.Make(x.Input, exp)
			} else {
				got = s.MakeRelative(x.Input, exp)
			}
			if got != x.URL {
				full := got
				if !x.Absolute {
					full = "https://app.test" + got
				}
				made = append(made, map[string]any{"url": full, "absolute": x.Absolute})
				x.Name = got
				madeCase = append(madeCase, x)
				continue
			}
			a.n++
			continue
		}
		var verr error
		p := guard(func() {
			if x.Absolute {
				verr = s.Verify(x.URL, x.Ignore)
			} else {
				verr = s.VerifyRelative(x.URL, x.Ignore)
			}
		})
		kind := "lane-rejects-valid:" + x.Name
		if !x.Valid {
			kind = "lane-accepts-invalid:" + x.Name
		}
		a.check(p == "" && (verr == nil) == x.Valid, kind, x.ID, map[string]any{"url": x.URL, "absolute": x.Absolute, "ignore": x.Ignore}, x.Valid, fmt.Sprint(verr == nil, " ", verr, p))
	}
	var ok []bool
	php(t, "verify", made, &ok)
	for i, v := range ok {
		x := madeCase[i]
		kind := "url-bytes-differ-php-accepts"
		if !v {
			kind = "php-rejects-go-url"
		}
		a.check(false, kind, x.ID, map[string]any{"input": x.Input, "expires": x.Expires, "absolute": x.Absolute}, x.URL, x.Name)
	}
}

// ---- cache values ----

// phpSame: Redis stores numbers bare, so PHP reads them back as numeric strings. A lane's int or
// float is the same value only if it prints as that very string.
func phpSame(php any, got any) bool {
	if m, ok := php.(map[string]any); ok {
		if s, ok := m["s"].(string); ok {
			if g, ok := got.(map[string]any); ok {
				if n, ok := g["i"].(string); ok {
					return n == s
				}
				if n, ok := g["f"].(string); ok {
					return n == s
				}
			}
		}
	}
	return same(php, got)
}

type kv struct {
	ID    int    `json:"-"`
	Key   string `json:"key"`
	Value any    `json:"value"`
}

type got struct {
	Value any
	Raw   string
	Error string
}

func TestParityCache(t *testing.T) {
	a := newArea(t, "cache")
	cases := load[struct {
		ID    int
		Key   string
		Value any
	}](t, "cache")
	items := []kv{}
	for _, c := range cases {
		items = append(items, kv{c.ID, c.Key, c.Value})
	}
	run := fmt.Sprintf("go%d:", time.Now().UnixNano())
	phpP, goP := run+"php:", run+"go:"
	var rawPHP []string
	php(t, "cache_put", map[string]any{"prefix": phpP, "items": items}, &rawPHP)
	var phpRead []got
	php(t, "cache_get", map[string]any{"prefix": phpP, "items": items}, &phpRead)

	reader, writer := ls.NewCache(rdb, phpP), ls.NewCache(rdb, goP)
	var written []kv
	var writtenIdx []int
	for i, c := range items {
		want := phpRead[i].Value
		var v any
		var found bool
		var err error
		p := guard(func() { v, found, err = reader.Get(ctx, c.Key) })
		in := map[string]any{"key": c.Key, "value": c.Value}
		a.check(p == "" && err == nil && found && phpSame(want, tag(v)), "read-php-value", c.ID, in, want, []any{tag(v), found, fmt.Sprint(err, p)})

		var werr error
		if p := guard(func() { werr = writer.Forever(ctx, c.Key, untag(c.Value)) }); p != "" || werr != nil {
			a.check(false, "write-error", c.ID, in, "stored", fmt.Sprint(p, werr))
			continue
		}
		written, writtenIdx = append(written, c), append(writtenIdx, i)
	}
	var back []got
	php(t, "cache_get", map[string]any{"prefix": goP, "items": written}, &back)
	for j, r := range back {
		i := writtenIdx[j]
		c := items[i]
		in := map[string]any{"key": c.Key, "value": c.Value}
		a.check(r.Error == "" && same(phpRead[i].Value, r.Value), "php-reads-go", c.ID, in, phpRead[i].Value, []any{r.Value, r.Error})
		if r.Error == "" && same(phpRead[i].Value, r.Value) {
			want, _ := base64.StdEncoding.DecodeString(rawPHP[i])
			gotRaw, _ := base64.StdEncoding.DecodeString(r.Raw)
			a.check(bytes.Equal(want, gotRaw), "stored-bytes-differ", c.ID, in, string(want), string(gotRaw))
		}
	}
}

type step struct {
	Op, Key string
	Arg     any
	TTL     int
}

func cacheScript() []step {
	s := func(v string) any { return map[string]any{"s": v} }
	i := func(v int) any { return map[string]any{"i": strconv.Itoa(v)} }
	var out []step
	add := func(op, k string, arg any, ttl int) { out = append(out, step{op, k, arg, ttl}) }
	for n, v := range []any{i(1), i(0), i(-5), s("10"), s("abc"), s("1.5"), nil, false, true, map[string]any{"a": []any{}}} {
		k := fmt.Sprintf("s%d", n)
		add("add", k, v, 100)
		add("add", k, i(99), 100)
		add("get", k, nil, 0)
		add("increment", k, i(3), 0)
		add("get", k, nil, 0)
		add("forget", k, nil, 0)
		add("forget", k, nil, 0)
		add("increment", k, i(2), 0)
		add("put", k, v, 0)
		add("get", k, nil, 0)
		add("add", k+"z", v, 0)
		add("get", k+"z", nil, 0)
		add("put", k+"n", v, -1)
		add("get", k+"n", nil, 0)
		add("put", k+"t", v, 50)
	}
	return out
}

func TestParityCacheOps(t *testing.T) {
	a := newArea(t, "cache-ops")
	steps := cacheScript()
	run := fmt.Sprintf("goops%d:", time.Now().UnixNano())
	var ops []any
	for _, s := range steps {
		ops = append(ops, []any{s.Op, s.Key, s.Arg, s.TTL})
	}
	var want []struct {
		Result any
		TTL    int
		Error  bool
	}
	php(t, "cache_op", map[string]any{"prefix": run + "php:", "ops": ops}, &want)
	c := ls.NewCache(rdb, run+"go:")
	for n, s := range steps {
		var res any
		var err error
		ttl := time.Duration(s.TTL) * time.Second
		p := guard(func() {
			switch s.Op {
			case "add":
				res, err = c.Add(ctx, s.Key, untag(s.Arg), ttl)
			case "put":
				// Laravel's put with ttl <= 0 is forget(), which answers whether a key was there; Go's Put answers only err
				existed := true
				if ttl <= 0 {
					existed, err = c.Has(ctx, s.Key)
				}
				if err == nil {
					err = c.Put(ctx, s.Key, untag(s.Arg), ttl)
				}
				res = err == nil && existed
			case "increment":
				res, err = c.Increment(ctx, s.Key, untag(s.Arg).(int64))
			case "get":
				res, _, err = c.Get(ctx, s.Key)
			case "forget":
				res, err = c.Forget(ctx, s.Key)
			}
		})
		w := want[n]
		left := int(rdb.TTL(ctx, run+"go:"+s.Key).Val() / time.Second)
		if d := rdb.TTL(ctx, run+"go:"+s.Key).Val(); d < 0 {
			left = int(d) // -1 no ttl, -2 missing
		}
		ok := p == "" && (err != nil) == w.Error && (w.Error || phpSame(w.Result, tag(res))) && (left == w.TTL || left > 0 && w.TTL > 0 && math.Abs(float64(left-w.TTL)) <= 2)
		a.check(ok, s.Op, n, map[string]any{"op": s.Op, "key": s.Key, "arg": s.Arg, "ttl": s.TTL}, []any{w.Result, w.Error, w.TTL}, []any{tag(res), fmt.Sprint(err, p), left})
	}
}

// ---- locks ----

func TestParityLocks(t *testing.T) {
	a := newArea(t, "locks")
	run := fmt.Sprintf("golk%d:", time.Now().UnixNano())
	c := ls.NewCache(rdb, run+"mix:")
	type st struct {
		who, op, name, owner string
		secs                 int
	}
	var steps []st
	names := []string{"l", "é😀", "a b", "", "x:y", "{t}", "nl\n", strings.Repeat("n", 300), "0", "report:1"}
	for _, n := range names {
		for _, secs := range []int{30, 0} {
			k := n + fmt.Sprint(secs)
			for _, first := range []string{"php", "go"} {
				second := map[string]string{"php": "go", "go": "php"}[first]
				kk := k + first
				steps = append(steps,
					st{first, "acquire", kk, "own-" + first, secs},
					st{second, "acquire", kk, "own-" + second, secs},
					st{second, "release", kk, "own-" + second, secs},
					st{second, "release", kk, "own-" + first, secs}, // restored by owner token
					st{second, "acquire", kk, "own é \"2\"", secs},
					st{first, "release", kk, "own é \"2\"", secs},
					st{first, "release", kk, "own é \"2\"", secs},
				)
			}
		}
	}
	type res struct {
		OK    bool
		Owner string
		TTL   int
	}
	var all []any
	for _, s := range steps {
		all = append(all, []any{s.op, s.name, s.owner, s.secs})
	}
	var want []res
	php(t, "lock", map[string]any{"prefix": run + "php:", "ops": all}, &want)
	for i, s := range steps {
		var g res
		if s.who == "php" {
			var one []res
			php(t, "lock", map[string]any{"prefix": run + "mix:", "ops": []any{all[i]}}, &one)
			g = one[0]
		} else {
			l := c.Lock(s.name, time.Duration(s.secs)*time.Second, s.owner)
			var ok bool
			var err error
			if s.op == "acquire" {
				ok, err = l.Acquire(ctx)
			} else {
				ok, err = l.Release(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			g = res{ok, rdb.Get(ctx, run+"mix:"+s.name).Val(), 0}
			d := rdb.TTL(ctx, run+"mix:"+s.name).Val()
			g.TTL = int(d / time.Second)
			if d < 0 {
				g.TTL = int(d)
			}
		}
		w := want[i]
		ok := g.OK == w.OK && g.Owner == w.Owner && (g.TTL == w.TTL || g.TTL > 0 && w.TTL > 0 && math.Abs(float64(g.TTL-w.TTL)) <= 2)
		a.check(ok, s.who+"-"+s.op, i, map[string]any{"step": []any{s.who, s.op, s.name, s.owner, s.secs}}, w, g)
	}
}

// ---- rate limiter ----

func TestParityRateKeys(t *testing.T) {
	a := newArea(t, "ratekeys")
	for _, c := range load[struct {
		ID         int
		Key, Clean string
	}](t, "ratekeys") {
		k, _ := base64.StdEncoding.DecodeString(c.Key)
		w, _ := base64.StdEncoding.DecodeString(c.Clean)
		g := ls.CleanKey(string(k))
		a.check(g == string(w), "clean-key", c.ID, fmt.Sprintf("%q", k), fmt.Sprintf("%q", w), fmt.Sprintf("%q", g))
	}
}

type rstep struct {
	Op, Key  string
	N, Decay int
}

func rateScript() []rstep {
	var out []rstep
	add := func(op, k string, n, d int) { out = append(out, rstep{op, k, n, d}) }
	keys := []string{"login:a@b.com|1.2.3.4", "é<>&\"'", "😀", "", "k k", "UPPER", "&amp;", "0"}
	for i, k := range keys {
		for _, max := range []int{0, 1, 3, -1} {
			kk := fmt.Sprintf("%s/%d", k, max)
			d := []int{60, 120, 3600, 0}[i%4]
			add("attempts", kk, 0, 0)
			add("tooMany", kk, max, 0)
			add("remaining", kk, max, 0)
			add("availableIn", kk, 0, 0)
			for range 3 {
				add("hit", kk, 0, d)
				add("tooMany", kk, max, 0)
				add("remaining", kk, max, 0)
			}
			add("availableIn", kk, 0, 0)
			add("increment", kk, 5, d)
			add("increment", kk, -20, d)
			add("attempts", kk, 0, 0)
			add("remaining", kk, max, 0)
			add("reset", kk, 0, 0)
			add("tooMany", kk, max, 0)
			add("increment", kk, 0, d)
			add("clear", kk, 0, 0)
			add("availableIn", kk, 0, 0)
		}
	}
	for _, d := range []int{-5, 0} {
		k := fmt.Sprint("neg", d)
		add("hit", k, 0, d)
		add("attempts", k, 0, 0)
		add("availableIn", k, 0, 0)
		add("tooMany", k, 1, 0)
	}
	return out
}

func TestParityRateOps(t *testing.T) {
	a := newArea(t, "rate-ops")
	steps := rateScript()
	run := fmt.Sprintf("gorl%d:", time.Now().UnixNano())
	var ops []any
	for _, s := range steps {
		ops = append(ops, []any{s.Op, base64.StdEncoding.EncodeToString([]byte(s.Key)), s.N, s.Decay})
	}
	var want []any
	php(t, "rate", map[string]any{"prefix": run + "php:", "ops": ops}, &want)
	l := ls.NewRateLimiter(ls.NewCache(rdb, run+"go:"))
	for i, s := range steps {
		var res any
		var err error
		d := time.Duration(s.Decay) * time.Second
		p := guard(func() {
			switch s.Op {
			case "hit":
				res, err = l.Hit(ctx, s.Key, d)
			case "increment":
				res, err = l.Increment(ctx, s.Key, d, int64(s.N))
			case "attempts":
				res, err = l.Attempts(ctx, s.Key)
			case "tooMany":
				res, err = l.TooManyAttempts(ctx, s.Key, int64(s.N))
			case "remaining":
				res, err = l.Remaining(ctx, s.Key, int64(s.N))
			case "availableIn":
				res, err = l.AvailableIn(ctx, s.Key)
			case "clear":
				err = l.Clear(ctx, s.Key)
			case "reset":
				err = l.ResetAttempts(ctx, s.Key)
				res = "-"
			}
		})
		w, g := want[i], tree(res)
		ok := p == "" && err == nil && (s.Op == "reset" || same(w, g))
		if n, isN := w.(json.Number); !ok && s.Op == "availableIn" && isN {
			x, _ := n.Int64()
			y, _ := res.(int64)
			ok = err == nil && x > 0 && math.Abs(float64(x-y)) <= 3
		}
		a.check(ok, s.Op, i, s, w, []any{res, fmt.Sprint(err, p)})
	}
}

func TestParityRateSignatures(t *testing.T) {
	a := newArea(t, "rate-signatures")
	var in []map[string]any
	var gots []string
	for _, u := range []string{"1", "0", "42", "9223372036854775807", "9b2f0c1e-1111-4222-8333-444455556666", "é", "", "a b"} {
		in, gots = append(in, map[string]any{"user": u}), append(gots, ls.UserSignature(u))
	}
	for _, d := range []string{"", "a.test", "{sub}.a.test"} {
		for _, ip := range []string{"1.2.3.4", "::1", "2001:DB8::1", "fe80::1%en0", "::ffff:1.2.3.4", "127.0.0.1"} {
			in, gots = append(in, map[string]any{"domain": d, "ip": ip}), append(gots, ls.IPSignature(d, ip))
		}
	}
	var want []string
	php(t, "rate_sig", in, &want)
	for i := range want {
		a.check(want[i] == gots[i], "signature", i, in[i], want[i], gots[i])
	}
}

// ---- queue ----

func queueData() []any {
	var out []any
	for _, s := range []string{
		`{}`, `[]`, `{"a":1}`, `[1,2,3]`, `{"a":{}}`, `{"a":[]}`, `{"f":1.0}`, `{"f":1.5}`, `{"f":-0.0}`, `{"f":0.1}`, `{"f":1e25}`, `{"n":9223372036854775807}`, `{"n":-9223372036854775808}`, `{"n":9007199254740993}`, `{"u":18446744073709551615}`,
		`{"s":""}`, `{"s":"é😀 日本"}`, `{"s":"a\u0000b"}`, `{"s":" <>&/\"\\"}`, `{"n":null,"t":true,"f":false}`, `{"0":"a","1":"b"}`, `{"1":"x","0":"y"}`, `{"01":"x","1":"y"}`, `{"-1":1}`, `{"":1}`, `[null]`, `[[]]`, `[{}]`, `[[1,[2,[3,[4]]]]]`,
		`{"d":"2024-02-30T25:00:00+14:00"}`, `{"z":1,"a":2}`, `{"9223372036854775808":1}`, `{"big":[1e3,100.0,10]}`,
		`null`, `true`, `5`, `1.5`, `"str"`, `""`,
	} {
		out = append(out, json.RawMessage(s))
	}
	return out
}

func newQueue() *ls.Queue {
	cfg := &ls.Config{}
	q := ls.NewQueue(cfg, rdb, nil, "go")
	return q
}

func TestParityQueueGoToPHP(t *testing.T) {
	a := newArea(t, "queue-go-to-php")
	q := newQueue()
	name := fmt.Sprintf("p%d", time.Now().UnixNano())
	var ids []string
	var sent []json.RawMessage
	for i, d := range queueData() {
		id, err := q.Push(ctx, name, "Name é/"+strconv.Itoa(i), "h", d, 0)
		if err != nil {
			a.check(false, "push-error", i, d, "pushed", err.Error())
			continue
		}
		ids, sent = append(ids, id), append(sent, d.(json.RawMessage))
	}
	// one at a time, so a job PHP cannot read does not hide the next
	for i, id := range ids {
		var res []struct {
			OK                                             bool
			Error, UUID, DisplayName, Class, Lane, Handler string
			Attempts                                       int
			Payload, Args                                  any
		}
		php(t, "queue_pop", map[string]any{"queue": name, "n": 1}, &res)
		if len(res) == 0 {
			a.check(false, "lost", i, sent[i], "a job", "none")
			continue
		}
		r := res[0]
		var want []struct{ Value any }
		phpDecode(t, string(sent[i]), &want)
		a.check(r.OK && r.UUID == id && r.Lane == "go" && r.Handler == "h" && r.Attempts == 1 && same(want[0].Value, r.Payload), "php-reads-go", i, string(sent[i]), want[0].Value, []any{r.Payload, r.Error})
	}
}

// phpDecode asks PHP for tag(json_decode(s, true)) by round-tripping through the cache.
func phpDecode(t *testing.T, s string, out *[]struct{ Value any }) {
	cmd := exec.Command("php", "-r", `require $argv[1]."/decode.php";`, dir)
	cmd.Stdin = strings.NewReader(s)
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("decode: %v %s", err, b)
	}
	*out = []struct{ Value any }{{parse(string(b))}}
}

func TestParityQueuePHPToGo(t *testing.T) {
	a := newArea(t, "queue-php-to-go")
	var items []any
	for _, d := range queueData() {
		var v []struct{ Value any }
		phpDecode(t, string(d.(json.RawMessage)), &v)
		if m, ok := v[0].Value.(map[string]any); ok && m["a"] != nil { // RunLaneJob takes arrays only
			items = append(items, v[0].Value)
		}
	}
	for i, item := range items {
		q := newQueue()
		name := fmt.Sprintf("g%d-%d", time.Now().UnixNano(), i)
		var res []struct {
			OK          bool
			JSON, Error string
		}
		php(t, "queue_push", map[string]any{"queue": name, "lane": "go", "items": []any{item}}, &res)
		if !res[0].OK {
			continue
		}
		var args, handler string
		var found bool
		var err error
		p := guard(func() {
			found, err = q.WorkOnce(ctx, name, func(_ context.Context, j *ls.Job) error {
				args, handler = string(j.Args), j.Handler
				return nil
			})
		})
		g := any("handler not run")
		if handler != "" {
			g = parse(args)
		}
		a.check(p == "" && err == nil && found && handler == "h" && same(emptyish(parse(res[0].JSON)), emptyish(g)), "go-reads-php", i, item, res[0].JSON, []any{args, fmt.Sprint(err, p)})
	}
}

func TestParityQueueGoToGo(t *testing.T) {
	a := newArea(t, "queue-go-to-go")
	for i, d := range queueData() {
		q := newQueue()
		name := fmt.Sprintf("gg%d-%d", time.Now().UnixNano(), i)
		if _, err := q.Push(ctx, name, "n", "h", d, 0); err != nil {
			continue
		}
		var args string
		_, err := q.WorkOnce(ctx, name, func(_ context.Context, j *ls.Job) error { args = string(j.Args); return nil })
		sent := string(d.(json.RawMessage))
		a.check(err == nil && args != "" && same(parse(sent), parse(args)), "args-changed", i, sent, sent, []any{args, fmt.Sprint(err)})
	}
}

// ---- resources and pagination ----

func TestParityResource(t *testing.T) {
	a := newArea(t, "resource")
	type c struct {
		ID                              int
		Kind, Path, JSON, Rows, Encoded string
		Items, Total, Per, Page         int
		Query                           [][2]string
		Cursor                          *string
		Decoded                         *struct {
			Next   bool
			Params any
		}
	}
	items := func(n int) []any {
		out := []any{}
		for i := 1; i <= n; i++ {
			out = append(out, map[string]any{"id": i, "name": fmt.Sprintf("n%d é/<&>", i)})
		}
		return out
	}
	for _, x := range load[c](t, "resource") {
		var q []ls.Param
		for _, kv := range x.Query {
			q = append(q, ls.Param{Key: kv[0], Value: kv[1]})
		}
		var res any
		p := guard(func() {
			switch x.Kind {
			case "length":
				res = ls.Paginate(items(x.Items), x.Total, x.Per, x.Page, x.Path, q)
			case "simple":
				res = ls.SimplePaginate(items(x.Items), x.Per, x.Page, x.Path, q)
			case "cursor":
				var rows []map[string]any
				d := json.NewDecoder(strings.NewReader(x.Rows))
				d.UseNumber()
				d.Decode(&rows)
				var cur *ls.Cursor
				if x.Cursor != nil {
					if cur = ls.DecodeCursor(*x.Cursor); cur == nil {
						panic("cannot decode Laravel cursor " + *x.Cursor)
					}
				}
				res = ls.CursorPaginate(rows, x.Per, x.Path, q, cur, []string{"created_at", "id"})
			case "decode":
				if cur := ls.DecodeCursor(x.Encoded); cur != nil {
					res = map[string]any{"next": cur.PointsToNext, "params": tag(cur.Params)}
				}
			}
		})
		if x.Kind == "decode" {
			var want any
			if x.Decoded != nil {
				want = map[string]any{"next": x.Decoded.Next, "params": x.Decoded.Params}
			}
			g := tree(res)
			ok := p == "" && same(sortPairs(tree(want)), sortPairs(g))
			a.check(ok, "cursor-decode", x.ID, x.Encoded, want, []any{g, p})
			continue
		}
		want, g := parse(x.JSON), tree(res)
		ok := p == "" && same(want, g)
		kind := x.Kind
		if !ok {
			kind += ":" + firstDiff(want, g, "")
		}
		a.check(ok, kind, x.ID, map[string]any{"total": x.Total, "per": x.Per, "page": x.Page, "items": x.Items, "path": x.Path, "query": x.Query, "rows": x.Rows, "cursor": x.Cursor}, x.JSON, []any{g, p})
	}
}

// sortPairs ignores the key order of a tagged array.
func sortPairs(v any) any {
	if m, ok := v.(map[string]any); ok {
		for k, e := range m {
			m[k] = sortPairs(e)
		}
		if l, ok := m["a"].([]any); ok {
			sort.Slice(l, func(i, j int) bool { return fmt.Sprint(l[i]) < fmt.Sprint(l[j]) })
		}
	}
	return v
}

// firstDiff names the first differing field, without list indexes, to group mismatches.
func firstDiff(a, b any, at string) string {
	if x, ok := a.(map[string]any); ok {
		if y, ok := b.(map[string]any); ok {
			keys := []string{}
			for k := range x {
				keys = append(keys, k)
			}
			for k := range y {
				if _, ok := x[k]; !ok {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				if !same(x[k], y[k]) {
					return firstDiff(x[k], y[k], at+"."+k)
				}
			}
		}
	}
	if x, ok := a.([]any); ok {
		if y, ok := b.([]any); ok && len(x) == len(y) {
			for i := range x {
				if !same(x[i], y[i]) {
					return firstDiff(x[i], y[i], at+"[]")
				}
			}
		}
	}
	return at
}

// ---- sessions ----

// canon: arrays as key->value maps (a JSON session loses order and list-ness in any language).
func canon(t any) any {
	m, ok := t.(map[string]any)
	if !ok {
		return t
	}
	if l, ok := m["a"].([]any); ok {
		out := map[string]any{}
		for _, kv := range l {
			e := kv.([]any)
			out[fmt.Sprint(untag(e[0]))] = canon(e[1])
		}
		return out
	}
	if l, ok := m["p"].([]any); ok {
		out := map[string]any{}
		for _, kv := range l {
			e := kv.([]any)
			out[fmt.Sprint(untag(e[0]))] = canon(e[1])
		}
		if c := m["o"]; c != "stdClass" {
			out["__class"] = c
		}
		return out
	}
	return m
}

func TestParitySessions(t *testing.T) {
	for _, serialization := range []string{"php", "json"} {
		t.Run(serialization, func(t *testing.T) {
			a := newArea(t, "session-"+serialization)
			prefix := fmt.Sprintf("gos%d:", time.Now().UnixNano())
			var cases []struct {
				I          int
				ID, Cookie string
				All, User  any
				Token      *string
			}
			php(t, "sessions", map[string]any{"prefix": prefix, "serialization": serialization}, &cases)
			enc, err := ls.NewEncrypter(key32)
			if err != nil {
				t.Fatal(err)
			}
			m := &ls.SessionManager{Enc: enc, Redis: rdb, Prefix: prefix, HashKey: key32,
				Cfg: ls.SessionConfig{Driver: "redis", Cookie: "laravel_session", Guard: "web", Serialization: serialization, Lifetime: 120}}
			for _, c := range cases {
				r := httptest.NewRequest("GET", "/", nil)
				r.AddCookie(&http.Cookie{Name: "laravel_session", Value: c.Cookie})
				var s *ls.Session
				var err error
				p := guard(func() { s, err = m.Load(r) })
				if p != "" || err != nil {
					a.check(false, "load-error", c.I, c.All, "session", fmt.Sprint(p, err))
					continue
				}
				want, got := canon(c.All), canon(tag(s.Data))
				a.check(same(want, got), "data", c.I, c.All, want, got)
				wantAuth := c.User != nil
				wantUser := ""
				if wantAuth {
					wantUser = fmt.Sprint(untag(c.User))
				}
				if wantUser == "" {
					wantAuth = false // an empty id names nobody: the lane has no users table to ask
				}
				_, scalar := untag(c.User).(*ls.Array)
				a.check(s.Authenticated() == wantAuth && (scalar || !wantAuth || s.UserID == wantUser), "user-id", c.I, c.User, wantUser, s.UserID)
				tok := ""
				if c.Token != nil {
					tok = *c.Token
				}
				a.check(s.CSRFToken == tok, "csrf-token", c.I, c.All, tok, s.CSRFToken)
			}
		})
	}
}

// ---- feature flags ----

func TestParityFlags(t *testing.T) {
	a := newArea(t, "flags")
	type c struct {
		ID   int
		Name string
		Flag any
		On   map[string]map[string]bool
	}
	cases := load[c](t, "flags")
	prefix := fmt.Sprintf("gof%d:", time.Now().UnixNano())
	var items []kv
	for _, x := range cases {
		items = append(items, kv{x.ID, ls.FeaturePrefix + x.Name, x.Flag})
	}
	var raw []string
	php(t, "cache_put", map[string]any{"prefix": prefix, "items": items}, &raw)
	f := ls.NewFeatures(ls.NewCache(rdb, prefix), "go")
	for _, x := range cases {
		users := []string{}
		for u := range x.On["go"] {
			users = append(users, u)
		}
		sort.Strings(users)
		for _, u := range users {
			who := ls.Who{Lane: "go"}
			if u != "-" {
				who.UserID = u[1:]
			}
			var on bool
			p := guard(func() { on = f.Enabled(ctx, x.Name, who) })
			kind := "on-in-go-off-in-php"
			if x.On["go"][u] {
				kind = "off-in-go-on-in-php"
			}
			a.check(p == "" && on == x.On["go"][u], kind, x.ID, map[string]any{"flag": x.Flag, "user": who.UserID}, x.On["go"][u], on)
		}
	}
}
