package laneshift

import (
	"strconv"
	"testing"
)

// The shortcut in isNumeric may only rule out what ParseFloat refuses.
func TestIsNumericShortcut(t *testing.T) {
	for _, s := range []string{"", "0", "-1", "+1", ".5", "5.", "1e9", "inf", "Infinity", "-Inf", "nan", "NaN", "0x1p4", "1_000",
		"i:1;", "s:1:\"a\";", "a:0:{}", "N;", "b:1;", "d:1.5;", "n", "i", " 1", "1 ", "abc", "1:2", "1;"} {
		_, err := strconv.ParseFloat(s, 64)
		want := s != "" && err == nil && s[0] != '+' && !(len(s) > 1 && s[len(s)-1] == '.')
		if got := isNumeric(s); got != want {
			t.Errorf("isNumeric(%q) = %v, want %v", s, got, want)
		}
	}
}
