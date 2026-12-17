package laneshift

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file ports the part of Illuminate\Validation named in ARCHITECTURE §26: the rule loop of
// Validator::passes, the rules of ValidatesAttributes, the English validation.php messages and
// ValidationException's response shape. Tests diff it against real Laravel.

// FieldRule is one field and its rules, "required|string|min:3" or a list (use List when a regex
// contains a pipe).
type FieldRule struct {
	Field string
	Rules string
	List  []string
}

// PresenceVerifier answers the exists/unique rules. SQLPresence is the database/sql version.
type PresenceVerifier interface {
	// Count is DatabasePresenceVerifier::getCount: rows where column = value, excluding
	// idColumn = excludeID when excludeID is not nil, plus the extra conditions.
	Count(table, column string, value any, excludeID any, idColumn string, extra []Cond) (int, error)
	// MultiCount is getMultiCount: rows where column is in values.
	MultiCount(table, column string, values []any, extra []Cond) (int, error)
}

// Cond is an extra where clause from `exists:t,c,col,value` / `unique:t,c,id,idcol,col,value`.
type Cond struct {
	Column string
	Op     string // "=", "!=", "IS NULL", "IS NOT NULL"
	Value  string
}

// Validated is the validated subset of the input, nested like the input.
type Validated map[string]any

// Validator is Validator::make(input, rules).
type Validator struct {
	Fields []FieldRule
	// Messages overrides texts: "rule" or "field.rule" -> message with :attribute etc.
	Messages map[string]string
	// Attributes maps field names to display names.
	Attributes map[string]string
	// DB serves exists/unique. Without it those rules fail.
	DB PresenceVerifier

	data     any
	raw      []byte            // the JSON data came from, when it did: key order is only there
	ordered  any               // raw read with its order, built when a rule needs it
	implicit map[string]string // expanded attribute -> pattern it came from
	rules    map[string][]ruleSpec
	order    []string
	failed   map[string]map[string]bool
	errs     *ValidationErrors
}

type ruleSpec struct {
	name   string // snake_case as written, lower-cased
	params []string
	raw    string
}

// ValidatorMake is Validator::make for rules in a map. Fields are visited in alphabetical order
// (a Go map has no order); use ValidatorMakeOrdered for Laravel's declaration order.
func ValidatorMake(input any, rules map[string]string) *Validator {
	keys := make([]string, 0, len(rules))
	for k := range rules {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fr := make([]FieldRule, len(keys))
	for i, k := range keys {
		fr[i] = FieldRule{Field: k, Rules: rules[k]}
	}
	return ValidatorMakeOrdered(input, fr)
}

// ValidatorMakeOrdered keeps the order the rules are listed in, like a PHP array.
func ValidatorMakeOrdered(input any, rules []FieldRule) *Validator {
	return &Validator{Fields: rules, data: normalizeInput(input)}
}

// ValidatorMakeJSON decodes raw JSON with exact number types (5 is an integer, 5.0 a float).
func ValidatorMakeJSON(raw []byte, rules map[string]string) (*Validator, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var in any
	if err := dec.Decode(&in); err != nil {
		return nil, err
	}
	v := ValidatorMake(in, rules)
	v.raw = raw
	return v, nil
}

// ValidateRequest decodes a JSON or form request and validates it; on failure it writes the 422
// response and returns ok=false.
func ValidateRequest(w http.ResponseWriter, r *http.Request, rules map[string]string, db PresenceVerifier) (Validated, bool) {
	var in any = map[string]any{}
	var raw []byte
	if strings.Contains(r.Header.Get("Content-Type"), "json") {
		var seen bytes.Buffer
		dec := json.NewDecoder(io.TeeReader(http.MaxBytesReader(w, r.Body, 4<<20), &seen))
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil {
			in = map[string]any{}
		} else {
			raw = seen.Bytes()
		}
	} else if err := r.ParseForm(); err == nil {
		m := map[string]any{}
		for k, v := range r.Form {
			if strings.HasSuffix(k, "[]") {
				arr := make([]any, len(v))
				for i := range v {
					arr[i] = v[i]
				}
				m[strings.TrimSuffix(k, "[]")] = arr
			} else {
				m[k] = v[len(v)-1]
			}
		}
		in = m
	}
	v := ValidatorMake(in, rules)
	v.DB, v.raw = db, raw
	out, errs := v.Validate()
	if errs != nil {
		errs.Write(w)
		return nil, false
	}
	return out, true
}

// ---- input model: nil, bool, int64, float64, string, []any, map[string]any ----

func normalizeInput(v any) any {
	switch x := v.(type) {
	case nil, bool, string, int64:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case uint:
		return int64(x)
	case float32:
		return normalizeInput(float64(x))
	case float64:
		if x == float64(int64(x)) && x < 9e15 && x > -9e15 {
			return int64(x) // encoding/json cannot tell 5 from 5.0; use json.Number for exactness
		}
		return x
	case json.Number:
		s := x.String()
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		f, _ := strconv.ParseFloat(s, 64)
		return f
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = normalizeInput(x[i])
		}
		return out
	case []string:
		out := make([]any, len(x))
		for i := range x {
			out[i] = x[i]
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = normalizeInput(e)
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = e
		}
		return out
	}
	b, err := json.Marshal(v) // structs etc.
	if err != nil {
		return nil
	}
	var in any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	_ = dec.Decode(&in)
	return normalizeInput(in)
}

