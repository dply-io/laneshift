package laneshift

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// BridgeClass is the PHP class Laravel instantiates for a lane job.
const BridgeClass = `Laneshift\Bridge\RunLaneJob`

const callQueuedHandler = `Illuminate\Queue\CallQueuedHandler@call`

// Queue speaks Laravel's Redis queue format (queues:<name>, :delayed, :reserved, :notify).
type Queue struct {
	rdb redis.Cmdable
	// Prefix is the Redis connection key prefix (database.redis.options.prefix).
	Prefix string
	// Lane is this worker's lane name ("go"); only jobs with data.lane == Lane are run.
	Lane string
	// DB receives failed_jobs rows (optional; without it failures are only returned).
	DB          *sql.DB
	Placeholder func(n int) string
	Connection  string // failed_jobs.connection, default "redis"
	FailedTable string // default "failed_jobs"
	// RetryAfter is how long a reserved job may run before it is made visible again.
	RetryAfter time.Duration
	// Tries is the max attempts when the payload has no maxTries (default 1).
	Tries int
	// Backoff before retrying a failed job (default 0).
	Backoff time.Duration
	// Poll is the idle sleep between empty pops (default 500ms).
	Poll time.Duration
}

// NewQueue builds a lane queue from config.
func NewQueue(cfg *Config, rdb redis.Cmdable, db *sql.DB, lane string) *Queue {
	return &Queue{rdb: redisFor(rdb, cfg.Redis.DefaultDB), Prefix: cfg.Redis.Prefix, Lane: lane, DB: db,
		Connection: cfg.Queue.Connection, FailedTable: cfg.Queue.FailedTable}
}

func (q *Queue) key(name string) string {
	if name == "" {
		name = "default"
	}
	return q.Prefix + "queues:" + name
}

func uuid4() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

const pushLua = `redis.call('rpush', KEYS[1], ARGV[1])
redis.call('rpush', KEYS[2], 1)`

const laterLua = `redis.call('zadd', KEYS[1], ARGV[1], ARGV[2])`

const popLua = `local job = redis.call('lpop', KEYS[1])
local reserved = false
if(job ~= false) then
    reserved = cjson.decode(job)
    reserved['attempts'] = reserved['attempts'] + 1
    reserved = cjson.encode(reserved)
    redis.call('zadd', KEYS[2], ARGV[1], reserved)
    redis.call('lpop', KEYS[3])
end
return {job, reserved}`

const releaseQueueLua = `redis.call('zrem', KEYS[2], ARGV[1])
redis.call('zadd', KEYS[1], ARGV[2], ARGV[1])
return true`

const migrateLua = `local val = redis.call('zrangebyscore', KEYS[1], '-inf', ARGV[1], 'limit', 0, ARGV[2])
if(next(val) ~= nil) then
    redis.call('zremrangebyrank', KEYS[1], 0, #val - 1)
    for i = 1, #val, 100 do
        redis.call('rpush', KEYS[2], unpack(val, i, math.min(i+99, #val)))
        for j = i, math.min(i+99, #val) do
            redis.call('rpush', KEYS[3], 1)
        end
    end
end
return val`

// bounce puts a job we do not own back at the tail of the list unchanged.
const bounceLua = `redis.call('zrem', KEYS[2], ARGV[2])
redis.call('rpush', KEYS[1], ARGV[1])
redis.call('rpush', KEYS[3], 1)
return true`

// Push enqueues a lane job. handler names the function the lane should run
// (it arrives as Job.Handler); data is JSON-encoded into Job.Args and also
// carried as a PHP array so a PHP-side RunLaneJob can inspect it. delay > 0
// puts the job on the delayed set. It returns the job uuid.
func (q *Queue) Push(ctx context.Context, queue, displayName, handler string, data any, delay time.Duration) (string, error) {
	return q.PushTo(ctx, queue, q.Lane, displayName, handler, data, delay)
}

