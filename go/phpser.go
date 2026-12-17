package laneshift

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Array is a decoded PHP array. Order and key types (int or string) are preserved.
type Array struct {
	Keys   []any // int64 or string
	Values []any
}

// Object is a decoded PHP object (O:...). Properties keep their mangled-name
// prefix stripped (private/protected markers removed); Raw keeps the original
// keys, in order, so a session rewrite can put the markers back.
type Object struct {
	Class string
	Props *Array
	Raw   []any
}

// Get looks up a key (string or integer) in the array.
func (a *Array) Get(key string) (any, bool) {
	if a == nil {
		return nil, false
	}
	for i, k := range a.Keys {
		switch kk := k.(type) {
		case string:
			if kk == key {
				return a.Values[i], true
			}
		case int64:
			if strconv.FormatInt(kk, 10) == key {
				return a.Values[i], true
			}
		}
	}
	return nil, false
}

// Len returns the number of elements.
func (a *Array) Len() int {
	if a == nil {
		return 0
	}
	return len(a.Keys)
}

// Map converts to a Go map keyed by the string form of each key.
func (a *Array) Map() map[string]any {
	m := make(map[string]any, a.Len())
	if a == nil {
		return m
	}
	for i, k := range a.Keys {
		m[fmt.Sprint(k)] = a.Values[i]
	}
	return m
}

// Set appends or replaces a string key.
func (a *Array) Set(key string, v any) {
	for i, k := range a.Keys {
		if ks, ok := k.(string); ok && ks == key {
			a.Values[i] = v
			return
		}
	}
	a.Keys = append(a.Keys, key)
	a.Values = append(a.Values, v)
}

// PHPUnserialize decodes PHP's native serialize() format. Objects become *Object,
// arrays become *Array, ints int64, floats float64, null nil.
func PHPUnserialize(data []byte) (any, error) {
	p := &phpParser{b: data}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	return v, nil
}

type phpParser struct {
	b   []byte
	pos int
}

var errPHPSyntax = errors.New("laneshift: malformed PHP serialized data")

func (p *phpParser) expect(c byte) error {
	if p.pos >= len(p.b) || p.b[p.pos] != c {
		return fmt.Errorf("%w at offset %d (want %q)", errPHPSyntax, p.pos, c)
	}
	p.pos++
	return nil
}

// until reads up to (and consumes) the delimiter.
func (p *phpParser) until(c byte) (string, error) {
	start := p.pos
	for p.pos < len(p.b) {
		if p.b[p.pos] == c {
			s := string(p.b[start:p.pos])
			p.pos++
			return s, nil
		}
		p.pos++
	}
	return "", fmt.Errorf("%w: unterminated at offset %d", errPHPSyntax, start)
}

func (p *phpParser) str() (string, error) {
	// after the type char and ':' -> N:"...";
	ln, err := p.until(':')
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(ln)
	if err != nil || n < 0 || p.pos+n+2 > len(p.b) {
		return "", fmt.Errorf("%w: bad string length", errPHPSyntax)
	}
	if err := p.expect('"'); err != nil {
		return "", err
	}
	s := string(p.b[p.pos : p.pos+n])
	p.pos += n
	if err := p.expect('"'); err != nil {
		return "", err
	}
	return s, nil
}

func (p *phpParser) value() (any, error) {
	if p.pos >= len(p.b) {
		return nil, fmt.Errorf("%w: unexpected end", errPHPSyntax)
	}
	t := p.b[p.pos]
	p.pos++
	if t == 'N' {
		return nil, p.expect(';')
	}
	if err := p.expect(':'); err != nil {
		return nil, err
	}
	switch t {
	case 'b':
		s, err := p.until(';')
		return s == "1", err
	case 'i':
		s, err := p.until(';')
		if err != nil {
			return nil, err
		}
		return strconv.ParseInt(s, 10, 64)
	case 'd':
		s, err := p.until(';')
		if err != nil {
			return nil, err
		}
		switch s {
		case "INF":
			return math.Inf(1), nil
		case "-INF":
			return math.Inf(-1), nil
		case "NAN":
			return math.NaN(), nil
		}
		return strconv.ParseFloat(s, 64)
	case 's':
		s, err := p.str()
		if err != nil {
			return nil, err
		}
		return s, p.expect(';')
	case 'a':
		return p.array()
	case 'O':
		class, err := p.str()
		if err != nil {
			return nil, err
		}
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		arr, err := p.array()
		if err != nil {
			return nil, err
		}
		raw := append([]any(nil), arr.Keys...)
		for i, k := range arr.Keys { // strip \0*\0 / \0Class\0 mangling
			if ks, ok := k.(string); ok && strings.HasPrefix(ks, "\x00") {
				if j := strings.IndexByte(ks[1:], 0); j >= 0 {
					arr.Keys[i] = ks[j+2:]
				}
			}
		}
		return &Object{Class: class, Props: arr, Raw: raw}, nil
	}
	return nil, fmt.Errorf("%w: unsupported type %q", errPHPSyntax, t)
}