// getPath is Arr::get with presence: dot paths through maps and lists.
func getPath(data any, path string) (any, bool) {
	cur := data
	for _, seg := range strings.Split(path, ".") {
		switch c := cur.(type) {
		case map[string]any:
			v, ok := c[seg]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(c) {
				return nil, false
			}
			cur = c[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

func setPath(dst map[string]any, path string, val any) {
	segs := strings.Split(path, ".")
	var cur any = dst
	for i, seg := range segs {
		last := i == len(segs)-1
		switch c := cur.(type) {
		case map[string]any:
			if last {
				c[seg] = val
				return
			}
			next, ok := c[seg]
			if !ok {
				nextSeg := segs[i+1]
				if _, err := strconv.Atoi(nextSeg); err == nil {
					next = map[string]any{} // keep numeric keys as object keys; re-listed below
				} else {
					next = map[string]any{}
				}
				c[seg] = next
			}
			cur = next
		default:
			return
		}
	}
}

// ---- rule parsing and wildcard expansion ----

func parseRules(fr FieldRule) []ruleSpec {
	parts := fr.List
	if parts == nil {
		parts = strings.Split(fr.Rules, "|")
	}
	var out []ruleSpec
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		name, arg, has := strings.Cut(p, ":")
		name = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), " ", ""))
		rs := ruleSpec{name: name, raw: p}
		if has {
			if name == "regex" || name == "not_regex" {
				rs.params = []string{arg}
			} else {
				rs.params = strCSV(arg)
			}
		}
		out = append(out, rs)
	}
	return out
}

// strCSV is str_getcsv for rule parameters (double quotes group, "" escapes).
func strCSV(s string) []string {
	var out []string
	var cur strings.Builder
	inQ := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' && inQ && i+1 < len(s) && s[i+1] == '"':
			cur.WriteByte('"')
			i++
		case c == '"':
			inQ = !inQ
		case c == ',' && !inQ:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(out, cur.String())
}

// expand returns the concrete attributes of a (possibly wildcard) pattern, as
// ValidationRuleParser::explode does through ValidationData::initializeAndGatherData.
func (v *Validator) expand(pattern string) []string {
	if !strings.Contains(pattern, "*") {
		return []string{pattern}
	}
	segs := strings.Split(pattern, ".")
	var out []string
	var walk func(node any, exists bool, i int, prefix []string)
	walk = func(node any, exists bool, i int, prefix []string) {
		if i == len(segs) {
			out = append(out, strings.Join(prefix, "."))
			return
		}
		seg := segs[i]
		if seg == "*" {
			switch n := node.(type) {
			case []any:
				for k := range n {
					walk(n[k], true, i+1, append(append([]string{}, prefix...), strconv.Itoa(k)))
				}
			case map[string]any:
				keys := make([]string, 0, len(n))
				for k := range n {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					walk(n[k], true, i+1, append(append([]string{}, prefix...), k))
				}
			}
			return // nothing to iterate: the wildcard rule has no attributes
		}
		var next any
		ok := false
		switch n := node.(type) {
		case map[string]any:
			next, ok = n[seg]
		case []any:
			if k, err := strconv.Atoi(seg); err == nil && k >= 0 && k < len(n) {
				next, ok = n[k], true
			}
		}
		walk(next, ok, i+1, append(append([]string{}, prefix...), seg))
	}
	walk(v.data, true, 0, nil)
	return out
}

func (v *Validator) prepare() {
	v.rules = map[string][]ruleSpec{}
	v.implicit = map[string]string{}
	v.order = nil
	for _, fr := range v.Fields {
		specs := parseRules(fr)
		for _, attr := range v.expand(fr.Field) {
			if _, seen := v.rules[attr]; !seen {
				v.order = append(v.order, attr)
			}
			v.rules[attr] = append(v.rules[attr], specs...)
			if attr != fr.Field {
				v.implicit[attr] = fr.Field
			}
		}
	}
}

// ---- running ----

var implicitRules = map[string]bool{"accepted": true, "declined": true, "filled": true, "present": true, "required": true}
var errNoColumn = errors.New("laneshift: exists/unique on a wildcard ending in * needs an explicit column")

var numericRuleNames = []string{"numeric", "integer", "decimal"}

// Validate runs the rules. A non-nil *ValidationErrors is the 422 payload.
func (v *Validator) Validate() (Validated, *ValidationErrors) {
	v.prepare()
	v.errs = &ValidationErrors{}
	v.failed = map[string]map[string]bool{}
	for _, attr := range v.order {
		for _, rs := range v.rules[attr] {
			v.validateAttribute(attr, rs)
			if v.shouldStop(attr) {
				break
			}
		}
	}
	if len(v.errs.fields) > 0 {
		return nil, v.errs
	}
	return v.validated(), nil
}

// Fails reports whether validation fails (Validator::fails).
func (v *Validator) Fails() bool { _, e := v.Validate(); return e != nil }

func (v *Validator) hasRule(attr string, names ...string) bool {
	for _, rs := range v.rules[attr] {
		for _, n := range names {
			if rs.name == n {
				return true
			}
		}
	}
	return false
}

func (v *Validator) shouldStop(attr string) bool {
	if v.hasRule(attr, "bail") {
		return v.errs.has(attr)
	}
	if v.hasRule(attr, "required", "accepted", "declined", "filled", "present") {
		for r := range v.failed[attr] {
			if implicitRules[r] {
				return true
			}
		}
	}
	return false
}

