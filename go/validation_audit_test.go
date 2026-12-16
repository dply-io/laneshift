package laneshift

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestValidationInNotInAgainstLaravel(t *testing.T) {
	cases := []vcase{}
	add := func(name, data, rules string) {
		cases = append(cases, vcase{name: name, data: data, rules: rl("a", rules)})
	}
	for _, d := range []string{`"01"`, `"1.0"`, `"1e0"`, `" 1"`, `1.0`, `true`, `"1a"`, `"x"`, `"\u000b1"`, `"1\f"`} {
		add("not_in:1 "+d, `{"a":`+d+`}`, "not_in:1")
		add("in:1 "+d, `{"a":`+d+`}`, "in:1")
	}
	for _, d := range []string{`{"k":"admin"}`, `{"k":"x"}`, `["x","admin"]`, `[["admin"]]`, `["x"]`, `[]`, `"admin"`} {
		add("not_in:admin "+d, `{"a":`+d+`}`, "not_in:admin")
		add("in:x "+d, `{"a":`+d+`}`, "in:x")
		add("array in:x "+d, `{"a":`+d+`}`, "array|in:x")
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { compareWithLaravel(t, c, "", nil) })
	}
}

// Laravel binds ints, bools and floats as strings (DatabasePresenceVerifier::prepareValue). A column declared
// without a type has no affinity in SQLite, so a number bind does not match the stored text there.
func TestValidationPresenceBindsStringsLikeLaravel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE kv (id INTEGER PRIMARY KEY, v)`,
		`INSERT INTO kv VALUES (1,'5'),(2,'1'),(3,'0')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	pv := &SQLPresence{DB: db}
	for _, c := range []vcase{
		{name: "exists int", data: `{"v":5}`, rules: rl("v", "exists:kv")},
		{name: "unique int", data: `{"v":5}`, rules: rl("v", "unique:kv")},
		{name: "exists float", data: `{"v":5.0}`, rules: rl("v", "exists:kv")},
		{name: "exists true", data: `{"v":true}`, rules: rl("v", "exists:kv")},
		{name: "exists false", data: `{"v":false}`, rules: rl("v", "exists:kv")},
		{name: "exists array", data: `{"v":[5,true]}`, rules: rl("v", "array|exists:kv")},
		{name: "unique ignore from input", data: `{"v":5,"me":5}`, rules: rl("v", "unique:kv,v,[me],v")},
		{name: "int column int", data: `{"id":1}`, rules: rl("id", "exists:kv")},
		{name: "int column string", data: `{"id":"1"}`, rules: rl("id", "exists:kv")},
		{name: "int column bool", data: `{"id":true}`, rules: rl("id", "exists:kv")},
		{name: "int column array", data: `{"id":[1,"2"]}`, rules: rl("id", "array|exists:kv")},
	} {
		t.Run(c.name, func(t *testing.T) { compareWithLaravel(t, c, path, pv) })
	}
}
