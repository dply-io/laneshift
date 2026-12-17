package main

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strings"
)

// Pins (ARCHITECTURE.md §30): paths that are always served by PHP. They win over the
// route map, canary, shadowing and the fallback lane, because Livewire components are
// PHP objects a lane cannot run.

type Pin struct {
	Pattern string
	re      *regexp.Regexp
	lit     string          // the glob's literal start, checked before the regexp
	Methods map[string]bool // empty = any
	Reason  string
}

// matches is re.MatchString, skipping the regexp when the path cannot start the way the glob does.
func (p *Pin) matches(path string) bool {
	return len(path) >= len(p.lit) && strings.EqualFold(path[:len(p.lit)], p.lit) && p.re.MatchString(path)
}

// literalPrefix is the part of a glob before its first `*`, cut at the first byte whose case folding a byte-wise
// compare could get wrong (non-ASCII, and k and s, which (?i) also matches as U+212A and U+017F).
func literalPrefix(glob string) string {
	for i := 0; i < len(glob); i++ {
		if c := glob[i]; c == '*' || c >= 0x80 || strings.IndexByte("kKsS", c) >= 0 {
			return glob[:i]
		}
	}
	return glob
}

// authPattern: login, logout, registration and password routes of Laravel apps. No lane may log anyone
// in or out (docs/plans/login-writes.md), so these are pinned whatever the export says. Matched case-insensitively, with any
// suffix (`/login/`, `/session.json`). Over-matching only sends a request to PHP. src/AuthPins.php has the same pattern.
// ponytail: conventional names only; an app's own auth path comes from the export's `pins`.
const authPattern = `(?is)^(?:/index\.php)?(?:/(?:auth|settings|(?:users?|admins?|accounts?)(?:/(?:confirmation|unlock|cancel))?))?` +
	`/(?:log[-_]?in|log[-_]?out|sign[-_]?(?:in|out|up)|register|registration|session|passwords?|(?:forgot|reset|confirm)-password|` +
	`confirmed-password-status|two-factor[a-z-]*|other-browser-sessions|verify-email|email/verification-notification)(?:[/.; ].*)?$|` +
	`^(?:/(?:users?|admins?|accounts?))?/auth/[^/]+/(?:callback|redirect)(?:[/.;].*)?$|` + // social login: these log someone in
	`^/(?:users?|admins?|accounts?)/(?:confirmation|unlock|cancel)(?:[/.;].*)?$`

// builtinPins are always active, merged with the exported `pins`.
var builtinPins = []string{
	"/livewire*/update", "/livewire*/upload-file", "/livewire*/preview-file/*",
	"/livewire*/livewire.js", "/livewire*/livewire.min.js", "/livewire*/livewire.min.js.map", "/livewire*/livewire.csp.min.js",
	"/livewire*/livewire.csp.min.js.map", "/livewire*/js/*", "/livewire*/css/*", // Livewire 4 component assets
}

func builtinPinList() []Pin {
	out := []Pin{{Pattern: "auth", re: regexp.MustCompile(authPattern), Reason: "auth"}}
	for _, g := range builtinPins {
		out = append(out, Pin{Pattern: g, re: pinRegexp(g), lit: literalPrefix(g), Reason: "livewire"})
	}
	return out
}

// pinRegexp ignores case: PHP's router may, and over-matching is the safe direction.
func pinRegexp(glob string) *regexp.Regexp {
	return regexp.MustCompile("(?i)" + globToRegexp(glob).String())
}

// parsePins reads the optional top-level "pins" array on top of the built-ins. A list or entry it cannot use rejects the
// config (startup fails, a reload keeps the previous one): dropping it would quietly unpin a path such as a custom login.
func parsePins(data []byte) ([]Pin, error) {
	pins := builtinPinList()
	var raw struct {
		Pins []struct {
			Path    string   `json:"path"`
			Methods []string `json:"methods"`
			Reason  string   `json:"reason"`
		} `json:"pins"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("pins: must be a list of {path, methods?, reason?}")
	}
	for _, p := range raw.Pins {
		if !strings.HasPrefix(p.Path, "/") {
			return nil, errors.New("pins: every path must start with /")
		}
		pin := Pin{Pattern: p.Path, re: pinRegexp(p.Path), lit: literalPrefix(p.Path), Methods: map[string]bool{}, Reason: p.Reason}
		if pin.Reason == "" {
			pin.Reason = "livewire"
		}
		for _, m := range p.Methods {
			pin.Methods[strings.ToUpper(m)] = true
		}
		pins = append(pins, pin)
	}
	return pins, nil
}

var frontController = regexp.MustCompile(`(?i)^/index\.php(/|$)`)

// stripFrontController is frontController.ReplaceAllString(p, "/") without running the regexp on every request.
func stripFrontController(p string) string {
	if len(p) < len("/index.php") || !strings.EqualFold(p[:len("/index.php")], "/index.php") {
		return p
	}
	return frontController.ReplaceAllString(p, "/")
}

// cleanRooted is path.Clean("/"+p); a path that already starts with `/` is cleaned as is, which does not allocate.
func cleanRooted(p string) string {
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	return path.Clean("/" + p)
}

// match is Match, plus the rate limit of the route PHP would resolve a dirty path to (`//export/x`,
// `/index.php/export/x`): spelling the path differently must not drop or loosen a limit. Limits that count in the
// same bucket merge into the stricter one; differently named ones are both enforced (Limit and Also). Sets them even
// when ok is false.
func (c *Config) match(method, urlPath string) (Route, bool) {
	rt, ok := c.Match(method, urlPath)
	clean := path.Clean(stripFrontController(cleanRooted(urlPath)))
	if clean == urlPath {
		return rt, ok
	}
	cr, found := c.Match(method, clean)
	if !found {
		return rt, ok
	}
	if ok && rt.Limit == nil {
		rt.Limit = c.RateLimitDefault
	}
	if cr.Limit == nil {
		cr.Limit = c.RateLimitDefault
	}
	switch sent, resolved := rt.Limit, cr.Limit; {
	case resolved == nil:
	case sent == nil:
		rt.Limit = resolved
	case sent.Name == resolved.Name: // one counter: hitting it twice would count the request twice
		rt.Limit = &RateLimit{Max: min(sent.Max, resolved.Max), Window: max(sent.Window, resolved.Window), Name: sent.Name}
	default:
		rt.Limit, rt.Also = resolved, sent
	}
	return rt, ok
}

// MatchPinned returns a php route for a pinned request, else the normal route match. A pin is tested against the
// path as sent, as cleaned (`//login`, `/x/../login`) and without `/index.php` or a `.format`, since PHP's router
// may resolve any of them.
func (c *Config) MatchPinned(method, urlPath string) (Route, bool) {
	clean := cleanRooted(urlPath)
	bare := stripFrontController(clean)
	bare = path.Clean(strings.TrimSuffix(bare, path.Ext(bare)))
	for _, p := range c.Pins {
		if allowsMethod(p.Methods, method) &&
			(p.matches(urlPath) || (clean != urlPath && p.matches(clean)) || (bare != clean && p.matches(bare))) {
			pinned := Route{Pattern: p.Pattern, Lane: "php", Pinned: p.Reason, Guarded: true}
			rt, _ := c.match(method, urlPath) // the hidden rule's rate limit still applies (§30)
			pinned.Limit, pinned.Also = rt.Limit, rt.Also
			return pinned, true
		}
	}
	return c.match(method, urlPath)
}