func (v *Validator) validateAttribute(attr string, rs ruleSpec) {
	value, present := getPath(v.data, attr)
	if !v.isValidatable(rs.name, attr, value, present) {
		return
	}
	if !v.run(attr, rs, value, present) {
		if v.failed[attr] == nil {
			v.failed[attr] = map[string]bool{}
		}
		v.failed[attr][rs.name] = true
		v.errs.add(attr, v.message(attr, rs, value))
	}
}

func (v *Validator) isValidatable(rule, attr string, value any, present bool) bool {
	// presentOrRuleIsImplicit
	if s, ok := value.(string); ok && phpTrim(s) == "" {
		if !implicitRules[rule] {
			return false
		}
	} else if !present && !implicitRules[rule] {
		return false
	}
	// passesOptionalCheck
	if v.hasRule(attr, "sometimes") && !present {
		return false
	}
	// isNotNullIfMarkedAsNullable
	if !implicitRules[rule] && v.hasRule(attr, "nullable") {
		if got, ok := getPath(v.data, attr); !ok || got == nil {
			if ok { // value is null
				return false
			}
		}
	}
	// hasNotFailedPreviousRuleIfPresenceRule
	if (rule == "unique" || rule == "exists") && v.errs.has(attr) {
		return false
	}
	return true
}

func (v *Validator) run(attr string, rs ruleSpec, value any, present bool) bool {
	p := rs.params
	switch rs.name {
	case "bail", "nullable", "sometimes":
		return true
	case "required":
		return phpRequired(value)
	case "present":
		return present
	case "filled":
		if present {
			return phpRequired(value)
		}
		return true
	case "accepted":
		return phpRequired(value) && inAny(value, "yes", "on", "1", "true", int64(1), true)
	case "declined":
		return phpRequired(value) && inAny(value, "no", "off", "0", "false", int64(0), false)
	case "string":
		_, ok := value.(string)
		return ok
	case "integer":
		if len(p) > 0 && p[0] == "strict" {
			_, ok := value.(int64)
			return ok
		}
		return filterInt(value)
	case "numeric":
		if len(p) > 0 && p[0] == "strict" {
			if _, isStr := value.(string); isStr {
				return false
			}
		}
		return vIsNumeric(value)
	case "boolean":
		if len(p) > 0 && p[0] == "strict" {
			return inAny(value, true, false)
		}
		return inAny(value, true, false, int64(0), int64(1), "0", "1")
	case "array":
		m, isMap := value.(map[string]any)
		_, isList := value.([]any)
		if !isMap && !isList {
			return false
		}
		if len(p) == 0 {
			return true
		}
		if !isMap {
			return false
		}
		for k := range m {
			if !containsStr(p, k) {
				return false
			}
		}
		return true
	case "email":
		s, ok := value.(string)
		return ok && validEmail(s)
	case "url":
		s, ok := value.(string)
		return ok && validURL(s, p)
	case "uuid":
		s, ok := value.(string)
		return ok && validUUID(s, p)
	case "alpha":
		return alphaRule(value, p, `\p{L}\p{M}`, "a-zA-Z", false)
	case "alpha_num":
		return alphaRule(value, p, `\p{L}\p{M}\p{N}`, "a-zA-Z0-9", true)
	case "alpha_dash":
		return alphaRule(value, p, `\p{L}\p{M}\p{N}_-`, "a-zA-Z0-9_-", true)
	case "date":
		s, ok := value.(string)
		if !ok {
			if vIsNumeric(value) {
				s = phpString(value)
			} else {
				return false
			}
		}
		return validDate(s)
	case "min":
		return v.compare(attr, value, p, 1, func(c int) bool { return c >= 0 })
	case "max":
		return v.compare(attr, value, p, 1, func(c int) bool { return c <= 0 })
	case "size":
		return v.compare(attr, value, p, 1, func(c int) bool { return c == 0 })
	case "between":
		if len(p) < 2 {
			panic("laneshift: between needs 2 parameters")
		}
		a := v.compare(attr, value, p[:1], 1, func(c int) bool { return c >= 0 })
		b := v.compare(attr, value, p[1:2], 1, func(c int) bool { return c <= 0 })
		return a && b
	case "in":
		if elems, ok := arrayValues(value); ok && v.hasRule(attr, "array") {
			for _, e := range elems {
				switch e.(type) {
				case []any, map[string]any:
					return false
				}
				if !containsStr(p, phpString(e)) {
					return false
				}
			}
			return true
		}
		switch value.(type) {
		case []any, map[string]any:
			return false
		}
		return containsStr(p, phpString(value))
	case "not_in":
		elems, ok := arrayValues(value)
		if !ok {
			elems = []any{value}
		}
		for _, e := range elems {
			if matchesAny(e, p) {
				return false
			}
		}
		return true
	case "regex", "not_regex":
		if !isStringOrNumeric(value) || len(p) == 0 {
			return false
		}
		re, ok := compilePCRE(p[0])
		if !ok {
			return false
		}
		match := re.MatchString(phpString(value))
		if rs.name == "not_regex" {
			return !match
		}
		return match
	case "confirmed":
		other := attr + "_confirmation"
		if len(p) > 0 {
			other = p[0]
		}
		ov, _ := getPath(v.data, other)
		return v.identical(attr, other, value, ov)
	case "same":
		if len(p) < 1 {
			panic("laneshift: same needs 1 parameter")
		}
		ov, _ := getPath(v.data, p[0])
		return v.identical(attr, p[0], value, ov)
	case "different":
		if len(p) < 1 {
			panic("laneshift: different needs 1 parameter")
		}
		for _, o := range p {
			if ov, ok := getPath(v.data, o); ok && v.identical(attr, o, value, ov) {
				return false
			}
		}
		return true
	case "digits":
		if len(p) < 1 {
			panic("laneshift: digits needs 1 parameter")
		}
		if !vIsNumeric(value) && !isString(value) {
			return false
		}
		s := phpString(value)
		n, err := strconv.Atoi(strings.TrimSpace(p[0]))
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return err == nil && len(s) == n
	case "digits_between":
		if len(p) < 2 {
			panic("laneshift: digits_between needs 2 parameters")
		}
		if !vIsNumeric(value) && !isString(value) {
			return false
		}
		s := phpString(value)
		lo, _ := strconv.Atoi(p[0])
		hi, _ := strconv.Atoi(p[1])
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return len(s) >= lo && len(s) <= hi
	case "exists":
		return v.exists(attr, value, p)
	case "unique":
		return v.unique(attr, value, p)
	}
	panic(fmt.Sprintf("laneshift: validation rule %q is not supported", rs.name))
}

