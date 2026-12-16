package laneshift

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	// Backoff before retrying a failed job when the payload has none (default 0).
	Backoff time.Duration
	// Poll is the idle sleep between empty pops (default 500ms).
	Poll time.Duration
	// Cache is Laravel's default cache store, read for queue:pause. Nil: pause is not seen.
	Cache *Cache
	// Maintenance stops the worker while the app is down, as queue:work does. Nil: never down.
	Maintenance *Maintenance
	// Force works even in maintenance mode (queue:work --force).
	Force bool
}

// NewQueue builds a lane queue from config.
func NewQueue(cfg *Config, rdb redis.Cmdable, db *sql.DB, lane string) *Queue {
	cache := NewCacheFromConfig(rdb, cfg)
	return &Queue{rdb: redisFor(rdb, cfg.Redis.DefaultDB), Prefix: cfg.Redis.Prefix, Lane: lane, DB: db,
		Connection: cfg.Queue.Connection, FailedTable: cfg.Queue.FailedTable,
		Cache: cache, Maintenance: &Maintenance{File: downFile(), Cache: cache}}
}

// downFile is LANESHIFT_DOWN_FILE, else storage/framework/down beside the exported config.
func downFile() string {
	if f := os.Getenv("LANESHIFT_DOWN_FILE"); f != "" {
		return f
	}
	p := os.Getenv("LANESHIFT_CONFIG")
	if p == "" {
		p = DefaultConfigPath
	}
	return filepath.Join(filepath.Dir(filepath.Dir(p)), "framework", "down")
}

// idle reports that no job may be taken: the app is down or the queue is paused (Worker::daemonShouldRun and
// getPausedQueues).
func (q *Queue) idle(ctx context.Context, queue string) (bool, error) {
	if q.Maintenance != nil && !q.Force {
		if down, err := q.Maintenance.exists(ctx); down || err != nil {
			return down, err
		}
	}
	if q.Cache == nil {
		return false, nil
	}
	conn := q.Connection
	if conn == "" {
		conn = "redis"
	}
	if queue == "" {
		queue = "default"
	}
	for _, key := range []string{"illuminate:queues:paused", "illuminate:queue:paused:" + conn + ":" + queue} {
		v, _, err := q.Cache.Get(ctx, key)
		if err != nil || phpToBool(v) {
			return err == nil, err
		}
	}
	return false, nil
}

// attemptsLeft is how Laravel decides between trying a job and failing it: retryUntil when set, else maxTries
// (0: unlimited). after is the check made once an attempt has failed.
func (q *Queue) attemptsLeft(p *rawPayload, after bool) bool {
	if p.RetryUntil != nil && *p.RetryUntil != 0 {
		if after {
			return time.Now().Unix() < int64(*p.RetryUntil)
		}
		return time.Now().Unix() <= int64(*p.RetryUntil)
	}
	max := q.Tries
	if max == 0 {
		max = 1
	}
	if p.MaxTries != nil {
		max = *p.MaxTries
	}
	if after {
		return max <= 0 || p.Attempts < max
	}
	return max == 0 || p.Attempts <= max
}

// backoff is Worker::calculateBackoff: the payload's "10,20,30" (or else its delay) by attempt, the last repeating.
func (q *Queue) backoff(p *rawPayload) time.Duration {
	v := p.Backoff
	if v == nil {
		v = p.Delay
	}
	if v == nil {
		return q.Backoff
	}
	s, ok := v.(string)
	if !ok {
		return time.Duration(phpToInt(v)) * time.Second
	}
	steps := strings.Split(s, ",")
	i := p.Attempts - 1
	if i < 0 || i >= len(steps) {
		i = len(steps) - 1
	}
	return time.Duration(phpToInt(steps[i])) * time.Second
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
	php, err := phpFromJSONBytes(args)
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
			// The pop script re-encodes the payload with cjson ([] becomes {}, big integers lose
			// digits); a string comes through byte for byte.
			"argsJson": string(args),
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
	Backoff     any    `json:"backoff"` // "30" or "10,20" from PHP
	Delay       any    `json:"delay"`
	// cjson may write a timestamp back as 1.8e+09
	RetryUntil *float64 `json:"retryUntil"`
	Data       struct {
		Lane     string          `json:"lane"`
		Handler  string          `json:"handler"`
		Args     json.RawMessage `json:"args"`
		ArgsJSON string          `json:"argsJson"`
		Command  string          `json:"command"`
	} `json:"data"`
}

// resolve fills lane/handler/args from the serialized RunLaneJob command when
// the payload was dispatched by PHP (which only carries them inside `command`).
func (p *rawPayload) resolve() {
	if p.Data.ArgsJSON != "" {
		p.Data.Args = json.RawMessage(p.Data.ArgsJSON)
	}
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
	if idle, err := q.idle(ctx, queue); idle || err != nil {
		return false, err
	}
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
	var runErr error
	ran := q.attemptsLeft(&p, false)
	if ran {
		runErr = runSafely(ctx, fn, job)
	} else {
		runErr = errors.New("MaxAttemptsExceededException: job has been attempted too many times")
	}
	if runErr == nil {
		return true, q.rdb.ZRem(ctx, k+":reserved", reserved).Err()
	}
	if ran && q.attemptsLeft(&p, true) {
		err := q.rdb.Eval(ctx, releaseQueueLua, []string{k + ":delayed", k + ":reserved"},
			reserved, time.Now().Add(q.backoff(&p)).Unix()).Err()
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

// phpFromJSONBytes is json_decode($s, true) as values PHPSerialize accepts: objects become arrays
// that keep their key order, with canonical integer keys turned into ints.
func phpFromJSONBytes(b []byte) (any, error) {
	dec := json.NewDecoder(bytesReader(b))
	dec.UseNumber()
	return phpFromTokens(dec)
}

func phpFromTokens(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Number:
		if i, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			return i, nil
		}
		return strconv.ParseFloat(x.String(), 64)
	case json.Delim:
		a, at := &Array{}, map[any]int{}
		for dec.More() {
			var key any = int64(len(a.Keys))
			if x == '{' {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				s, _ := k.(string)
				key = s
				if i, err := strconv.ParseInt(s, 10, 64); err == nil && strconv.FormatInt(i, 10) == s {
					key = i
				}
			}
			v, err := phpFromTokens(dec)
			if err != nil {
				return nil, err
			}
			if i, dup := at[key]; dup { // the last value wins, in the first one's place
				a.Values[i] = v
				continue
			}
			at[key] = len(a.Keys)
			a.Keys, a.Values = append(a.Keys, key), append(a.Values, v)
		}
		_, err := dec.Token() // the closing delimiter
		return a, err
	}
	return t, nil
}
