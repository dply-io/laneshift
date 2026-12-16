package modelsgolden

import (
	"database/sql"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// The generated models read a SQLite database Laravel made and marshal the rows as Eloquent did.
// models.go and the files read here come from tests/ModelsGoldenTest.php.
func TestGeneratedModelsRoundTripSQLite(t *testing.T) {
	const golden = "../../../crates/laneshift/tests/golden/"
	db, err := sql.Open("sqlite", t.TempDir()+"/db.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seed, err := os.ReadFile(golden + "seed.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(seed), ";\n") {
		if strings.TrimSpace(statement) != "" {
			if _, err := db.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	rows, err := db.Query("select * from products order by id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		var p Product
		if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &p.Published, &p.Meta, &p.ReleasedOn, &p.CheckedAt, &p.DueOn, &p.Weight, &p.Secret, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	got, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(golden + "expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	if json.Unmarshal(got, &g) != nil || json.Unmarshal(want, &w) != nil || !reflect.DeepEqual(g, w) {
		t.Fatalf("lane: %s\neloquent: %s", got, want)
	}
}
