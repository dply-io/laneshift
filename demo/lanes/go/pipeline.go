package main

// Step 3 of the order pipeline (php -> rust -> GO -> php): the receipt. Go reads the cache key Rust wrote, records a
// notification in the demo mail log (a table, not a real email), broadcasts an event, and pushes order_completed
// back to PHP's default queue. Every step lands in order_steps, the trace the order page reads; a failure is recorded, not hidden.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

func msNow() float64 { return float64(time.Now().UnixMicro()) / 1000 }

// recordStep writes one row of the order's shared trace; a redelivered job replaces its own row.
func recordStep(ctx context.Context, db *sql.DB, orderID int64, key, title, status string, at float64, data map[string]any) error {
	b, _ := json.Marshal(data)
	_, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO order_steps (order_id, key, lane, title, status, at_ms, ms, data) VALUES (?,?,'go',?,?,?,?,?)`,
		orderID, key, title, status, at, msNow()-at, string(b))
	return err
}

// buildReceipt turns the summary Rust cached into the mail-log row.
func buildReceipt(orderID int64, s map[string]any) (subject, body string) {
	total, _ := s["total_cents"].(float64)
	subject = fmt.Sprintf("Receipt for order #%d: $%.2f", orderID, total/100)
	var lines []string
	if items, ok := s["items"].([]any); ok {
		for _, i := range items {
			lines = append(lines, fmt.Sprint("  ", i))
		}
	}
	by, _ := s["packed_by"].(string)
	return subject, "Thanks for your order.\n" + strings.Join(lines, "\n") + fmt.Sprintf("\nTotal: $%.2f\nPacked by %s", total/100, by)
}

func (a *app) sendReceipt(ctx context.Context, j *laneshift.Job) error {
	var p struct {
		OrderID int64 `json:"order_id"`
	}
	if err := j.Decode(&p); err != nil {
		return err
	}
	start := msNow()
	err := a.receipt(ctx, p.OrderID, start)
	if err != nil {
		_ = recordStep(ctx, a.db, p.OrderID, "receipt", "Go could not send the receipt", "failed", start, map[string]any{"error": err.Error()})
	}
	return err
}

func (a *app) receipt(ctx context.Context, id int64, start float64) error {
	var done int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM order_steps WHERE order_id = ? AND key = 'receipt' AND status = 'ok'`, id).Scan(&done); err != nil {
		return err
	}
	if done > 0 { // at-least-once queue: a redelivered job must not send the receipt twice
		return nil
	}
	key := fmt.Sprintf("order:%d:summary", id)
	v, ok, err := a.h.Cache().WithContext(ctx).Get(key)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("cache key %s is missing: Rust did not write it (or it expired)", key)
	}
	var summary map[string]any
	raw, isString := v.(string)
	if !isString {
		b, _ := json.Marshal(v)
		raw = string(b)
	}
	if err := json.Unmarshal([]byte(raw), &summary); err != nil {
		return fmt.Errorf("cache key %s is not a summary: %w", key, err)
	}
	subject, body := buildReceipt(id, summary)
	res, err := a.db.ExecContext(ctx, `INSERT INTO notifications (order_id, channel, subject, body, created_at) VALUES (?,?,?,?,?)`,
		id, "mail-log", subject, body, time.Now().UTC().Format("2006-01-02 15:04:05"))
	if err != nil {
		return err
	}
	nid, _ := res.LastInsertId()
	if err := recordStep(ctx, a.db, id, "receipt", "Go built the receipt from the cache key Rust wrote and logged the notification", "ok", start,
		map[string]any{"cache_key": key, "cache_hit": true, "packed_by": summary["packed_by"], "notification": map[string]any{"id": nid, "channel": "mail-log", "subject": subject}}); err != nil {
		return err
	}

	// The event is best effort: if the broadcast fails the step says so and the order still completes.
	evStart := msNow()
	ev := map[string]any{"channel": "demo.orders", "event": "OrderReceiptSent"}
	// demo.orders is public: the payload carries no receipt text or totals
	status, title := "ok", "Go broadcast OrderReceiptSent to browsers"
	if a.events == nil {
		status, title, ev["error"] = "failed", "Go could not broadcast the event", "no broadcast sender configured"
	} else if err := a.events(ctx, "demo.orders", "OrderReceiptSent", map[string]any{"order_id": id, "from": "go"}); err != nil {
		status, title, ev["error"] = "failed", "Go could not broadcast the event", err.Error()
	}
	job, perr := a.h.Queue().WithContext(ctx).Push("default", "order_completed", map[string]any{"order_id": id, "origin": "go", "kind": "order_pipeline"}).To("php").Do()
	if perr != nil {
		ev["push_error"] = perr.Error()
		status, title = "failed", "Go could not hand the order back to PHP"
	} else {
		ev["pushed"] = map[string]any{"queue": "default", "handler": "order_completed", "job_id": job}
	}
	if err := recordStep(ctx, a.db, id, "event", title, status, evStart, ev); err != nil {
		return err
	}
	return perr
}