// PushTo is Push addressed to an explicit lane ("go", "rust").
func (q *Queue) PushTo(ctx context.Context, queue, lane, displayName, handler string, data any, delay time.Duration) (string, error) {
	args, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	var generic any
	dec := json.NewDecoder(bytesReader(args))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return "", err
	}
	php, err := phpFromJSON(generic)
	if err != nil {
		return "", err
	}
	props := &Array{}
	props.Set("lane", lane)
	props.Set("handler", handler)
	props.Set("payload", php)
	command, err := PHPSerialize(&Object{Class: BridgeClass, Props: props})
	if err != nil {
		return "", err
	}
	id := uuid4()
	payload := map[string]any{
		"uuid":          id,
		"displayName":   displayName,
		"job":           callQueuedHandler,
		"maxTries":      nil,
		"maxExceptions": nil,
		"failOnTimeout": false,
		"backoff":       nil,
		"timeout":       nil,
		"retryUntil":    nil,
		"data": map[string]any{
			"commandName": BridgeClass,
			"command":     string(command),
			"lane":        lane,
			"handler":     handler,
			"args":        json.RawMessage(args),
		},
		"createdAt": time.Now().Unix(),
		"id":        randomString(32),
		"attempts":  0,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	k := q.key(queue)
	if delay > 0 {
		at := time.Now().Add(delay).Unix()
		err = q.rdb.Eval(ctx, laterLua, []string{k + ":delayed"}, at, string(raw)).Err()
	} else {
		err = q.rdb.Eval(ctx, pushLua, []string{k, k + ":notify"}, string(raw)).Err()
	}
	if err != nil && !errors.Is(err, redis.Nil) {
		return "", err
	}
	return id, nil
}

// Job is a reserved queue job addressed to this lane.
type Job struct {
	UUID        string
	ID          string
	DisplayName string
	Handler     string
	Args        json.RawMessage
	Attempts    int
	MaxTries    int // 0 when the payload specifies none
	Queue       string
	Raw         string // payload as stored in the reserved set
}

// Decode unmarshals the job arguments.
func (j *Job) Decode(v any) error { return json.Unmarshal(j.Args, v) }

// HandlerFunc runs one job; returning an error fails/retries it.
type HandlerFunc func(ctx context.Context, job *Job) error

func (q *Queue) migrate(ctx context.Context, k string) error {
	now := time.Now().Unix()
	for _, from := range []string{k + ":delayed", k + ":reserved"} {
		err := q.rdb.Eval(ctx, migrateLua, []string{from, k, k + ":notify"}, now, 100).Err()
		if err != nil && !errors.Is(err, redis.Nil) {
			return err
		}
	}
	return nil
}

type rawPayload struct {
	UUID        string `json:"uuid"`
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	MaxTries    *int   `json:"maxTries"`
	Attempts    int    `json:"attempts"`
	Data        struct {
		Lane    string          `json:"lane"`
		Handler string          `json:"handler"`
		Args    json.RawMessage `json:"args"`
		Command string          `json:"command"`
	} `json:"data"`
}

// resolve fills lane/handler/args from the serialized RunLaneJob command when
// the payload was dispatched by PHP (which only carries them inside `command`).
func (p *rawPayload) resolve() {
	if p.Data.Lane != "" || !strings.HasPrefix(p.Data.Command, "O:") {
		return
	}
	v, err := PHPUnserialize([]byte(p.Data.Command))
	if err != nil {
		return
	}
	o, ok := v.(*Object)
	if !ok || o.Class != BridgeClass {
		return
	}
	lane, _ := o.Props.Get("lane")
	handler, _ := o.Props.Get("handler")
	payload, _ := o.Props.Get("payload")
	p.Data.Lane, _ = lane.(string)
	p.Data.Handler, _ = handler.(string)
	if args, err := json.Marshal(phpToJSON(payload)); err == nil {
		p.Data.Args = args
	}
}

// phpToJSON converts decoded PHP values into JSON-marshalable ones: lists
// (0..n-1 integer keys) become slices, other arrays become objects.
func phpToJSON(v any) any {
	switch x := v.(type) {
	case *Array:
		list := true
		for i, k := range x.Keys {
			if n, ok := k.(int64); !ok || n != int64(i) {
				list = false
				break
			}
		}
		if list {
			out := make([]any, len(x.Values))
			for i, e := range x.Values {
				out[i] = phpToJSON(e)
			}
			return out
		}
		out := make(map[string]any, len(x.Keys))
		for i, k := range x.Keys {
			out[fmt.Sprint(k)] = phpToJSON(x.Values[i])
		}
		return out
	case *Object:
		return phpToJSON(x.Props)
	}
	return v
}