// ---- value helpers ----

func isString(v any) bool { _, ok := v.(string); return ok }

func isStringOrNumeric(v any) bool { return isString(v) || vIsNumeric(v) }

func inAny(v any, set ...any) bool {
	for _, s := range set {
		if strictEqual(v, s) {
			return true
		}
	}
	return false
}

func strictEqual(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !strictEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, e := range x {
			f, ok := y[k]
			if !ok || !strictEqual(e, f) {
				return false
			}
		}
		return true
	}
	return a == b
}

func phpRequired(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return phpTrim(x) != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// phpString is (string)$value.
func phpString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "1"
		}
		return ""
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return phpFloat(x)
	case []any, map[string]any:
		return "Array"
	}
	return fmt.Sprint(v)
}

// phpFloat renders a float like PHP's (string) cast (precision=14).
func phpFloat(f float64) string {
	if f == 0 {
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	s := strconv.FormatFloat(f, 'G', 14, 64)
	if strings.ContainsAny(s, "E") {
		mant, exp, _ := strings.Cut(s, "E")
		if !strings.Contains(mant, ".") {
			mant += ".0"
		}
		sign := exp[:1]
		digits := strings.TrimLeft(exp[1:], "0")
		return mant + "E" + sign + digits
	}
	return s
}

var numericRe = regexp.MustCompile(`^[ \t\n\r]*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?[ \t\n\r]*$`)

// phpNumericRe is PHP's is_numeric on a string, which also takes \v and \f around the number.
var phpNumericRe = regexp.MustCompile(`^[ \t\n\r\x0B\x0C]*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?[ \t\n\r\x0B\x0C]*$`)

// arrayValues is the elements of what PHP would see as an array: a JSON list or object.
func arrayValues(v any) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		return x, true
	case map[string]any:
		out := make([]any, 0, len(x))
		for _, e := range x {
			out = append(out, e)
		}
		return out, true
	}
	return nil, false
}

// matchesAny is Laravel's valueMatchesAnyParameter (not_in): the same string, or both numeric and equal.
func matchesAny(v any, params []string) bool {
	if _, ok := arrayValues(v); ok {
		return false
	}
	s := phpString(v)
	for _, p := range params {
		if s == p {
			return true
		}
		if phpNumericRe.MatchString(s) && phpNumericRe.MatchString(p) {
			a, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
			b, _ := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if a == b {
				return true
			}
		}
	}
	return false
}

// vIsNumeric is Laravel's vIsNumeric(): is_numeric without the \x0B \x0C quirk.
func vIsNumeric(v any) bool {
	switch x := v.(type) {
	case int64, float64:
		return true
	case string:
		return numericRe.MatchString(x)
	}
	return false
}

