package laneshift

// What Laravel's URL generator does to a path and query before it signs them: PHP's parse_str, ksort and
// http_build_query (RFC 3986), then RouteUrlGenerator's placement of numeric keys. Only signing uses this;
// verification reads the request's bytes as they are.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// phpArray is a PHP array of query values: insertion order, a later write keeps the key's place.
type phpArray struct {
	keys []string
	vals map[string]any // string or *phpArray
	next int64          // the key `[]` takes
	ints bool           // next has been set by an int key
}

var phpIntKey = regexp.MustCompile(`^(0|-?[1-9][0-9]*)$`)

func intKey(k string) (int64, bool) {
	if !phpIntKey.MatchString(k) {
		return 0, false
	}
	n, err := strconv.ParseInt(k, 10, 64)
	return n, err == nil
}

func (a *phpArray) set(k string, v any) {
	if a.vals == nil {
		a.vals = map[string]any{}
	}
	if _, ok := a.vals[k]; !ok {
		a.keys = append(a.keys, k)
	}
	a.vals[k] = v
	if n, ok := intKey(k); ok && (!a.ints || n >= a.next) {
		a.next, a.ints = n+1, true
	}
}

func (a *phpArray) del(k string) {
	delete(a.vals, k)
	a.keys = slices.DeleteFunc(a.keys, func(x string) bool { return x == k })
}

// phpDecode is rawurldecode (plus=false) or urldecode: a bad escape stays as written.
func phpDecode(s string, plus bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		if c == '+' && plus {
			c = ' '
		}
		b.WriteByte(c)
	}
	return b.String()
}

// parseStr is PHP's parse_str.
func parseStr(query string) *phpArray {
	out := &phpArray{}
	for _, part := range strings.Split(query, "&") {
		if part == "" {
			continue
		}
		name, val, _ := strings.Cut(part, "=")
		register(out, phpDecode(name, true), phpDecode(val, true))
	}
	return out
}

// register is php_register_variable_ex: `.` and space become `_` in the base name, `[..]` makes arrays.
func register(out *phpArray, name, val string) {
	name, _, _ = strings.Cut(name, "\x00")
	name = strings.TrimLeft(name, " ")
	base, rest, isArray := strings.Cut(name, "[")
	base = strings.NewReplacer(" ", "_", ".", "_").Replace(base)
	if base == "" {
		return
	}
	type step struct {
		key    string
		append bool
	}
	path := []step{{key: base}}
	for isArray {
		index := rest
		if index != "" && strings.IndexByte(" \t\n\r\v\f", index[0]) >= 0 {
			index = index[1:]
		}
		var after string
		if strings.HasPrefix(index, "]") {
			path = append(path, step{append: true})
			after = index[1:]
		} else {
			end := strings.IndexByte(index, ']')
			if end < 0 { // not an index: the "[" is an underscore on the first level, dropped below it
				if len(path) == 1 {
					path[0].key = base + "_" + rest
				}
				break
			}
			skipped := len(rest) - len(index)
			path = append(path, step{key: rest[:skipped+end]})
			after = index[end+1:]
		}
		rest, isArray = strings.CutPrefix(after, "[")
		if len(path) > 65 { // max_input_nesting_level
			return
		}
	}
	a := out
	for i, s := range path {
		key := s.key
		if s.append {
			key = strconv.FormatInt(a.next, 10)
		}
		if i == len(path)-1 {
			a.set(key, val)
			return
		}
		child, ok := a.vals[key].(*phpArray)
		if !ok {
			child = &phpArray{}
			a.set(key, child)
		}
		a = child
	}
}

// phpKeyCompare is how ksort orders two keys in PHP 8: numbers by value when both are numeric, else bytes.
func phpKeyCompare(a, b string) int {
	if phpNumericRe.MatchString(a) && phpNumericRe.MatchString(b) {
		x, _ := strconv.ParseFloat(strings.Trim(a, " \t\n\r\x0B\x0C"), 64)
		y, _ := strconv.ParseFloat(strings.Trim(b, " \t\n\r\x0B\x0C"), 64)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	return strings.Compare(a, b)
}

func buildQuery(out []string, prefix string, v any) []string {
	switch v := v.(type) {
	case string:
		return append(out, prefix+"="+phpRawURLEncode(v))
	case *phpArray:
		for _, k := range v.keys {
			out = buildQuery(out, prefix+"%5B"+phpRawURLEncode(k)+"%5D", v.vals[k])
		}
	}
	return out
}

// routeQuery is getRouteQueryString: string keys as key=value, then (when there is an int key) the bare values of
// the numeric ones. signature, when given, is the last string key, as route() receives it.
func routeQuery(params *phpArray, signature string) string {
	var keyed, numeric []string
	ints := false
	for _, k := range params.keys {
		if _, ok := intKey(k); ok {
			ints = true
		} else {
			keyed = buildQuery(keyed, phpRawURLEncode(k), params.vals[k])
		}
		// ponytail: PHP raises on a numeric key holding an array; the lane leaves it out of the bare values.
		if s, ok := params.vals[k].(string); ok && phpNumericRe.MatchString(k) {
			numeric = append(numeric, phpRawURLEncode(s))
		}
	}
	if signature != "" {
		keyed = append(keyed, "signature="+signature)
	}
	q := strings.Join(keyed, "&")
	if ints {
		q += "&" + strings.Join(numeric, "&")
	}
	if q = strings.Trim(q, "&"); q == "" {
		return ""
	}
	return "?" + q
}

// encodeRoutePath is the route parameter's path: decoded, then rawurlencoded with the characters of
// RouteUrlGenerator::$dontEncode put back ("%", "?" and "#" stay encoded: they were escaped before).
func encodeRoutePath(path string) string {
	path = strings.Trim(phpDecode(path, false), "/")
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		if c := path[i]; strings.IndexByte("/@:;,=+!*|&", c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteString(phpRawURLEncode(path[i : i+1]))
		}
	}
	return b.String()
}
