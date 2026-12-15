package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildReceipt(t *testing.T) {
	subj, body := buildReceipt(7, map[string]any{"total_cents": 3000.0, "items": []any{"2 x Mug"}, "packed_by": "rust pid 1"})
	if subj != "Receipt for order #7: $30.00" || !strings.Contains(body, "2 x Mug") || !strings.Contains(body, "Packed by rust pid 1") {
		t.Fatalf("%q / %q", subj, body)
	}
}

func TestRecordStepReplacesItself(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE order_steps (order_id INT, key TEXT, lane TEXT, title TEXT, status TEXT, at_ms REAL, ms REAL, data TEXT, UNIQUE(order_id, key))`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, st := range []string{"failed", "ok"} {
		if err := recordStep(ctx, db, 1, "receipt", "t", st, msNow(), map[string]any{"x": 1}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	var st string
	db.QueryRow(`SELECT COUNT(*), MAX(status) FROM order_steps`).Scan(&n, &st)
	if n != 1 || st != "ok" {
		t.Fatalf("%d %s", n, st)
	}
}