var intRe = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)$`)

// filterInt is filter_var($v, FILTER_VALIDATE_INT) !== false.
func filterInt(v any) bool {
	switch x := v.(type) {
	case int64:
		return true
	case bool:
		return x
	case float64:
		return filterInt(phpString(x)) // filter_var casts to string first: 1.0E+15 is not an int
	case string:
		s := strings.Trim(x, " \t\n\r\v")
		if !intRe.MatchString(s) {
			return false
		}
		_, err := strconv.ParseInt(s, 10, 64)
		return err == nil
	}
	return false
}

// ratOf parses a decimal exactly, refusing inputs whose exponent or length could make big.Rat
// allocate without bound (Laravel's ensureExponentWithinAllowedRange does the same job).
func ratOf(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	if len(s) > 256 {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exp, err := strconv.Atoi(strings.TrimPrefix(s[i+1:], "+"))
		if err != nil || exp > 1000 || exp < -1000 {
			return nil, false
		}
	}
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	if strings.HasPrefix(s, ".") {
		s = "0" + s
	} else if strings.HasPrefix(s, "-.") {
		s = "-0" + s[1:]
	}
	s = strings.Replace(s, ".e", ".0e", 1)
	s = strings.Replace(s, ".E", ".0E", 1)
	if strings.HasSuffix(s, ".") {
		s += "0"
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

// compare is the min/max/size/between machinery: getSize(value) <=> parameter.
func (v *Validator) compare(attr string, value any, p []string, need int, ok func(int) bool) bool {
	if len(p) < need {
		panic("laneshift: rule needs a parameter")
	}
	limit, good := ratOf(p[0])
	if !good {
		return false
	}
	var size *big.Rat
	switch {
	case vIsNumeric(value) && v.hasRule(attr, numericRuleNames...):
		size, good = ratOf(phpString(value))
		if !good {
			return false
		}
	case isArr(value):
		size = new(big.Rat).SetInt64(int64(arrLen(value)))
	default:
		size = new(big.Rat).SetInt64(int64(utf8.RuneCountInString(phpString(value))))
	}
	return ok(size.Cmp(limit))
}

func isArr(v any) bool {
	switch v.(type) {
	case []any, map[string]any:
		return true
	}
	return false
}

func arrLen(v any) int {
	switch x := v.(type) {
	case []any:
		return len(x)
	case map[string]any:
		return len(x)
	}
	return 0
}

func (v *Validator) sizeType(attr string, value any) string {
	switch { // Validator::getAttributeType goes by the rules, not the value
	case v.hasRule(attr, numericRuleNames...):
		return "numeric"
	case v.hasRule(attr, "array"):
		return "array"
	}
	return "string"
}

func alphaRule(value any, p []string, uni, ascii string, allowNumeric bool) bool {
	var s string
	switch x := value.(type) {
	case string:
		s = x
	case int64, float64:
		if !allowNumeric {
			return false
		}
		s = phpString(x)
	default:
		return false
	}
	set := uni
	if len(p) > 0 && p[0] == "ascii" {
		set = ascii
	}
	return regexp.MustCompile(`\A[` + set + `]+\z`).MatchString(s)
}

// compilePCRE turns "/pattern/flags" into a Go regexp (RE2: no lookaround or backreferences).
func compilePCRE(pat string) (*regexp.Regexp, bool) {
	if len(pat) < 2 {
		return nil, false
	}
	open := pat[0]
	closeCh := open
	switch open {
	case '(':
		closeCh = ')'
	case '{':
		closeCh = '}'
	case '[':
		closeCh = ']'
	case '<':
		closeCh = '>'
	}
	end := strings.LastIndexByte(pat, closeCh)
	if end <= 0 {
		return nil, false
	}
	body, flags := pat[1:end], pat[end+1:]
	if !strings.ContainsAny(flags, "mD") {
		body = pcreDollar(body)
	}
	prefix := ""
	for _, f := range flags {
		switch f {
		case 'i', 'm', 's':
			prefix += string(f)
		case 'u', 'D', 'x', 'U', 'A', 'S':
			if f == 'x' {
				body = stripExtended(body)
			}
		default:
			return nil, false
		}
	}
	if prefix != "" {
		body = "(?" + prefix + ")" + body
	}
	re, err := regexp.Compile(body)
	return re, err == nil
}

// pcreDollar spells out PCRE's "$" (without m or D it also matches before a final newline).
func pcreDollar(s string) string {
	var b strings.Builder
	esc, class := false, false
	for _, r := range s {
		switch {
		case esc:
			esc = false
		case r == '\\':
			esc = true
		case r == '[':
			class = true
		case r == ']':
			class = false
		case r == '$' && !class:
			b.WriteString(`(?:\n?\z)`)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func stripExtended(s string) string {
	var b strings.Builder
	esc, class := false, false
	for _, r := range s {
		switch {
		case esc:
			esc = false
		case r == '\\':
			esc = true
		case r == '[':
			class = true
		case r == ']':
			class = false
		case !class && unicode.IsSpace(r):
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ---- email, url, uuid, date ----

var (
	atextRe = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+/=?^_`{|}~\u0080-\U0010FFFF-]+$")
	labelRe = regexp.MustCompile(`^[A-Za-z0-9\x{0080}-\x{10FFFF}]([A-Za-z0-9\x{0080}-\x{10FFFF}-]*[A-Za-z0-9\x{0080}-\x{10FFFF}])?$`)
)

// hasSymbol finds the non-ASCII symbols and control characters egulias' lexer calls invalid.
func hasSymbol(s string) bool {
	for _, r := range s {
		if r > 127 && (unicode.IsSymbol(r) || unicode.In(r, unicode.C)) {
			return true
		}
	}
	return false
}

// validEmail follows RFCValidation (egulias): dot-atom or quoted local part, hostname or
// IP-literal domain, 254/64 length limits.
func validEmail(s string) bool {
	if len(s) > 254 || strings.ContainsAny(s, "\r\n") {
		return false
	}
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at == len(s)-1 {
		return false
	}
	local, domain := s[:at], s[at+1:]
	for strings.HasPrefix(local, "(") { // RFC comments before the local part
		end := strings.IndexByte(local, ')')
		if end < 0 {
			return false
		}
		local = local[end+1:]
	}
	if local == "" || len(local) > 64 {
		return false
	}
	if strings.HasPrefix(local, `"`) {
		if len(local) < 2 || !strings.HasSuffix(local, `"`) {
			return false
		}
		inner := local[1 : len(local)-1]
		for i := 0; i < len(inner); i++ {
			if inner[i] == '\\' {
				i++
				continue
			}
			if inner[i] == '"' || inner[i] == '\r' || inner[i] == '\n' {
				return false
			}
		}
	} else {
		for _, part := range strings.Split(local, ".") {
			if part == "" || !atextRe.MatchString(part) || hasSymbol(part) {
				return false
			}
		}
	}
	if strings.HasPrefix(domain, "[") {
		if !strings.HasSuffix(domain, "]") {
			return false
		}
		lit := domain[1 : len(domain)-1]
		lit = strings.TrimPrefix(lit, "IPv6:")
		// egulias only warns about a bad dotted literal
		return net.ParseIP(lit) != nil || (lit != "" && strings.Trim(lit, "0123456789.") == "")
	}
	if domain == "" || len(domain) > 253 || hasSymbol(domain) {
		return false
	}
	for _, l := range strings.Split(domain, ".") {
		if len(l) > 63 || !labelRe.MatchString(l) {
			return false
		}
	}
	return true
}

