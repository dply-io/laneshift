package laneshift

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zeebo/xxh3"
)

// Inertia server protocol (ARCHITECTURE.md section 32), modelled on
// inertia-laravel 3.8.x. Not implemented: DevTools.

// PageMode selects how the first-load page object is embedded.
type PageMode int

const (
	// PageScript is the v3 shell: <script data-page="app" type="application/json">.
	PageScript PageMode = iota
	// PageAttribute is the v1/v2 shell: <div id="app" data-page="...">.
	PageAttribute
)

// VersionAlgo hashes the asset manifest.
type VersionAlgo int

const (
	VersionXXH128 VersionAlgo = iota
	VersionMD5
)

// InertiaPage is what a RootView sees besides the encoded JSON.
type InertiaPage struct {
	Component, URL, Version string
	// Head is @inertiaHead (server-side rendering), Body is @inertia: the
	// server-rendered root, else the client-side tag.
	Head, Body string
}

// InertiaConfig configures Inertia. The zero value is usable.
type InertiaConfig struct {
	RootID         string // default "app"
	PageMode       PageMode
	Version        string // explicit version, overrides the manifest hash
	VersionFunc    func(*InertiaRequest) string
	VersionAlgo    VersionAlgo
	PublicDir      string // default "public"
	AssetURL       string // app.asset_url: version = hash(AssetURL)
	EncryptHistory bool
	// RootView renders the HTML document; pageJSON is already safe to embed
	// (script mode: JSON_HEX_TAG, attribute mode: HTML-escaped).
	RootView func(pageJSON string, page *InertiaPage) string
	// Share returns props shared with every page (the errors prop is added first).
	Share func(req *InertiaRequest, s *Session) *InertiaProps
	// User maps a session user id to a JSON value (demo convention for share.auth.user).
	User               func(id string) any
	WithAllErrors      bool
	HideSharedPropKeys bool
	Sessions           *SessionManager // needed by Request and Commit

	// PreserveBigIntegers (inertia.preserve_big_integers) sends integers outside
	// JavaScript's safe range as {"$bigint": "..."}.
	PreserveBigIntegers bool
	// StorePreviousURL (inertia.store_previous_url) makes Commit store Inertia GET visits.
	StorePreviousURL bool
	// SSRURL (inertia.ssr.url) of the Node SSR server, e.g. http://127.0.0.1:13714; "" = no SSR.
	SSRURL     string
	SSRTimeout time.Duration // default 30s
}

// Inertia is the protocol engine.
type Inertia struct{ Config InertiaConfig }

// NewInertia builds an engine.
func NewInertia(cfg InertiaConfig) *Inertia {
	if cfg.RootID == "" {
		cfg.RootID = "app"
	}
	if cfg.PublicDir == "" {
		cfg.PublicDir = "public"
	}
	if cfg.SSRTimeout == 0 {
		cfg.SSRTimeout = 30 * time.Second
	}
	return &Inertia{Config: cfg}
}

// InertiaRequest is the slice of an HTTP request the protocol needs.
type InertiaRequest struct {
	Method  string
	URL     string // path+query as sent
	Origin  string // scheme://host, used to absolutize Location headers
	Headers http.Header
	Session *SessionState
	Auth    *Session
	Ctx     context.Context

	RouteName           string // stored as _previous.route with the previous URL
	PreserveBigIntegers *bool  // ->preserveBigIntegers() for this response; nil = the config value
	DisableSSR          bool

	forget []string
}

// prefetch is Request::prefetch().
func (r *InertiaRequest) prefetch() bool {
	for _, h := range []string{"X-Moz", "Purpose", "Sec-Purpose"} {
		if strings.EqualFold(r.Header(h), "prefetch") {
			return true
		}
	}
	return false
}

// NewInertiaRequest wraps an *http.Request. origin "" derives it from the request.
func NewInertiaRequest(r *http.Request, origin string) *InertiaRequest {
	if origin == "" {
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		origin = scheme + "://" + r.Host
	}
	return &InertiaRequest{Method: r.Method, URL: r.URL.RequestURI(), Origin: origin,
		Headers: r.Header, Auth: FromContext(r.Context()), Ctx: r.Context()}
}

// NewInertiaRequestParts builds a request from plain parts (tests, other servers).
func NewInertiaRequestParts(method, url string, headers map[string]string) *InertiaRequest {
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	return &InertiaRequest{Method: strings.ToUpper(method), URL: url, Headers: h, Ctx: context.Background()}
}

// WithSession supplies the flashed session state.
func (r *InertiaRequest) WithSession(s *SessionState) *InertiaRequest { r.Session = s; return r }

// Header returns a request header.
func (r *InertiaRequest) Header(name string) string { return r.Headers.Get(name) }

// IsInertia reports whether X-Inertia is present.
func (r *InertiaRequest) IsInertia() bool { return r.Header("X-Inertia") != "" }

func (r *InertiaRequest) state() *SessionState {
	if r.Session == nil {
		r.Session = &SessionState{}
	}
	return r.Session
}

func (r *InertiaRequest) abs(u string) string {
	if strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") {
		return r.Origin + u
	}
	return u
}

// InertiaResponse is a protocol response; Commit applies Reflash/Forget to the session.
type InertiaResponse struct {
	Status  int
	Headers http.Header
	Body    string
	Reflash bool     // keep the flashed session data for the next request
	Forget  []string // session keys consumed by this response

	Component                  string // the component Render answered with
	PreviousURL, PreviousRoute string // stored by Commit as the session's previous URL
}

