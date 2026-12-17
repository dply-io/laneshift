package laneshift

import "testing"

// The shortcut in isNumeric may only rule out what PHP's is_numeric refuses: these are PHP's answers.
func TestIsNumericShortcut(t *testing.T) {
	for s, want := range map[string]bool{
		"0": true, "-1": true, "+1": true, ".5": true, "5.": true, "1e9": true, " 1": true, "1 ": true,
		"": false, "inf": false, "Infinity": false, "-Inf": false, "nan": false, "NaN": false, "0x1p4": false, "1_000": false,
		"i:1;": false, "s:1:\"a\";": false, "a:0:{}": false, "N;": false, "b:1;": false, "d:1.5;": false,
		"n": false, "i": false, "abc": false, "1:2": false, "1;": false,
	} {
		if got := isNumeric(s); got != want {
			t.Errorf("isNumeric(%q) = %v, want %v", s, got, want)
		}
	}
}