var urlRe = regexp.MustCompile(`(?i)^(` + urlProtocols + `)://` +
	`(((?:[_.\pL\pN-]|%[0-9A-Fa-f]{2})+:)?((?:[_.\pL\pN-]|%[0-9A-Fa-f]{2})+)@)?` +
	`(` +
	`(?:(?:(?:[\pL\pN\pS\pM\-_]+\.)+(?:(?:xn--[a-z0-9-]+)|(?:[\pL\pN\pM]+)))|[a-z0-9\-_]+)\.?` +
	`|\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}` +
	`|\[[0-9a-f:.]+\]` +
	`)(:[0-9]+)?` +
	`(?:/(?:[\pL\pN\-._~!$&'()*+,;=:@]|%[0-9A-Fa-f]{2})*)*` +
	`(?:\?(?:[\pL\pN\-._~!$&'\[\]()*+,;=:@/?]|%[0-9A-Fa-f]{2})*)?` +
	`(?:#(?:[\pL\pN\-._~!$&'()*+,;=:@/?]|%[0-9A-Fa-f]{2})*)?\n?$`)

func validURL(s string, protocols []string) bool {
	re := urlRe
	if len(protocols) > 0 {
		quoted := make([]string, len(protocols))
		for i, p := range protocols {
			quoted[i] = p
		}
		src := strings.Replace(urlRe.String(), "("+urlProtocols+")", "("+strings.Join(quoted, "|")+")", 1)
		c, err := regexp.Compile(src)
		if err != nil {
			return false
		}
		re = c
	}
	if !re.MatchString(s) {
		return false
	}
	if i := strings.Index(s, "["); i >= 0 && i < strings.Index(s, "://")+3+64 { // IPv6 literal host
		if j := strings.Index(s[i:], "]"); j > 0 && strings.Index(s, "://") < i {
			host := s[i+1 : i+j]
			if strings.Contains(host, ":") && net.ParseIP(host) == nil {
				return false
			}
		}
	}
	return true
}

var uuidRe = regexp.MustCompile(`^[\da-fA-F]{8}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{12}$`)

// uuidNoise is what ramsey's parser drops when Laravel asks for a version.
var uuidNoise = strings.NewReplacer("urn:", "", "uuid:", "", "URN:", "", "UUID:", "", "{", "", "}", "", "-", "")

func validUUID(s string, p []string) bool {
	if len(p) != 1 {
		return uuidRe.MatchString(s)
	}
	h := uuidNoise.Replace(s)
	if len(h) != 32 {
		return false
	}
	l := strings.ToLower(h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:])
	if !uuidRe.MatchString(l) {
		return false
	}
	switch p[0] {
	case "nil", "0":
		return l == "00000000-0000-0000-0000-000000000000"
	case "max":
		return l == "ffffffff-ffff-ffff-ffff-ffffffffffff"
	}
	n, err := strconv.Atoi(p[0])
	if err != nil {
		return false
	}
	// RFC 4122 variant (10xx) and version nibble, like ramsey/uuid fields.
	variant := l[19]
	return int(l[14]-'0') == n && (variant == '8' || variant == '9' || variant == 'a' || variant == 'b') && l[14] >= '0' && l[14] <= '9'
}

var (
	monthNames = map[string]int{"jan": 1, "january": 1, "feb": 2, "february": 2, "mar": 3, "march": 3, "apr": 4, "april": 4, "may": 5,
		"jun": 6, "june": 6, "jul": 7, "july": 7, "aug": 8, "august": 8, "sep": 9, "sept": 9, "september": 9, "oct": 10, "october": 10,
		"nov": 11, "november": 11, "dec": 12, "december": 12}
	timeSuffix = `(?:[T ]\s*\d{1,2}:\d{2}(?::\d{2}(?:[.,]\d+)?)?\s*(?:[AaPp][Mm])?\s*(?:Z|[+-]\d{2}(?::?\d{2})?|[A-Za-z]{1,5}(?:/[A-Za-z_]+)?)?)?`
	dateForms  = []struct {
		re      *regexp.Regexp
		y, m, d int // capture group numbers; m<0 means month name
	}{
		{regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})` + timeSuffix + `$`), 1, 2, 3},
		{regexp.MustCompile(`^(\d{4})/(\d{1,2})/(\d{1,2})` + timeSuffix + `$`), 1, 2, 3},
		{regexp.MustCompile(`^(\d{1,2})/(\d{1,2})/(\d{4})` + timeSuffix + `$`), 3, 1, 2},
		{regexp.MustCompile(`^(\d{1,2})-(\d{1,2})-(\d{4})` + timeSuffix + `$`), 3, 2, 1},
		{regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})\.(\d{4})` + timeSuffix + `$`), 3, 2, 1},
		{regexp.MustCompile(`^(\d{4})(\d{2})(\d{2})$`), 1, 2, 3},
		{regexp.MustCompile(`(?i)^(?:(?:mon|tue|wed|thu|fri|sat|sun)[a-z]*,?\s+)?(\d{1,2})(?:st|nd|rd|th)?[\s-]+([a-z]+)\.?,?[\s-]+(\d{4})` + timeSuffix + `$`), 3, -2, 1},
		{regexp.MustCompile(`(?i)^(?:(?:mon|tue|wed|thu|fri|sat|sun)[a-z]*,?\s+)?([a-z]+)\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})` + timeSuffix + `$`), 3, -1, 2},
	}
	timePartRe = regexp.MustCompile(`(\d{1,2}):(\d{2})(?::(\d{2}))?`)
)