// Write sends the response.
func (resp *InertiaResponse) Write(w http.ResponseWriter) {
	for k, v := range resp.Headers {
		if k == "Set-Cookie" { // keep the ones already set on w
			w.Header()[k] = append(w.Header()[k], v...)
			continue
		}
		w.Header()[k] = v
	}
	w.WriteHeader(resp.Status)
	_, _ = w.Write([]byte(resp.Body))
}

const htmlCT = "text/html; charset=utf-8"

func newResp(status int, ct, body string) *InertiaResponse {
	h := http.Header{}
	h.Set("Content-Type", ct)
	return &InertiaResponse{Status: status, Headers: h, Body: body}
}

func addVary(h http.Header) {
	var out []string
	seen := map[string]bool{}
	for _, v := range h.Values("Vary") {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" && !seen[strings.ToLower(p)] {
				seen[strings.ToLower(p)] = true
				out = append(out, p)
			}
		}
	}
	if !seen["x-inertia"] {
		out = append(out, "X-Inertia")
	}
	h.Set("Vary", strings.Join(out, ", "))
}

// ---- version ----

func (i *Inertia) hash(b []byte) string {
	if i.Config.VersionAlgo == VersionMD5 {
		s := md5.Sum(b)
		return hex.EncodeToString(s[:])
	}
	return XXH128Hex(b)
}

// XXH128Hex is PHP hash('xxh128', b).
func XXH128Hex(b []byte) string {
	h := xxh3.Hash128(b)
	return fmt.Sprintf("%016x%016x", h.Hi, h.Lo)
}

// Version is the asset version: explicit, hook, hash(asset_url), or the hash of
// public/build/manifest.json then public/mix-manifest.json; "" when none.
func (i *Inertia) Version(req *InertiaRequest) string {
	c := i.Config
	switch {
	case c.VersionFunc != nil:
		return c.VersionFunc(req)
	case c.Version != "":
		return c.Version
	case c.AssetURL != "":
		return i.hash([]byte(c.AssetURL))
	}
	for _, rel := range []string{"build/manifest.json", "mix-manifest.json"} {
		if b, err := os.ReadFile(filepath.Join(c.PublicDir, rel)); err == nil { // read per call; cache if hot
			return i.hash(b)
		}
	}
	return ""
}

// ---- props ----

// InertiaProps is an ordered prop list. Values are plain JSON-able values,
// *InertiaProp, func() any (evaluated when included), or *InertiaProps (nested).
type InertiaProps struct {
	keys []string
	vals []any
}

// NewInertiaProps returns an empty list.
func NewInertiaProps() *InertiaProps { return &InertiaProps{} }

// Set adds or replaces (in place) a prop.
func (p *InertiaProps) Set(k string, v any) *InertiaProps {
	for i, kk := range p.keys {
		if kk == k {
			p.vals[i] = v
			return p
		}
	}
	p.keys = append(p.keys, k)
	p.vals = append(p.vals, v)
	return p
}

// Get returns a prop.
func (p *InertiaProps) Get(k string) (any, bool) {
	for i, kk := range p.keys {
		if kk == k {
			return p.vals[i], true
		}
	}
	return nil, false
}

// Len is the number of props.
func (p *InertiaProps) Len() int { return len(p.keys) }

func (p *InertiaProps) clone() *InertiaProps {
	return &InertiaProps{keys: append([]string(nil), p.keys...), vals: append([]any(nil), p.vals...)}
}

// InertiaProp is a prop with protocol behaviour.
type InertiaProp struct {
	v                         any // value or func() any
	obj                       *InertiaProps
	lazy                      bool // plain closure
	ignoreFirst, always, once bool
	fresh, deferred           bool
	group, onceKey            string
	expires                   int64
	merge, deep, prependRoot  bool
	appendPaths, prependPaths []string
	matchOn                   []string
	rescue                    func() (any, error)
	scroll                    func(any) InertiaScrollMeta
	wrapper                   string
	listens                   []inertiaListen
	throttle                  int
}

// InertiaScrollMeta says where a scroll prop is in its pages. Pages are
// numbers, cursor strings or nil.
type InertiaScrollMeta struct {
	PageName                string
	Previous, Next, Current any
}

// InertiaChannel is a broadcast channel for a live prop, without the Pusher prefix.
type InertiaChannel struct{ name, kind string }

// InertiaPublicChannel and its siblings name a live prop's channel.
func InertiaPublicChannel(name string) InertiaChannel  { return InertiaChannel{name, "public"} }
func InertiaPrivateChannel(name string) InertiaChannel { return InertiaChannel{name, "private"} }
func InertiaPresenceChannel(name string) InertiaChannel {
	return InertiaChannel{name, "presence"}
}
func InertiaEncryptedPrivateChannel(name string) InertiaChannel {
	return InertiaChannel{name, "encrypted-private"}
}

type inertiaListen struct {
	channel InertiaChannel
	events  []string
}

// InertiaDeferRescue is a deferred prop with rescue: true: an error is logged
// and the prop is listed in rescuedProps.
func InertiaDeferRescue(fn func() (any, error), group string) *InertiaProp {
	p := InertiaDefer(func() any { v, _ := fn(); return v }, group) // v is used when a closure returns this prop
	p.rescue = fn
	return p
}

// InertiaScroll is a paginated prop the <InfiniteScroll> component merges at
// "data" (see Wrapper).
func InertiaScroll(fn func() any, meta func(value any) InertiaScrollMeta) *InertiaProp {
	return &InertiaProp{v: fn, merge: true, scroll: meta, wrapper: "data"}
}