// WorkOnce reserves and runs at most one job. It returns false when the queue
// had nothing for this lane. Jobs addressed to other lanes (PHP jobs, other
// lanes) are put back untouched (at the tail).
func (q *Queue) WorkOnce(ctx context.Context, queue string, fn HandlerFunc) (bool, error) {
	k := q.key(queue)
	if err := q.migrate(ctx, k); err != nil {
		return false, err
	}
	retry := q.RetryAfter
	if retry <= 0 {
		retry = 90 * time.Second
	}
	res, err := q.rdb.Eval(ctx, popLua, []string{k, k + ":reserved", k + ":notify"},
		time.Now().Add(retry).Unix()).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return false, err
	}
	arr, _ := res.([]any)
	if len(arr) < 2 {
		return false, nil
	}
	orig, ok1 := arr[0].(string)
	reserved, ok2 := arr[1].(string)
	if !ok1 || !ok2 {
		return false, nil
	}
	var p rawPayload
	perr := json.Unmarshal([]byte(reserved), &p)
	if perr == nil {
		p.resolve()
	}
	if perr != nil || p.Data.Lane != q.Lane {
		// Not ours (or unparseable by us): hand it back (to the tail) for the right worker.
		err := q.rdb.Eval(ctx, bounceLua, []string{k, k + ":reserved", k + ":notify"}, orig, reserved).Err()
		if err != nil && !errors.Is(err, redis.Nil) {
			return false, err
		}
		return false, nil
	}
	job := &Job{UUID: p.UUID, ID: p.ID, DisplayName: p.DisplayName, Handler: p.Data.Handler,
		Args: p.Data.Args, Attempts: p.Attempts, Queue: queue, Raw: reserved}
	if p.MaxTries != nil {
		job.MaxTries = *p.MaxTries
	}
	runErr := runSafely(ctx, fn, job)
	if runErr == nil {
		return true, q.rdb.ZRem(ctx, k+":reserved", reserved).Err()
	}
	max := job.MaxTries
	if max == 0 {
		max = q.Tries
	}
	if max == 0 {
		max = 1
	}
	if job.Attempts < max {
		err := q.rdb.Eval(ctx, releaseQueueLua, []string{k + ":delayed", k + ":reserved"},
			reserved, time.Now().Add(q.Backoff).Unix()).Err()
		if err != nil && !errors.Is(err, redis.Nil) {
			return true, err
		}
		return true, nil
	}
	if err := q.fail(ctx, queue, reserved, runErr); err != nil {
		return true, err
	}
	return true, q.rdb.ZRem(ctx, k+":reserved", reserved).Err()
}

func runSafely(ctx context.Context, fn HandlerFunc, job *Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn(ctx, job)
}

func (q *Queue) ph(n int) string {
	if q.Placeholder != nil {
		return q.Placeholder(n)
	}
	return "?"
}

// fail records the job in failed_jobs (when a DB is configured).
func (q *Queue) fail(ctx context.Context, queue, payload string, cause error) error {
	if q.DB == nil {
		return nil
	}
	table := q.FailedTable
	if table == "" {
		table = "failed_jobs"
	}
	if !identOK(table) {
		return errors.New("laneshift: bad failed jobs table name")
	}
	conn := q.Connection
	if conn == "" {
		conn = "redis"
	}
	var p rawPayload
	_ = json.Unmarshal([]byte(payload), &p)
	if p.UUID == "" {
		p.UUID = uuid4()
	}
	stmt := fmt.Sprintf("INSERT INTO %s (uuid, connection, queue, payload, exception, failed_at) VALUES (%s, %s, %s, %s, %s, %s)",
		table, q.ph(1), q.ph(2), q.ph(3), q.ph(4), q.ph(5), q.ph(6))
	_, err := q.DB.ExecContext(ctx, stmt, p.UUID, conn, queue, payload,
		cause.Error(), time.Now().UTC().Format("2006-01-02 15:04:05"))
	return err
}

// Work processes jobs until ctx is cancelled.
func (q *Queue) Work(ctx context.Context, queue string, fn HandlerFunc) error {
	poll := q.Poll
	if poll <= 0 {
		poll = 500 * time.Millisecond
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		did, err := q.WorkOnce(ctx, queue, fn)
		if err != nil && ctx.Err() == nil {
			return err
		}
		if did {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(poll):
		}
	}
}

// Size is the number of pending + delayed + reserved jobs.
func (q *Queue) Size(ctx context.Context, queue string) (int64, error) {
	k := q.key(queue)
	a, err := q.rdb.LLen(ctx, k).Result()
	if err != nil {
		return 0, err
	}
	b, _ := q.rdb.ZCard(ctx, k+":delayed").Result()
	c, _ := q.rdb.ZCard(ctx, k+":reserved").Result()
	return a + b + c, nil
}

// phpFromJSON turns decoded JSON (UseNumber) into values PHPSerialize accepts.
func phpFromJSON(v any) (any, error) {
	switch x := v.(type) {
	case json.Number:
		if i, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			return i, nil
		}
		return strconv.ParseFloat(x.String(), 64)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			r, err := phpFromJSON(e)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			r, err := phpFromJSON(e)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	}
	return v, nil
}
