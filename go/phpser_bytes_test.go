package laneshift

import (
	"math"
	"testing"
)

// The exact bytes of every case phpWrite formats by hand.
func TestPHPSerializeBytes(t *testing.T) {
	got, err := PHPSerialize([]any{-5, int32(6), int64(math.MinInt64), uint(7), uint32(8), uint64(math.MaxUint64), "h\u00e9\"", []byte("\x00%d"),
		map[string]any{"b": nil, "a": true}, &Array{Keys: []any{int64(3)}, Values: []any{"x"}},
		&Object{Class: "Foo", Props: &Array{Keys: []any{"p"}, Values: []any{1}}}, (*Array)(nil)})
	want := "a:12:{i:0;i:-5;i:1;i:6;i:2;i:-9223372036854775808;i:3;i:7;i:4;i:8;i:5;i:18446744073709551615;" +
		"i:6;s:4:\"h\u00e9\"\";i:7;s:3:\"\x00%d\";i:8;a:2:{s:1:\"a\";b:1;s:1:\"b\";N;}i:9;a:1:{i:3;s:1:\"x\";}" +
		"i:10;O:3:\"Foo\":1:{s:1:\"p\";i:1;}i:11;a:0:{}}"
	if err != nil || string(got) != want {
		t.Fatalf("%v\n got %q\nwant %q", err, got, want)
	}
}
