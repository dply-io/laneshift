package laneshift

import "testing"

// Every ASCII byte htmlentities rewrites must take the slow path.
func TestPlainKeyMatchesEntityTable(t *testing.T) {
	for r := rune(0); r < 0x80; r++ {
		if _, encoded := htmlEntities[r]; plainKey(string(r)) == encoded {
			t.Errorf("plainKey(%q) = %v", r, !encoded)
		}
	}
}
