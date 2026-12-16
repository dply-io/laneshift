package laneshift

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestQueue(db *sql.DB) *Queue {
	return &Queue{rdb: testRDB, Prefix: "app-database-", Lane: "go", DB: db, Connection: "redis", FailedTable: "failed_jobs"}
}

func TestQueuePushFormatReadByLaravel(t *testing.T) {
	flush(t)
	ctx := context.Background()
	q := newTestQueue(nil)
	id, err := q.Push(ctx, "lanes", "ExportReport", "reports.export", map[string]any{"user": 7, "tags": []string{"a", "b"}, "ratio": 0.5}, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := testRDB.LIndex(ctx, "app-database-queues:lanes", 0).Result()
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := testRDB.LLen(ctx, "app-database-queues:lanes:notify").Result(); n != 1 {
		t.Fatalf("notify list len %d", n)
	}
	var p map[string]any
	json.Unmarshal([]byte(raw), &p)
	for _, k := range []string{"uuid", "displayName", "job", "maxTries", "data", "attempts", "id"} {
		if _, ok := p[k]; !ok {
			t.Errorf("payload missing %q", k)
		}
	}
	if p["uuid"] != id || p["attempts"] != float64(0) || p["displayName"] != "ExportReport" {
		t.Fatalf("bad payload %v", p)
	}
	data := p["data"].(map[string]any)
	if data["lane"] != "go" || data["commandName"] != `Laneshift\Bridge\RunLaneJob` {
		t.Fatalf("bad data %v", data)
	}
	// Real Laravel/PHP decodes the serialized command.
	got := php(t, map[string]any{"op": "queue_inspect", "raw": raw})
	if got["job"] != `Illuminate\Queue\CallQueuedHandler@call` || got["class"] != `Laneshift\Bridge\RunLaneJob` ||
		got["lane"] != "go" || got["handler"] != "reports.export" || got["uuid"] != id {
		t.Fatalf("laravel view: %v", got)
	}
	pl := got["payload"].(map[string]any)
	if pl["user"] != float64(7) || pl["ratio"] != 0.5 || len(pl["tags"].([]any)) != 2 {
		t.Fatalf("payload through php: %v", pl)
	}
}

func TestQueueWorkRunsGoJobAndAcks(t *testing.T) {
	flush(t)
	ctx := context.Background()
	q := newTestQueue(nil)
	q.Push(ctx, "lanes", "Thumb", "thumb.make", map[string]any{"path": "/a.png"}, 0)
	var seen *Job
	did, err := q.WorkOnce(ctx, "lanes", func(ctx context.Context, j *Job) error { seen = j; return nil })
	if err != nil || !did {
		t.Fatal(did, err)
	}
	var args struct{ Path string }
	seen.Decode(&args)
	if seen.Handler != "thumb.make" || args.Path != "/a.png" || seen.Attempts != 1 || seen.DisplayName != "Thumb" {
		t.Fatalf("job %+v %+v", seen, args)
	}
	if n, _ := q.Size(ctx, "lanes"); n != 0 {
		t.Fatalf("job not deleted, size %d", n)
	}
	if did, _ := q.WorkOnce(ctx, "lanes", nil); did {
		t.Fatal("empty queue reported work")
	}
}

func TestQueueConsumesJobDispatchedByRealLaravel(t *testing.T) {
	flush(t)
	ctx := context.Background()
	q := newTestQueue(nil)
	php(t, map[string]any{"op": "queue_push", "redis_url": testRedisURL, "redis_prefix": "app-database-",
		"queue": "lanes", "lane": "go", "handler": "invoice.pdf", "payload": map[string]any{"invoice": 1001}})
	raw, _ := testRDB.LIndex(ctx, "app-database-queues:lanes", 0).Result()
	var p map[string]any
	json.Unmarshal([]byte(raw), &p)
	if p["job"] != `Illuminate\Queue\CallQueuedHandler@call` || p["attempts"] != float64(0) {
		t.Fatalf("laravel payload %v", p)
	}
	var got *Job
	did, err := q.WorkOnce(ctx, "lanes", func(_ context.Context, j *Job) error { got = j; return nil })
	if !did || err != nil || got.Handler != "invoice.pdf" || got.UUID != p["uuid"] {
		t.Fatal(did, err, got)
	}
	var args struct{ Invoice int }
	got.Decode(&args)
	if args.Invoice != 1001 {
		t.Fatalf("args %s", got.Args)
	}
	if n, _ := q.Size(ctx, "lanes"); n != 0 {
		t.Fatal("not acked")
	}
}

func TestQueueLeavesOtherLanesJobsAlone(t *testing.T) {
	flush(t)
	ctx := context.Background()
	q := newTestQueue(nil)
	q.PushTo(ctx, "mixed", "rust", "RustJob", "r.h", map[string]any{"a": 1}, 0)
	raw, _ := testRDB.LIndex(ctx, "app-database-queues:mixed", 0).Result()
	if did, _ := q.WorkOnce(ctx, "mixed", func(context.Context, *Job) error { t.Fatal("ran foreign job"); return nil }); did {
		t.Fatal("processed foreign job")
	}
	if n, _ := q.Size(ctx, "mixed"); n != 1 {
		t.Fatalf("foreign job lost, size %d", n)
	}
	back, _ := testRDB.LIndex(ctx, "app-database-queues:mixed", 0).Result()
	if back != raw {
		t.Fatal("foreign job payload mutated while bounced")
	}
	if n, _ := testRDB.ZCard(ctx, "app-database-queues:mixed:reserved").Result(); n != 0 {
		t.Fatal("bounced job still reserved")
	}
}

func TestQueueDelayedJobsMigrate(t *testing.T) {
	flush(t)
	ctx := context.Background()
	q := newTestQueue(nil)
	q.Push(ctx, "lanes", "Later", "later.h", map[string]any{}, 2*time.Second)
	if n, _ := testRDB.ZCard(ctx, "app-database-queues:lanes:delayed").Result(); n != 1 {
		t.Fatalf("delayed %d", n)
	}
	if did, _ := q.WorkOnce(ctx, "lanes", func(context.Context, *Job) error { return nil }); did {
		t.Fatal("ran before delay")
	}
	// fast-forward: rewrite the score into the past
	m, _ := testRDB.ZRange(ctx, "app-database-queues:lanes:delayed", 0, -1).Result()
	testRDB.ZAdd(ctx, "app-database-queues:lanes:delayed", redisZ(float64(time.Now().Unix()-1), m[0]))
	if did, err := q.WorkOnce(ctx, "lanes", func(context.Context, *Job) error { return nil }); !did || err != nil {
		t.Fatal(did, err)
	}
}

func TestQueueRetryThenFailedJobs(t *testing.T) {
	flush(t)
	ctx := context.Background()
	db, _ := testSQLite(t)
	q := newTestQueue(db)
	q.Tries = 2
	id, _ := q.Push(ctx, "lanes", "Flaky", "flaky", map[string]any{"n": 1}, 0)
	var attempts []int
	fn := func(_ context.Context, j *Job) error {
		attempts = append(attempts, j.Attempts)
		return errors.New("boom: upstream 502")
	}
	if did, err := q.WorkOnce(ctx, "lanes", fn); !did || err != nil {
		t.Fatal(did, err)
	}
	if n, _ := testRDB.ZCard(ctx, "app-database-queues:lanes:delayed").Result(); n != 1 {
		t.Fatalf("first failure should release to delayed, got %d", n)
	}
	if n, _ := testRDB.ZCard(ctx, "app-database-queues:lanes:reserved").Result(); n != 0 {
		t.Fatal("still reserved after release")
	}
	var c int
	if db.QueryRow("select count(*) from failed_jobs").Scan(&c); c != 0 {
		t.Fatal("failed too early")
	}
	// retry now (backoff 0 => available immediately)
	if did, err := q.WorkOnce(ctx, "lanes", fn); !did || err != nil {
		t.Fatal("retry", did, err)
	}
	if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 2 {
		t.Fatalf("attempts %v", attempts)
	}
	var uuid, conn, queue, payload, exc, failedAt string
	if err := db.QueryRow("select uuid, connection, queue, payload, exception, cast(failed_at as text) from failed_jobs").Scan(&uuid, &conn, &queue, &payload, &exc, &failedAt); err != nil {
		t.Fatal(err)
	}
	if uuid != id || conn != "redis" || queue != "lanes" || !strings.Contains(exc, "502") || !strings.Contains(payload, id) {
		t.Fatalf("failed row: %s %s %s %s", uuid, conn, queue, exc)
	}
	if _, err := time.Parse("2006-01-02 15:04:05", failedAt); err != nil {
		t.Fatalf("failed_at format %q", failedAt)
	}
	if n, _ := q.Size(ctx, "lanes"); n != 0 {
		t.Fatalf("failed job left in redis: %d", n)
	}
}

func TestQueuePanicIsFailure(t *testing.T) {
	flush(t)
	ctx := context.Background()
	db, _ := testSQLite(t)
	q := newTestQueue(db)
	q.Push(ctx, "lanes", "P", "p", 1, 0)
	if did, err := q.WorkOnce(ctx, "lanes", func(context.Context, *Job) error { panic("kaput") }); !did || err != nil {
		t.Fatal(did, err)
	}
	var exc string
	if err := db.QueryRow("select exception from failed_jobs").Scan(&exc); err != nil || !strings.Contains(exc, "kaput") {
		t.Fatalf("%q %v", exc, err)
	}
}

func TestQueueWorkLoopProcessesManyAndStops(t *testing.T) {
	flush(t)
	q := newTestQueue(nil)
	q.Poll = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	for i := 0; i < 25; i++ {
		q.Push(ctx, "lanes", "N", "n", map[string]any{"i": i}, 0)
	}
	var done atomic.Int32
	finished := make(chan error, 1)
	go func() {
		finished <- q.Work(ctx, "lanes", func(context.Context, *Job) error { done.Add(1); return nil })
	}()
	deadline := time.Now().Add(5 * time.Second)
	for done.Load() < 25 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// a job pushed while the worker idles is picked up as well
	q.Push(ctx, "lanes", "N", "n", 1, 0)
	for done.Load() < 26 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if done.Load() != 26 {
		t.Fatalf("processed %d", done.Load())
	}
}

func TestQueueReservedJobReappearsAfterRetryAfter(t *testing.T) {
	flush(t)
	ctx := context.Background()
	q := newTestQueue(nil)
	q.RetryAfter = time.Second
	q.Tries = 2 // as in Laravel, a job past its tries is failed, not run again
	q.Push(ctx, "lanes", "Crash", "crash", 1, 0)
	// simulate a worker that reserved the job then died: reserve via a handler that never acks
	k := "app-database-queues:lanes"
	res, _ := testRDB.Eval(ctx, popLua, []string{k, k + ":reserved", k + ":notify"}, time.Now().Unix()-1).Result()
	if res == nil {
		t.Fatal("pop")
	}
	var seen *Job
	did, err := q.WorkOnce(ctx, "lanes", func(_ context.Context, j *Job) error { seen = j; return nil })
	if !did || err != nil || seen.Attempts != 2 {
		t.Fatalf("expected recovered job with attempts=2: %v %v %+v", did, err, seen)
	}
}
