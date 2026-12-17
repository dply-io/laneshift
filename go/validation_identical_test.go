package laneshift

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// `same`, `different` and `confirmed` are PHP's ===: key order counts, and {"0":1} is [1].
func TestIdenticalIsPHPs(t *testing.T) {
	for body, same := range map[string]bool{
		`{"f":{"a":1,"b":2},"f_confirmation":{"a":1,"b":2}}`:     true,
		`{"f":{"a":1,"b":2},"f_confirmation":{"b":2,"a":1}}`:     false,
		`{"f":[{"a":1,"b":2}],"f_confirmation":[{"b":2,"a":1}]}`: false,
		`{"f":{"0":"a"},"f_confirmation":["a"]}`:                 true,
		`{"f":{"1":"b","0":"a"},"f_confirmation":["a","b"]}`:     false,
		`{"f":[1],"f_confirmation":[1.0]}`:                       false,
		`{"f":{"a":2,"a":1},"f_confirmation":{"a":1}}`:           true,
		`{"f":{},"f_confirmation":[]}`:                           true,
	} {
		v, err := ValidatorMakeJSON([]byte(body), map[string]string{"f": "confirmed"})
		if err != nil {
			t.Fatal(err)
		}
		if got := !v.Fails(); got != same {
			t.Errorf("%s: identical %v, PHP says %v", body, got, same)
		}
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if _, got := ValidateRequest(httptest.NewRecorder(), r, map[string]string{"f": "same:f_confirmation"}, nil); got != same {
			t.Errorf("request %s: identical %v, PHP says %v", body, got, same)
		}
	}
}
