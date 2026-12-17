package laneshift

// PHP semantics the lanes must share with Laravel: trim, base64_decode, (int) casts.

import (
	"encoding/base64"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// phpTrim is PHP's trim(): ASCII blanks and NUL only, so a no-break space is content.
func phpTrim(s string) string { return strings.Trim(s, " \t\n\r\x00\x0B") }

func isBase64Char(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/'
}

// phpBase64 is base64_decode($s): anything outside the alphabet (padding too) is skipped.
func phpBase64(s string) []byte {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if isBase64Char(s[i]) {
			b = append(b, s[i])
		}
	}
	if len(b)%4 == 1 {
		b = b[:len(b)-1]
	}
	out, _ := base64.RawStdEncoding.DecodeString(string(b))
	return out
}

// phpBase64Strict is base64_decode($s, true): blanks are skipped, padding is optional but must
// be right when present, any other byte fails.
func phpBase64Strict(s string) ([]byte, bool) {
	s = strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "").Replace(s)
	body := strings.TrimRight(s, "=")
	pad := len(s) - len(body)
	if len(body)%4 == 1 || pad > 2 || (pad > 0 && (len(body)+pad)%4 != 0) {
		return nil, false
	}
	out, err := base64.RawStdEncoding.DecodeString(body)
	return out, err == nil
}

var phpIntPrefixRe = regexp.MustCompile(`^[ \t\n\r\x0B\x0C]*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?`)

// phpToInt is (int)$v for what a flag or cache value can hold.
func phpToInt(v any) int {
	f := 0.0
	switch x := v.(type) {
	case int64:
		return int(x)
	case float64:
		f = x
	case bool:
		if x {
			return 1
		}
	case string:
		f, _ = strconv.ParseFloat(strings.TrimLeft(phpIntPrefixRe.FindString(x), " \t\n\r\x0B\x0C"), 64)
	case *Array:
		if len(x.Values) > 0 {
			return 1
		}
	}
	switch {
	case math.IsNaN(f) || math.IsInf(f, 0):
		return 0
	case f >= math.MaxInt64:
		return math.MaxInt64
	case f <= math.MinInt64:
		return math.MinInt64
	}
	return int(f)
}

// phpToBool is (bool)$v.
func phpToBool(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != "" && x != "0"
	case *Array:
		return len(x.Values) > 0
	}
	return true
}
