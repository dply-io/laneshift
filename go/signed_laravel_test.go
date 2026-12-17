package laneshift

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// The URLs Laravel 13.48 built and judged (tests/parity/oracle.php wrote them): Go builds the same bytes and
// gives the same verdict, without needing PHP here.
func TestSignedMatchesRecordedLaravel(t *testing.T) {
	raw, err := os.ReadFile("../tests/parity/cases/signed.json")
	if err != nil {
		t.Skip("cases are only in the repository: ", err)
	}
	var cases []struct {
		Kind, Input, URL string
		Expires          *int64
		Absolute, Valid  bool
		Ignore, Previous []string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		s, err := NewSigned("base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=", c.Previous...)
		if err != nil {
			t.Fatal(err)
		}
		s.Now = func() time.Time { return time.Unix(1_800_000_000, 0) }
		if c.Kind == "make" {
			var exp time.Time
			if c.Expires != nil {
				exp = time.Unix(*c.Expires, 0)
			}
			build := s.Make
			if !c.Absolute {
				build = s.MakeRelative
			}
			if got := build(c.Input, exp); got != c.URL {
				t.Errorf("%s:\n go:  %s\n php: %s", c.Input, got, c.URL)
			}
			continue
		}
		verify := s.Verify
		if !c.Absolute {
			verify = s.VerifyRelative
		}
		if got := verify(c.URL, c.Ignore) == nil; got != c.Valid {
			t.Errorf("verify %s: go %v, php %v", c.URL, got, c.Valid)
		}
	}
}

// PHP's parse_str and ksort corners.
func TestSignedQueryLikeParseStr(t *testing.T) {
	s, _ := NewSigned("k")
	for in, want := range map[string]string{
		"a[]=1&a=2":                "a=2",
		"a=1&a[]=2":                "a%5B0%5D=2",
		"a[b=1":                    "a_b=1",
		"a[b][c=1":                 "a%5Bb%5D=1",
		"a.b+c[x.y]=1":             "a_b_c%5Bx.y%5D=1",
		"a[b]c=1":                  "a%5Bb%5D=1",
		"[x]=1&y=2":                "y=2",
		"b[2]=1&b[]=2&b[1]=3":      "b%5B2%5D=1&b%5B3%5D=2&b%5B1%5D=3",
		"x=%zz&y=100%":             "x=%25zz&y=100%25",
		"signature=1&expires=2&z=": "z=",
	} {
		got, _, _ := strings.Cut(s.MakeRelative("/p?"+in, time.Time{}), "signature=")
		if got != "/p?"+want+"&" {
			t.Errorf("%s: %s, want /p?%s", in, got, want)
		}
	}
}