// array parses `N:{...}` (type char and its ':' already consumed for 'a').
func (p *phpParser) array() (*Array, error) {
	ln, err := p.until(':')
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(ln)
	if err != nil || n < 0 {
		return nil, fmt.Errorf("%w: bad count", errPHPSyntax)
	}
	if err := p.expect('{'); err != nil {
		return nil, err
	}
	a := &Array{}
	for i := 0; i < n; i++ {
		k, err := p.value()
		if err != nil {
			return nil, err
		}
		switch k.(type) {
		case string, int64:
		default:
			return nil, fmt.Errorf("%w: bad array key", errPHPSyntax)
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		a.Keys = append(a.Keys, k)
		a.Values = append(a.Values, v)
	}
	return a, p.expect('}')
}

// PHPSerialize encodes v with PHP's serialize() format. Supported: nil, bool,
// ints, floats, string, []byte, []any (list), map[string]any (sorted keys),
// *Array, *Object.
func PHPSerialize(v any) ([]byte, error) {
	var sb strings.Builder
	if err := phpWrite(&sb, v); err != nil {
		return nil, err
	}
	return []byte(sb.String()), nil
}

func phpWrite(sb *strings.Builder, v any) error {
	switch x := v.(type) {
	case nil:
		sb.WriteString("N;")
	case bool:
		if x {
			sb.WriteString("b:1;")
		} else {
			sb.WriteString("b:0;")
		}
	case int:
		phpInt(sb, int64(x))
	case int32:
		phpInt(sb, int64(x))
	case int64:
		phpInt(sb, int64(x))
	case uint:
		phpUint(sb, uint64(x))
	case uint32:
		phpUint(sb, uint64(x))
	case uint64:
		phpUint(sb, x)
	case float32:
		return phpWrite(sb, float64(x))
	case float64:
		switch {
		case math.IsInf(x, 1):
			sb.WriteString("d:INF;")
		case math.IsInf(x, -1):
			sb.WriteString("d:-INF;")
		case math.IsNaN(x):
			sb.WriteString("d:NAN;")
		default:
			// PHP serialize_precision=-1 == shortest round-trip repr.
			sb.WriteString("d:" + strconv.FormatFloat(x, 'g', -1, 64) + ";")
		}
	case string:
		phpBulk(sb, x)
	case []byte:
		sb.WriteString("s:")
		phpLen(sb, len(x))
		sb.WriteString(":\"")
		sb.Write(x)
		sb.WriteString("\";")
	case []any:
		phpOpen(sb, len(x))
		for i, e := range x {
			phpInt(sb, int64(i))
			if err := phpWrite(sb, e); err != nil {
				return err
			}
		}
		sb.WriteString("}")
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		phpOpen(sb, len(x))
		for _, k := range keys {
			phpWrite(sb, k)
			if err := phpWrite(sb, x[k]); err != nil {
				return err
			}
		}
		sb.WriteString("}")
	case *Array:
		phpOpen(sb, x.Len())
		if x != nil {
			for i, k := range x.Keys {
				phpWrite(sb, k)
				if err := phpWrite(sb, x.Values[i]); err != nil {
					return err
				}
			}
		}
		sb.WriteString("}")
	case *Object:
		sb.WriteString("O:")
		phpLen(sb, len(x.Class))
		sb.WriteString(":\"")
		sb.WriteString(x.Class)
		sb.WriteString("\":")
		phpLen(sb, x.Props.Len())
		sb.WriteString(":{")
		if x.Props != nil {
			for i, k := range x.Props.Keys {
				phpWrite(sb, k)
				if err := phpWrite(sb, x.Props.Values[i]); err != nil {
					return err
				}
			}
		}
		sb.WriteString("}")
	default:
		return fmt.Errorf("laneshift: cannot PHP-serialize %T", v)
	}
	return nil
}

// Fprintf boxes its arguments; these do not allocate.
func phpLen(sb *strings.Builder, n int) {
	var b [20]byte
	sb.Write(strconv.AppendInt(b[:0], int64(n), 10))
}

func phpInt(sb *strings.Builder, n int64) {
	var b [24]byte
	sb.Write(append(strconv.AppendInt(append(b[:0], "i:"...), n, 10), ';'))
}

func phpUint(sb *strings.Builder, n uint64) {
	var b [24]byte
	sb.Write(append(strconv.AppendUint(append(b[:0], "i:"...), n, 10), ';'))
}

func phpBulk(sb *strings.Builder, s string) {
	sb.WriteString("s:")
	phpLen(sb, len(s))
	sb.WriteString(":\"")
	sb.WriteString(s)
	sb.WriteString("\";")
}

func phpOpen(sb *strings.Builder, n int) {
	sb.WriteString("a:")
	phpLen(sb, n)
	sb.WriteString(":{")
}
