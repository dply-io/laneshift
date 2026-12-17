package laneshift

// `same`, `different` and `confirmed` compare with PHP's ===, where two arrays are identical only with the same
// keys in the same order. A Go map has no order, so these rules read the request's JSON again, keeping it.

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type phpPair struct {
	key string
	val any
}

// orderedJSON is raw as PHP would hold it: every array and object is a list of pairs in order.
func orderedJSON(dec *json.Decoder) any {
	tok, err := dec.Token()
	if err != nil {
		return nil
	}
	open, isDelim := tok.(json.Delim)
	if !isDelim {
		return normalizeInput(tok)
	}
	out := []phpPair{}
	at := map[string]int{}
	for dec.More() {
		key := strconv.Itoa(len(out))
		if open == '{' {
			k, _ := dec.Token()
			key, _ = k.(string)
		}
		val := orderedJSON(dec)
		if i, seen := at[key]; seen { // a repeated key: the last value, in the first one's place
			out[i].val = val
			continue
		}
		at[key] = len(out)
		out = append(out, phpPair{key, val})
	}
	dec.Token() // the closing delimiter
	return out
}

// identical is `value === other`, where value and other are what the fields attr and name hold.
func (v *Validator) identical(attr, name string, value, other any) bool {
	if !strictEqual(value, other) {
		// {"0":"a"} and ["a"] are one PHP array, which only the ordered reading shows
		if v.raw == nil || !isContainer(value) || !isContainer(other) {
			return false
		}
	}
	if v.raw == nil || !isContainer(value) {
		return true
	}
	if v.ordered == nil {
		dec := json.NewDecoder(bytes.NewReader(v.raw))
		dec.UseNumber()
		v.ordered = orderedJSON(dec)
	}
	a, okA := orderedPath(v.ordered, attr)
	b, okB := orderedPath(v.ordered, name)
	return okA && okB && reflect.DeepEqual(a, b)
}

func isContainer(v any) bool {
	switch v.(type) {
	case []any, map[string]any:
		return true
	}
	return false
}

// orderedPath is getPath over the ordered reading.
func orderedPath(data any, path string) (any, bool) {
	for _, seg := range strings.Split(path, ".") {
		pairs, ok := data.([]phpPair)
		if !ok {
			return nil, false
		}
		i := slices.IndexFunc(pairs, func(p phpPair) bool { return p.key == seg })
		if i < 0 {
			return nil, false
		}
		data = pairs[i].val
	}
	return data, true
}