// Wrapper sets the key of the list inside a scroll prop.
func (p *InertiaProp) Wrapper(key string) *InertiaProp { p.wrapper = key; return p }

// Deferred keeps a scroll prop out of the first load.
func (p *InertiaProp) Deferred(group string) *InertiaProp {
	if group == "" {
		group = "default"
	}
	p.ignoreFirst, p.deferred, p.group = true, true, group
	return p
}

// Live makes the client reload the prop when one of events arrives on channel.
// Call it again for more channels. Panics on a merge or scroll prop, or without
// events (PHP throws).
func (p *InertiaProp) Live(channel InertiaChannel, events ...string) *InertiaProp {
	if p.merge {
		panic("laneshift: live updates are not supported on merge props")
	}
	if len(events) == 0 {
		panic("laneshift: a live prop needs at least one event")
	}
	p.listens = append(p.listens, inertiaListen{channel, events})
	return p
}

// Throttle is the milliseconds between two live reloads of this prop.
func (p *InertiaProp) Throttle(ms int) *InertiaProp { p.throttle = ms; return p }

func (p *InertiaProp) mergeable() *InertiaProp {
	if len(p.listens) > 0 {
		panic("laneshift: live updates are not supported on merge props")
	}
	p.merge = true
	return p
}

// InertiaValue is a plain value.
func InertiaValue(v any) *InertiaProp { return &InertiaProp{v: v} }

// InertiaLazy is evaluated only when the prop is included.
func InertiaLazy(fn func() any) *InertiaProp { return &InertiaProp{v: fn, lazy: true} }

// InertiaOptional is never sent on first load, only when requested by a partial reload.
func InertiaOptional(fn func() any) *InertiaProp { return &InertiaProp{v: fn, ignoreFirst: true} }

// InertiaDefer is fetched by the client after first load; group "" is "default".
func InertiaDefer(fn func() any, group string) *InertiaProp {
	if group == "" {
		group = "default"
	}
	return &InertiaProp{v: fn, ignoreFirst: true, deferred: true, group: group}
}

// InertiaAlways survives partial filtering.
func InertiaAlways(v any) *InertiaProp { return &InertiaProp{v: v, always: true} }

// InertiaOnce is skipped when the client already holds it (X-Inertia-Except-Once-Props).
func InertiaOnce(fn func() any) *InertiaProp { return &InertiaProp{v: fn, once: true} }

// InertiaMerge marks a value to be merged client-side.
func InertiaMerge(v any) *InertiaProp { return &InertiaProp{v: v, merge: true} }

// InertiaObject nests props so partial reloads can address a.b paths.
func InertiaObject(p *InertiaProps) *InertiaProp { return &InertiaProp{obj: p} }

// As names a once prop.
func (p *InertiaProp) As(key string) *InertiaProp { p.onceKey = key; return p }

// Once marks any prop as once.
func (p *InertiaProp) Once() *InertiaProp { p.once = true; return p }

// Fresh forces a once prop to be sent again.
func (p *InertiaProp) Fresh() *InertiaProp { p.fresh = true; return p }

// Until sets the once expiry (reported in ms since epoch).
func (p *InertiaProp) Until(d time.Duration) *InertiaProp {
	p.expires = time.Now().Add(d).UnixMilli()
	return p
}

// Merge appends to the client's data.
func (p *InertiaProp) Merge() *InertiaProp { return p.mergeable() }

// DeepMerge merges recursively.
func (p *InertiaProp) DeepMerge() *InertiaProp { p.deep = true; return p.mergeable() }

// Prepend prepends at the root (no args) or at the given paths.
func (p *InertiaProp) Prepend(paths ...string) *InertiaProp {
	if len(paths) == 0 {
		p.prependRoot = true
	}
	p.prependPaths = append(p.prependPaths, paths...)
	return p
}

// Append appends at path ("" = root) and optionally matches items on a key.
func (p *InertiaProp) Append(path string, matchOn ...string) *InertiaProp {
	if path == "" {
		p.prependRoot = false
		return p
	}
	p.appendPaths = append(p.appendPaths, path)
	if len(matchOn) > 0 && matchOn[0] != "" {
		p.matchOn = append(p.matchOn, path+"."+matchOn[0])
	}
	return p
}

// MatchOn sets (replacing) the merge match keys.
func (p *InertiaProp) MatchOn(keys ...string) *InertiaProp { p.matchOn = keys; return p }

// ---- resolver ----

type omap struct {
	keys []string
	m    map[string]any
}

func newOmap() *omap { return &omap{m: map[string]any{}} }
func (o *omap) set(k string, v any) {
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}

type resolver struct {
	req                         *InertiaRequest
	partial, inertia            bool
	only, except, reset, loaded []string
	deferred, once              *omap
	mergeP, prependP, deepP     []string
	matchP, sharedKeys          []string
	rescued                     []string
	scroll, live                *omap
}

func headerList(req *InertiaRequest, name string) []string {
	var out []string
	for _, s := range strings.Split(req.Header(name), ",") {
		if s != "" && s != "0" {
			out = append(out, s)
		}
	}
	return out
}

func isArrayVal(v any) bool {
	switch x := v.(type) {
	case *InertiaProps, map[string]any, []any:
		return true
	case *InertiaProp:
		return x.obj != nil
	}
	return false
}

type ent struct {
	k string
	v any
}