var (
	// @timestamp, year-month, ISO week and ordinal dates: date_parse fills in a real day.
	partialDateRe = regexp.MustCompile(`^(@-?\d+|\d{4}-(0?[1-9]|1[0-2])|\d{4}-?W(0[1-9]|[1-4]\d|5[0-3])(-?[1-7])?|\d{4}-(00[1-9]|0[1-9]\d|[12]\d\d|3[0-5]\d|36[0-6]))$`)
	zoneNameRe    = regexp.MustCompile(`\s+[A-Z][A-Za-z_]+/[A-Z][A-Za-z_]+$`)
)

// validDate approximates strtotime() + date_parse() + checkdate() for absolute dates: ISO 8601,
// Y/m/d, m/d/Y, d-m-Y, d.m.Y, Ymd and "10 September 2000" / "September 10, 2000" with an
// optional time. Relative formats ("tomorrow") fail like they do in Laravel (no year/month/day).
func validDate(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if partialDateRe.MatchString(s) {
		return true
	}
	s = zoneNameRe.ReplaceAllString(s, "")
	for _, f := range dateForms {
		m := f.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		y, _ := strconv.Atoi(m[f.y])
		var mo, d int
		switch f.m {
		case -1, -2:
			name := m[1]
			dayIdx := 2
			if f.m == -2 {
				name, dayIdx = m[2], 1
			}
			mo = monthNames[strings.ToLower(name)]
			if mo == 0 {
				continue
			}
			d, _ = strconv.Atoi(m[dayIdx])
		default:
			mo, _ = strconv.Atoi(m[f.m])
			d, _ = strconv.Atoi(m[f.d])
		}
		if !validTimeOf(s) {
			return false
		}
		return checkDate(mo, d, y)
	}
	return false
}

func validTimeOf(s string) bool {
	tm := timePartRe.FindStringSubmatch(s)
	if tm == nil {
		return true
	}
	h, _ := strconv.Atoi(tm[1])
	mi, _ := strconv.Atoi(tm[2])
	sec, _ := strconv.Atoi(tm[3])
	pm := ampmRe.MatchString(s)
	if pm {
		return h >= 1 && h <= 12 && mi <= 59 && sec <= 59
	}
	return (h < 24 || (h == 24 && mi == 0 && sec == 0)) && mi <= 59 && sec <= 60
}

func checkDate(m, d, y int) bool {
	if m < 1 || m > 12 || d < 1 || y < 1 || y > 32767 {
		return false
	}
	days := []int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	if m == 2 && (y%4 == 0 && (y%100 != 0 || y%400 == 0)) {
		return d <= 29
	}
	return d <= days[m-1]
}

// ---- exists / unique ----

// queryColumn picks the column for exists/unique: the explicit parameter, else the attribute
// name. For a wildcard attribute Laravel uses the last segment of the expanded name, which can
// be an input-controlled key; here only the pattern's literal last segment is used (never a
// segment taken from the input), and a pattern ending in `*` must name the column explicitly.
func (v *Validator) queryColumn(attr string, p []string) (string, bool) {
	if len(p) > 1 && p[1] != "NULL" {
		return p[1], true
	}
	if pat, wild := v.implicit[attr]; wild {
		parts := strings.Split(pat, ".")
		if last := parts[len(parts)-1]; last != "*" {
			return last, true
		}
		return "", false
	}
	return attr, true
}

func parseTable(t string) string {
	if _, tbl, ok := strings.Cut(t, "."); ok {
		return tbl // the connection prefix is ignored: the lane has one DB
	}
	return t
}

func extraConds(segs []string) []Cond {
	var out []Cond
	for i := 0; i+1 < len(segs); i += 2 {
		c, val := segs[i], segs[i+1]
		switch {
		case val == "NULL":
			out = append(out, Cond{c, "IS NULL", ""})
		case val == "NOT_NULL":
			out = append(out, Cond{c, "IS NOT NULL", ""})
		case strings.HasPrefix(val, "!"):
			out = append(out, Cond{c, "!=", val[1:]})
		default:
			out = append(out, Cond{c, "=", val})
		}
	}
	return out
}

func (v *Validator) exists(attr string, value any, p []string) bool {
	if len(p) < 1 {
		panic("laneshift: exists needs a parameter")
	}
	if v.DB == nil {
		v.errs.Err = errNoPresence
		return false
	}
	table := parseTable(p[0])
	col, okCol := v.queryColumn(attr, p)
	if !okCol {
		v.errs.Err = errNoColumn
		return false
	}
	var extra []Cond
	if len(p) > 2 {
		extra = extraConds(p[2:])
	}
	if arr, ok := value.([]any); ok {
		uniq := map[string]bool{}
		for _, e := range arr {
			uniq[phpString(e)] = true
		}
		if len(uniq) == 0 {
			return true
		}
		n, err := v.DB.MultiCount(table, col, arr, extra)
		if err != nil {
			v.errs.Err = err
			return false
		}
		return n >= len(uniq)
	}
	n, err := v.DB.Count(table, col, value, nil, "", extra)
	if err != nil {
		v.errs.Err = err
		return false
	}
	return n >= 1
}

