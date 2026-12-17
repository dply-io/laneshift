package laneshift

// The worker rules of Illuminate\Queue\Worker: backoff, retryUntil, tries, queue:pause, maintenance mode.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// pushLaravel queues a payload shaped like Laravel's createObjectPayload, with over replacing fields.
func pushLaravel(t *testing.T, over map[string]any) {
	t.Helper()
	p := map[string]any{"uuid": "u1", "id": "u1", "displayName": "x", "job": callQueuedHandler, "maxTries": nil,
		"backoff": nil, "retryUntil": nil, "attempts": 0, "data": map[string]any{"lane": "go", "handler": "h", "args": 1}}
	for k, v := range over {
		p[k] = v
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := testRDB.RPush(context.Background(), "app-database-queues:w", b).Err(); err != nil {
		t.Fatal(err)
	}
}

// failOnce works one failing job and says whether the handler ran, the release delay (-1: not released) and
// whether it went to failed_jobs.
func failOnce(t *testing.T, over map[string]any) (ran bool, delay int64, failed bool) {
	t.Helper()
	flush(t)
	ctx := context.Background()
	db, _ := testSQLite(t)
	pushLaravel(t, over)
	at := time.Now().Unix()
	if _, err := newTestQueue(db).WorkOnce(ctx, "w", func(context.Context, *Job) error { ran = true; return errors.New("no") }); err != nil {
		t.Fatal(err)
	}
	delay = -1
	if z, _ := testRDB.ZRangeWithScores(ctx, "app-database-queues:w:delayed", 0, -1).Result(); len(z) == 1 {
		delay = int64(z[0].Score) - at
	}
	var n int
	if err := db.QueryRow("select count(*) from failed_jobs").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return ran, delay, n == 1
}

func TestQueueFollowsTheJobsBackoffTriesAndRetryUntil(t *testing.T) {
	now := time.Now().Unix()
	for _, c := range []struct {
		name   string
		over   map[string]any
		ran    bool
		delay  int64
		failed bool
	}{
		{"backoff string", map[string]any{"maxTries": 3, "backoff": "30"}, true, 30, false},
		{"backoff list, second attempt", map[string]any{"maxTries": 9, "backoff": "10,20", "attempts": 1}, true, 20, false},
		{"backoff list, past its end", map[string]any{"maxTries": 9, "backoff": "10,20", "attempts": 5}, true, 20, false},
		{"no backoff: the delay", map[string]any{"maxTries": 3, "delay": 7}, true, 7, false},
		{"retryUntil, no tries", map[string]any{"retryUntil": now + 600, "attempts": 4}, true, 0, false},
		{"retryUntil beats maxTries", map[string]any{"retryUntil": now + 600, "maxTries": 1, "attempts": 4}, true, 0, false},
		{"retryUntil passed", map[string]any{"retryUntil": now - 5, "maxTries": 9}, false, -1, true},
		{"maxTries 0 is unlimited", map[string]any{"maxTries": 0, "attempts": 50}, true, 0, false},
		{"over maxTries is not run", map[string]any{"maxTries": 2, "attempts": 2}, false, -1, true},
		{"one try by default", nil, true, -1, true},
	} {
		ran, delay, failed := failOnce(t, c.over)
		if ran != c.ran || failed != c.failed || delay < c.delay-1 || delay > c.delay+1 {
			t.Errorf("%s: ran=%v delay=%d failed=%v", c.name, ran, delay, failed)
		}
	}
}

func worked(t *testing.T, q *Queue) bool {
	t.Helper()
	ran := false
	if _, err := q.WorkOnce(context.Background(), "w", func(context.Context, *Job) error { ran = true; return nil }); err != nil {
		t.Fatal(err)
	}
	return ran
}

func TestQueuePauseKeys(t *testing.T) {
	flush(t)
	ctx := context.Background()
	q := newTestQueue(nil)
	q.Cache = NewCache(testRDB, "app_cache_")
	pushLaravel(t, nil)
	for _, key := range []string{"illuminate:queue:paused:redis:w", "illuminate:queues:paused"} {
		testRDB.Set(ctx, "app_cache_"+key, "b:1;", 0)
		if worked(t, q) {
			t.Fatalf("%s: a paused queue was worked", key)
		}
		testRDB.Del(ctx, "app_cache_"+key)
	}
	if !worked(t, q) {
		t.Fatal("resumed queue not worked")
	}
}

func TestQueueWaitsDuringMaintenance(t *testing.T) {
	flush(t)
	down := filepath.Join(t.TempDir(), "down")
	q := newTestQueue(nil)
	q.Maintenance = &Maintenance{File: down}
	pushLaravel(t, nil)
	for _, body := range []string{`{"status":503}`, `{corrupt`} {
		if err := os.WriteFile(down, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if worked(t, q) {
			t.Fatalf("worked while down (%s)", body)
		}
	}
	q.Force = true
	if !worked(t, q) {
		t.Fatal("Force did not work the job")
	}
}

func TestNewQueueKnowsPauseAndMaintenance(t *testing.T) {
	q := NewQueue(&Config{}, testRDB, nil, "go")
	if q.Cache == nil || q.Maintenance == nil || q.Maintenance.File == "" {
		t.Fatalf("%+v", q)
	}
}