func entriesOf(v any) (es []ent, list bool) {
	switch x := v.(type) {
	case *InertiaProp:
		return entriesOf(x.obj)
	case *InertiaProps:
		for i, k := range x.keys {
			es = append(es, ent{k, x.vals[i]})
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			es = append(es, ent{k, x[k]})
		}
	case []any:
		for i, e := range x {
			es = append(es, ent{strconv.Itoa(i), e})
		}
		return es, true
	}
	return es, false
}

func hasPrefixPath(path, parent string) bool {
	return path == parent || strings.HasPrefix(path, parent+".")
}

func anyMatch(list []string, path string) bool {
	for _, p := range list {
		if hasPrefixPath(path, p) {
			return true
		}
	}
	return false
}

func (r *resolver) leadsToOnly(path string) bool {
	for _, p := range r.only {
		if strings.HasPrefix(p, path+".") {
			return true
		}
	}
	return false
}

func (r *resolver) pathMatches(path string) bool {
	if r.only != nil && !anyMatch(r.only, path) && !r.leadsToOnly(path) {
		return false
	}
	return !(r.except != nil && anyMatch(r.except, path))
}

func (r *resolver) inPartialMeta(path string) bool {
	if r.only != nil && !anyMatch(r.only, path) {
		return false
	}
	return !(r.except != nil && anyMatch(r.except, path))
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (r *resolver) collectMerge(path string, p *InertiaProp) {
	if contains(r.reset, path) || (r.partial && !r.inPartialMeta(path)) {
		return
	}
	root := len(p.appendPaths) == 0 && len(p.prependPaths) == 0
	switch {
	case p.deep:
		r.deepP = append(r.deepP, path)
	case !p.prependRoot && root:
		r.mergeP = append(r.mergeP, path)
	case p.prependRoot && root:
		r.prependP = append(r.prependP, path)
	default:
		for _, a := range p.appendPaths {
			r.mergeP = append(r.mergeP, path+"."+a)
		}
		for _, a := range p.prependPaths {
			r.prependP = append(r.prependP, path+"."+a)
		}
	}
	for _, m := range p.matchOn {
		r.matchP = append(r.matchP, path+"."+m)
	}
}

func (r *resolver) collectOnce(path string, p *InertiaProp) {
	if !p.once || (r.partial && !r.inPartialMeta(path)) {
		return
	}
	key := p.onceKey
	if key == "" {
		key = path
	}
	var exp any
	if p.expires != 0 {
		exp = p.expires
	}
	o := newOmap()
	o.set("prop", path)
	o.set("expiresAt", exp)
	r.once.set(key, o)
}

func (r *resolver) alreadyLoaded(p *InertiaProp, path string) bool {
	key := p.onceKey
	if key == "" {
		key = path
	}
	return p.once && !p.fresh && contains(r.loaded, key)
}

func (r *resolver) collectLive(path string, p *InertiaProp, parentResolved bool) {
	if len(p.listens) == 0 || (r.partial && !p.always && !parentResolved && !r.inPartialMeta(path)) {
		return
	}
	var channels []InertiaChannel
	events := map[InertiaChannel][]any{}
	seen := map[InertiaChannel][]string{}
	for _, l := range p.listens {
		if _, ok := events[l.channel]; !ok {
			channels = append(channels, l.channel)
			events[l.channel] = []any{}
		}
		for _, e := range l.events {
			if !contains(seen[l.channel], e) {
				seen[l.channel] = append(seen[l.channel], e)
				events[l.channel] = append(events[l.channel], e)
			}
		}
	}
	listeners := []any{}
	for _, c := range channels {
		ch := newOmap()
		ch.set("name", c.name)
		ch.set("type", c.kind)
		l := newOmap()
		l.set("channel", ch)
		l.set("events", events[c])
		listeners = append(listeners, l)
	}
	o := newOmap()
	o.set("listeners", listeners)
	if p.throttle != 0 {
		o.set("throttle", p.throttle)
	}
	r.live.set(path, o)
}

// collectScroll is ScrollProp::configureMergeIntent plus the page metadata.
func (r *resolver) collectScroll(path string, p *InertiaProp, value any) {
	c := *p
	c.appendPaths, c.prependPaths = append([]string(nil), p.appendPaths...), append([]string(nil), p.prependPaths...)
	if r.req.Header("X-Inertia-Infinite-Scroll-Merge-Intent") == "prepend" {
		c.prependPaths = append(c.prependPaths, p.wrapper)
	} else {
		c.appendPaths = append(c.appendPaths, p.wrapper)
	}
	r.collectMerge(path, &c)
	m := p.scroll(value)
	o := newOmap()
	o.set("pageName", m.PageName)
	o.set("previousPage", m.Previous)
	o.set("nextPage", m.Next)
	o.set("currentPage", m.Current)
	o.set("reset", contains(r.reset, path))
	r.scroll.set(path, o)
}

func (r *resolver) excludeInitial(prop any, path string) bool {
	p, ok := prop.(*InertiaProp)
	if !ok {
		return false
	}
	// excluding a prop from the first load never removes its live listeners
	r.collectLive(path, p, false)
	if p.ignoreFirst {
		if p.deferred && !r.alreadyLoaded(p, path) {
			l, _ := r.deferred.m[p.group].([]any)
			if _, seen := r.deferred.m[p.group]; !seen {
				r.deferred.set(p.group, nil)
			}
			r.deferred.m[p.group] = append(l, path)
		}
		if p.merge {
			r.collectMerge(path, p)
		}
		r.collectOnce(path, p)
		return true
	}
	if r.inertia && r.alreadyLoaded(p, path) {
		r.collectOnce(path, p)
		return true
	}
	return false
}

func (r *resolver) value(prop any) any {
	switch x := prop.(type) {
	case *InertiaProp:
		if x.obj != nil {
			return x.obj
		}
		return r.value(x.v)
	case func() any:
		return x()
	}
	return prop
}

func (r *resolver) props(es []ent, list bool, prefix string, parentResolved bool) any {
	out := newOmap()
	var outList []any
	for _, e := range es {
		path := e.k
		if prefix != "" {
			path = prefix + "." + e.k
		}
		prop := e.v
		pp, _ := prop.(*InertiaProp)
		always := pp != nil && pp.always
		if r.partial && !always && !parentResolved && !r.pathMatches(path) {
			continue
		}
		if !r.partial && r.excludeInitial(prop, path) {
			continue
		}
		var value any
		if pp != nil && pp.rescue != nil {
			v, err := pp.rescue()
			if err != nil {
				log.Printf("laneshift inertia: rescued prop %s: %v", path, err)
				r.rescued = append(r.rescued, path)
				continue
			}
			value = v
		} else {
			value = r.value(prop)
		}
		if vp, ok := value.(*InertiaProp); ok && vp != pp {
			prop = vp
			if !r.partial && r.excludeInitial(prop, path) {
				continue
			}
			value = r.value(prop)
		}
		if p, ok := prop.(*InertiaProp); ok {
			switch {
			case p.scroll != nil:
				r.collectScroll(path, p, value)
			case p.merge:
				r.collectMerge(path, p)
			}
			r.collectOnce(path, p)
			r.collectLive(path, p, parentResolved)
		}
		if isArrayVal(value) {
			ces, cl := entriesOf(value)
			value = r.props(ces, cl, path, parentResolved || !isArrayVal(prop))
		}
		if list {
			outList = append(outList, value)
		} else {
			out.set(e.k, value)
		}
	}
	if list {
		if outList == nil {
			outList = []any{}
		}
		return outList
	}
	return out
}

func asObj(v any) *InertiaProps {
	switch x := v.(type) {
	case *InertiaProps:
		return x
	case *InertiaProp:
		return x.obj
	case map[string]any:
		es, _ := entriesOf(x)
		p := NewInertiaProps()
		for _, e := range es {
			p.Set(e.k, e.v)
		}
		return p
	}
	return nil
}

func inertiaSetPath(p *InertiaProps, segs []string, v any) {
	if len(segs) == 1 {
		p.Set(segs[0], v)
		return
	}
	child := NewInertiaProps()
	if cur, ok := p.Get(segs[0]); ok {
		if o := asObj(cur); o != nil {
			child = o.clone()
		}
	}
	inertiaSetPath(child, segs[1:], v)
	p.Set(segs[0], child)
}

// unpackDots turns "a.b" keys into nested objects (closures are called here, as in PHP).
func unpackDots(p *InertiaProps) *InertiaProps {
	out := NewInertiaProps()
	for i, k := range p.keys {
		v := p.vals[i]
		if !strings.Contains(k, ".") {
			out.Set(k, v)
			continue
		}
		switch x := v.(type) {
		case func() any:
			v = x()
		case *InertiaProp:
			if x.lazy && !x.always && !x.once && !x.merge && len(x.listens) == 0 {
				v = x.v.(func() any)()
			}
		}
		inertiaSetPath(out, strings.Split(k, "."), v)
	}
	return out
}

// ---- rendering ----

func (i *Inertia) validationErrors(req *InertiaRequest) any {
	bags := req.state().Errors
	if len(bags) == 0 {
		return newOmap()
	}
	conv := func(b map[string][]string) *omap {
		fields := make([]string, 0, len(b))
		for f := range b {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		o := newOmap()
		for _, f := range fields {
			switch {
			case i.Config.WithAllErrors:
				l := make([]any, len(b[f]))
				for j, m := range b[f] {
					l[j] = m
				}
				o.set(f, l)
			case len(b[f]) > 0:
				o.set(f, b[f][0])
			}
		}
		return o
	}
	if def, ok := bags["default"]; ok {
		if name := req.Header("X-Inertia-Error-Bag"); name != "" {
			o := newOmap()
			o.set(name, conv(def))
			return o
		}
		return conv(def)
	}
	names := make([]string, 0, len(bags))
	for n := range bags {
		names = append(names, n)
	}
	sort.Strings(names)
	o := newOmap()
	for _, n := range names {
		o.set(n, conv(bags[n]))
	}
	return o
}

func (i *Inertia) root(pageJSON string, pg *InertiaPage) string {
	if i.Config.RootView != nil {
		return i.Config.RootView(pageJSON, pg)
	}
	return "<!DOCTYPE html>\n<html lang=\"en\">\n<head><meta charset=\"utf-8\"><title>Inertia</title>" + pg.Head + "</head>\n<body>\n" + pg.Body + "</body>\n</html>\n"
}

// ssr is HttpGateway::dispatch: the page goes to the Node SSR server (or the
// Vite dev server while public/hot exists). Any failure means client rendering.
func (i *Inertia) ssr(req *InertiaRequest, page any) (head, body string, ok bool) {
	if i.Config.SSRURL == "" || req.DisableSSR {
		return "", "", false
	}
	url := strings.TrimRight(i.Config.SSRURL, "/") + "/render"
	if hot, err := os.ReadFile(filepath.Join(i.Config.PublicDir, "hot")); err == nil {
		url = strings.TrimRight(strings.TrimSpace(string(hot)), "/") + "/__inertia_ssr"
	}
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, i.Config.SSRTimeout)
	defer cancel()
	fail := func(why any) (string, string, bool) {
		log.Printf("laneshift inertia: SSR failed: %v", why)
		return "", "", false
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(EncodePHPJSON(page, false)))
	if err != nil {
		return fail(err)
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	res, err := http.DefaultClient.Do(hr)
	if err != nil {
		return fail(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode >= 400 {
		// the body can echo the page props (user data), so it is not logged
		return fail(fmt.Sprintf("HTTP %d %v", res.StatusCode, err))
	}
	var keys map[string]json.RawMessage
	var data struct {
		Head []string
		Body string
	}
	if json.Unmarshal(raw, &keys) != nil || len(keys) == 0 || json.Unmarshal(raw, &data) != nil {
		return "", "", false
	}
	return strings.Join(data.Head, "\n"), data.Body, true
}

// bigInts is PreservesBigIntegers: integers outside ±(2^53-1) become {"$bigint": "..."}.
func bigInts(v any) any {
	switch x := v.(type) {
	case nil, bool, string, float32, float64:
		return x
	case *omap:
		n := newOmap()
		for _, k := range x.keys {
			n.set(k, bigInts(x.m[k]))
		}
		return n
	case map[string]any:
		n := make(map[string]any, len(x))
		for k, e := range x {
			n[k] = bigInts(e)
		}
		return n
	case []any:
		n := make([]any, len(x))
		for i, e := range x {
			n[i] = bigInts(e)
		}
		return n
	case json.Number:
		const max = 1<<53 - 1
		s := x.String()
		if strings.ContainsAny(s, ".eE") {
			return x
		}
		if n, err := x.Int64(); err == nil && n >= -max && n <= max {
			return x
		}
		return map[string]any{"$bigint": s}
	}
	// ints, structs, typed maps and slices: take them apart the way the encoder would
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var g any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&g) != nil {
		return v
	}
	return bigInts(g)
}

// normalizeQuery is Symfony's normalizeQueryString: decoded, sorted by key, re-encoded (RFC 3986).
// ponytail: `a[]` lists and `a[k]` keep their order under `a`; deeper PHP array merging is not reproduced.
func normalizeQuery(qs string) string {
	dec := func(s string) string {
		if d, err := neturl.QueryUnescape(s); err == nil {
			return d
		}
		return s
	}
	var keys []string
	vals := map[string]string{}
	for _, part := range strings.Split(qs, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		k, v = strings.TrimLeft(dec(k), " "), dec(v)
		if base, list := strings.CutSuffix(k, "[]"); list {
			n := 0
			for _, x := range keys {
				if strings.HasPrefix(x, base+"[") {
					n++
				}
			}
			k = base + "[" + strconv.Itoa(n) + "]"
		}
		if _, ok := vals[k]; !ok {
			keys = append(keys, k)
		}
		vals[k] = v
	}
	sort.SliceStable(keys, func(a, b int) bool {
		x, _, _ := strings.Cut(keys[a], "[")
		y, _, _ := strings.Cut(keys[b], "[")
		return x < y
	})
	enc := func(s string) string { return strings.ReplaceAll(neturl.QueryEscape(s), "+", "%20") }
	for i, k := range keys {
		keys[i] = enc(k) + "=" + enc(vals[k])
	}
	return strings.Join(keys, "&")
}

// fullPath is Request::fullUrl() without the origin: no trailing slash, normalized query.
func fullPath(url string) string {
	path, qs, _ := strings.Cut(url, "?")
	if path = strings.Trim(path, "/"); path != "" {
		path = "/" + path
	}
	switch q := normalizeQuery(qs); {
	case q == "":
		return path
	case path == "":
		return "/?" + q
	default:
		return path + "?" + q
	}
}

// pageURL is Response::getUrl: fullPath, keeping the request's trailing slash.
func pageURL(url string) string {
	out := fullPath(url)
	if !strings.HasPrefix(out, "/") {
		out = "/" + out
	}
	if raw, _, _ := strings.Cut(url, "?"); strings.HasSuffix(raw, "/") {
		path, qs, has := strings.Cut(out, "?")
		if !strings.HasSuffix(path, "/") {
			path += "/"
		}
		if out = path; has {
			out += "?" + qs
		}
	}
	return out
}

// Tag is the @inertia directive output for a RootView: the page JSON (as handed to RootView) in a script element
// (v3) or a data-page attribute (PageAttribute), followed by the root div in script mode.
func (i *Inertia) Tag(pageJSON string) string {
	id := i.Config.RootID
	if i.Config.PageMode == PageAttribute {
		return `<div id="` + id + `" data-page="` + pageJSON + `"></div>`
	}
	return `<script data-page="` + id + `" type="application/json">` + pageJSON + `</script><div id="` + id + `"></div>`
}

// Render builds the page response (JSON for X-Inertia requests, else the HTML shell).
func (i *Inertia) Render(req *InertiaRequest, component string, props *InertiaProps) *InertiaResponse {
	st := req.state()
	if props == nil {
		props = NewInertiaProps()
	}
	shared := NewInertiaProps().Set("errors", InertiaAlways(i.validationErrors(req)))
	if i.Config.Share != nil {
		if s := i.Config.Share(req, req.Auth); s != nil {
			for j, k := range s.keys {
				shared.Set(k, s.vals[j])
			}
		}
	}
	r := &resolver{req: req, inertia: req.IsInertia(), deferred: newOmap(), once: newOmap(), scroll: newOmap(), live: newOmap(),
		partial: req.Header("X-Inertia-Partial-Component") == component,
		only:    headerList(req, "X-Inertia-Partial-Data"), except: headerList(req, "X-Inertia-Partial-Except"),
		reset: headerList(req, "X-Inertia-Reset"), loaded: headerList(req, "X-Inertia-Except-Once-Props")}
	if !i.Config.HideSharedPropKeys {
		for _, k := range shared.keys {
			if j := strings.IndexByte(k, '.'); j >= 0 {
				k = k[:j]
			}
			if !contains(r.sharedKeys, k) {
				r.sharedKeys = append(r.sharedKeys, k)
			}
		}
	}
	all := shared.clone()
	for j, k := range props.keys {
		all.Set(k, props.vals[j])
	}
	es, _ := entriesOf(unpackDots(all))
	resolved := r.props(es, false, "", false)

	big := i.Config.PreserveBigIntegers
	if req.PreserveBigIntegers != nil {
		big = *req.PreserveBigIntegers
	}
	if big {
		resolved = bigInts(resolved)
	}
	url := pageURL(req.URL)
	ver := i.Version(req)
	page := newOmap()
	page.set("component", component)
	page.set("props", resolved)
	page.set("url", url)
	page.set("version", ver)
	meta := func(k string, v []string) {
		if len(v) > 0 {
			l := make([]any, len(v))
			for j, s := range v {
				l[j] = s
			}
			page.set(k, l)
		}
	}
	meta("sharedProps", r.sharedKeys)
	meta("mergeProps", r.mergeP)
	meta("prependProps", r.prependP)
	meta("deepMergeProps", r.deepP)
	meta("matchPropsOn", r.matchP)
	if len(r.deferred.keys) > 0 {
		page.set("deferredProps", r.deferred)
	}
	meta("rescuedProps", r.rescued)
	if len(r.scroll.keys) > 0 {
		page.set("scrollProps", r.scroll)
	}
	if len(r.once.keys) > 0 {
		page.set("onceProps", r.once)
	}
	if len(r.live.keys) > 0 {
		page.set("liveProps", r.live)
	}
	if big {
		page.set("preserveBigIntegers", true)
	}
	if st.ClearHistory {
		page.set("clearHistory", true)
		req.forget = append(req.forget, "inertia.clear_history")
	}
	if i.Config.EncryptHistory {
		page.set("encryptHistory", true)
	}
	if len(st.Flash) > 0 {
		var flash any = st.Flash
		if big {
			flash = bigInts(flash)
		}
		page.set("flash", flash)
		req.forget = append(req.forget, "inertia.flash_data")
	}
	if st.PreserveFragment {
		page.set("preserveFragment", true)
		req.forget = append(req.forget, "inertia.preserve_fragment")
	}

	var resp *InertiaResponse
	if req.IsInertia() {
		resp = newResp(200, "application/json", EncodePHPJSON(page, false))
		resp.Headers.Set("X-Inertia", "true")
	} else {
		js := EncodePHPJSON(page, true)
		if i.Config.PageMode == PageAttribute {
			js = htmlAttr(EncodePHPJSON(page, false))
		}
		pg := &InertiaPage{Component: component, URL: url, Version: ver, Body: i.Tag(js)}
		if head, body, ok := i.ssr(req, page); ok {
			pg.Head, pg.Body = head, body
		}
		resp = newResp(200, htmlCT, i.root(js, pg))
	}
	addVary(resp.Headers)
	resp.Forget = req.forget
	resp.Component = component
	return resp
}

func htmlAttr(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;").Replace(s)
}

func redirectBody(u string) string {
	e := htmlAttr(u)
	return "<!DOCTYPE html>\n<html>\n    <head>\n        <meta charset=\"UTF-8\" />\n        <meta http-equiv=\"refresh\" content=\"0;url='" + e +
		"'\" />\n\n        <title>Redirecting to " + e + "</title>\n    </head>\n    <body>\n        Redirecting to <a href=\"" + e + "\">" + e + "</a>.\n    </body>\n</html>"
}

// Redirect is a 302 to `to` (Finish upgrades it to 303 for PUT/PATCH/DELETE).
func (i *Inertia) Redirect(req *InertiaRequest, to string) *InertiaResponse {
	return redirectTo(req.abs(to), 302)
}

func redirectTo(u string, status int) *InertiaResponse {
	r := newResp(status, htmlCT, redirectBody(u))
	r.Headers.Set("Location", u)
	return r
}

// Location forces a full page visit: 409 + X-Inertia-Location for Inertia requests, else 302.
func (i *Inertia) Location(url string, req *InertiaRequest) *InertiaResponse {
	url = req.abs(url)
	if req.IsInertia() {
		r := newResp(409, htmlCT, "")
		r.Headers.Set("X-Inertia-Location", url)
		return r
	}
	return redirectTo(url, 302)
}

func isRedirectStatus(s int) bool {
	return s == 201 || s == 301 || s == 302 || s == 303 || s == 307 || s == 308
}

// Finish is the middleware tail (Middleware::handle after the controller ran).
func (i *Inertia) Finish(req *InertiaRequest, resp *InertiaResponse) *InertiaResponse {
	addVary(resp.Headers)
	isRedirect := isRedirectStatus(resp.Status)
	reflash := isRedirect || (resp.Status == 409 && resp.Headers.Get("X-Inertia-Location") != "")
	out := resp
	previous := ""
	if req.IsInertia() {
		// Middleware::shouldStoreCurrentUrl, asked of the controller's response
		partial := req.Header("X-Inertia-Partial-Component")
		if i.Config.StorePreviousURL && req.Method == "GET" && req.Header("X-Requested-With") == "XMLHttpRequest" &&
			!req.prefetch() && req.Header("Precognition") != "true" && (partial == "" || partial != resp.Component) {
			previous = req.Origin + fullPath(req.URL)
		}
		if req.Method == "GET" {
			if v := i.Version(req); req.Header("X-Inertia-Version") != v {
				out = newResp(409, htmlCT, "")
				out.Headers.Set("X-Inertia-Location", req.abs(req.URL))
				out.Headers.Set("X-Inertia-Version", v)
				reflash = true
			}
		}
		if out.Status == 200 && out.Body == "" {
			back := req.Header("Referer")
			if back == "" {
				back = req.Origin + "/"
			}
			out = redirectTo(back, 302)
			reflash = true
		}
		if out.Status == 302 {
			switch req.Method {
			case "PUT", "PATCH", "DELETE", "QUERY":
				out.Status = 303
			}
		}
		if loc := out.Headers.Get("Location"); isRedirect && strings.Contains(loc, "#") && !req.prefetch() {
			out = newResp(409, htmlCT, "")
			out.Headers.Set("X-Inertia-Redirect", loc)
		}
	}
	out.Reflash = reflash
	out.Forget = req.forget
	if previous != "" {
		out.PreviousURL, out.PreviousRoute = previous, req.RouteName
	}
	return out
}

// Request wraps r and loads the flashed session state (Config.Sessions, when set).
func (i *Inertia) Request(r *http.Request) (*InertiaRequest, error) {
	req := NewInertiaRequest(r, "")
	if m := i.Config.Sessions; m != nil {
		st, err := ReadSessionState(r.Context(), m, r)
		if err != nil {
			return req, err
		}
		req.Session = st
	}
	return req, nil
}

// Send finishes, commits session changes and writes the response.
func (i *Inertia) Send(w http.ResponseWriter, req *InertiaRequest, resp *InertiaResponse) {
	resp = i.Finish(req, resp)
	if m := i.Config.Sessions; m != nil && req.Session != nil {
		_ = req.Session.Commit(req.Ctx, m, resp) // best effort: a failed flash must not break the response
	}
	resp.Write(w)
}

// ---- PHP-style JSON ----

// EncodePHPJSON encodes like PHP json_encode: "/" -> "\/", non-ASCII -> \uXXXX,
// and with hexTag also < and > as \u003C and \u003E. *omap keeps insertion order,
// Go maps are sorted.
func EncodePHPJSON(v any, hexTag bool) string {
	var b strings.Builder
	inertiaJSON(&b, v, hexTag)
	return b.String()
}

func inertiaJSONString(b *strings.Builder, s string, hexTag bool) {
	b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '/':
			b.WriteString(`\/`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case hexTag && c == '<':
			b.WriteString(`\u003C`)
		case hexTag && c == '>':
			b.WriteString(`\u003E`)
		case c < 0x20:
			fmt.Fprintf(b, `\u%04x`, c)
		case c < 0x80:
			b.WriteRune(c)
		case c >= 0x10000:
			c -= 0x10000
			fmt.Fprintf(b, `\u%04x\u%04x`, 0xd800+(c>>10), 0xdc00+(c&0x3ff))
		default:
			fmt.Fprintf(b, `\u%04x`, c)
		}
	}
	b.WriteByte('"')
}

func inertiaPhpFloat(f float64) string {
	e := strconv.FormatFloat(f, 'e', -1, 64) // d.ddde+XX
	mant, exp, _ := strings.Cut(e, "e")
	x, _ := strconv.Atoi(exp)
	if x < -4 || x >= 15 {
		if !strings.Contains(mant, ".") {
			mant += ".0"
		}
		sign := "+"
		if x < 0 {
			sign, x = "-", -x
		}
		return mant + "e" + sign + strconv.Itoa(x)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func inertiaJSON(b *strings.Builder, v any, hexTag bool) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		inertiaJSONString(b, x, hexTag)
	case json.Number:
		b.WriteString(x.String())
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		fmt.Fprint(b, x)
	case float32:
		inertiaJSON(b, float64(x), hexTag)
	case float64:
		b.WriteString(inertiaPhpFloat(x))
	case json.RawMessage:
		// A raw fragment is written as-is, so it must be valid JSON and, inside the HTML shell, free of < and >
		// (only legal inside strings, where \u003C is equivalent): otherwise "</script>" would end the page script.
		if !json.Valid(x) {
			b.WriteString("null")
			break
		}
		if hexTag {
			x = bytes.ReplaceAll(bytes.ReplaceAll(x, []byte("<"), []byte(`\u003C`)), []byte(">"), []byte(`\u003E`))
		}
		b.Write(x)
	case *omap:
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			inertiaJSONString(b, k, hexTag)
			b.WriteByte(':')
			inertiaJSON(b, x.m[k], hexTag)
		}
		b.WriteByte('}')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		o := &omap{keys: keys, m: x}
		inertiaJSON(b, o, hexTag)
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			inertiaJSON(b, e, hexTag)
		}
		b.WriteByte(']')
	case []string:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		inertiaJSON(b, l, hexTag)
	default:
		// structs, typed maps/slices: round-trip through encoding/json (sorted keys).
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
			b.WriteString("null")
			return
		}
		raw, err := json.Marshal(v)
		if err != nil {
			b.WriteString("null")
			return
		}
		var g any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&g) != nil {
			b.WriteString("null")
			return
		}
		inertiaJSON(b, g, hexTag)
	}
}