func (v *Validator) unique(attr string, value any, p []string) bool {
	if len(p) < 1 {
		panic("laneshift: unique needs a parameter")
	}
	if v.DB == nil {
		v.errs.Err = errNoPresence
		return false
	}
	table := parseTable(p[0])
	col, okCol := v.queryColumn(attr, p)
	if !okCol {
		v.errs.Err = errNoColumn
		return false
	}
	var id any
	idCol := "id"
	if len(p) > 2 {
		if len(p) > 3 && p[3] != "" {
			idCol = p[3]
		}
		raw := p[2]
		if m := bracketRe.FindStringSubmatch(raw); m != nil {
			got, _ := getPath(v.data, m[1])
			id = got
		} else if strings.EqualFold(raw, "null") {
			id = nil
		} else {
			id = strings.ReplaceAll(raw, `\`, "")
		}
	}
	var extra []Cond
	if len(p) > 4 {
		extra = extraConds(p[4:])
	}
	n, err := v.DB.Count(table, col, value, id, idCol, extra)
	if err != nil {
		v.errs.Err = err
		return false
	}
	return n == 0
}

// ---- messages ----

var bracketRe = regexp.MustCompile(`\[(.*)\]`)
var ampmRe = regexp.MustCompile(`(?i)[ap]m`)
var snakeUpper = regexp.MustCompile(`(.)([A-Z])`)

// strSnake is Str::snake.
func strSnake(s string) string {
	if s == strings.ToLower(s) {
		return s
	}
	t := strings.Join(strings.Fields(titleWords(s)), "")
	return strings.ToLower(snakeUpper.ReplaceAllString(t, "${1}_${2}"))
}

func titleWords(s string) string { // ucwords
	b := []rune(s)
	up := true
	for i, r := range b {
		if up {
			b[i] = unicode.ToUpper(r)
		}
		up = unicode.IsSpace(r)
	}
	return string(b)
}

func (v *Validator) displayAttribute(attr string) string {
	if n, ok := v.Attributes[attr]; ok {
		return n
	}
	if pat, ok := v.implicit[attr]; ok {
		if n, ok := v.Attributes[pat]; ok {
			return n
		}
		return attr
	}
	return strings.ReplaceAll(strSnake(attr), "_", " ")
}

func (v *Validator) message(attr string, rs ruleSpec, value any) string {
	key := rs.name
	if key == "min" || key == "max" || key == "size" || key == "between" {
		key += "." + v.sizeType(attr, value)
	}
	var msg string
	found := false
	for _, k := range []string{attr + "." + rs.name, v.implicit[attr] + "." + rs.name, rs.name} {
		if m, ok := v.Messages[k]; ok && !strings.HasPrefix(k, ".") {
			msg, found = m, true
			break
		}
	}
	if !found {
		msg = validationLang[key]
		if msg == "" {
			msg = validationLang[rs.name]
		}
		if msg == "" {
			msg = "validation." + rs.name
		}
	}
	disp := v.displayAttribute(attr)
	r := strings.NewReplacer(":ATTRIBUTE", strings.ToUpper(disp), ":Attribute", ucfirst(disp), ":attribute", disp)
	msg = r.Replace(msg)
	p := rs.params
	switch rs.name {
	case "min":
		msg = strings.ReplaceAll(msg, ":min", p0(p, 0))
	case "max":
		msg = strings.ReplaceAll(msg, ":max", p0(p, 0))
	case "between", "digits_between":
		msg = strings.NewReplacer(":min", p0(p, 0), ":max", p0(p, 1)).Replace(msg)
	case "size":
		msg = strings.ReplaceAll(msg, ":size", p0(p, 0))
	case "digits":
		msg = strings.ReplaceAll(msg, ":digits", p0(p, 0))
	case "same", "different":
		msg = strings.ReplaceAll(msg, ":other", v.displayAttribute(p0(p, 0)))
	}
	return msg
}

func p0(p []string, i int) string {
	if i < len(p) {
		return p[i]
	}
	return ""
}

func ucfirst(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// ---- validated() ----

func (v *Validator) validated() Validated {
	out := map[string]any{}
	seen := map[string]bool{}
	for _, fr := range v.Fields {
		for _, attr := range v.expand(fr.Field) {
			if seen[attr] {
				continue
			}
			seen[attr] = true
			if val, ok := getPath(v.data, attr); ok {
				// excludeUnvalidatedArrayKeys: an `array` with child rules only contributes the children
				if val != nil && v.hasRule(attr, "array") && slices.ContainsFunc(v.order, func(k string) bool { return strings.HasPrefix(k, attr+".") }) {
					continue
				}
				setPath(out, attr, val)
			}
		}
	}
	for k, e := range out {
		out[k] = listify(e)
	}
	return out
}

// listify turns maps keyed exactly "0".."n-1" (and empty ones) into lists, as json_encode does
// for PHP arrays. It builds new containers, so the input is left alone.
func listify(x any) any {
	if a, ok := x.([]any); ok {
		out := make([]any, len(a))
		for i, e := range a {
			out[i] = listify(e)
		}
		return out
	}
	m, ok := x.(map[string]any)
	if !ok {
		return x
	}
	converted := make(map[string]any, len(m))
	for k, e := range m {
		converted[k] = listify(e)
	}
	m = converted
	list := make([]any, len(m))
	for k, e := range m {
		i, err := strconv.Atoi(k)
		if err != nil || i < 0 || i >= len(m) || strconv.Itoa(i) != k {
			return m
		}
		list[i] = e
	}
	return list
}
