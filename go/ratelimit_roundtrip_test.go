package laneshift

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

type tripCounter struct{ n *int }

func (tripCounter) DialHook(next redis.DialHook) redis.DialHook { return next }
func (c tripCounter) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error { *c.n++; return next(ctx, cmd) }
}
func (c tripCounter) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error { *c.n++; return next(ctx, cmds) }
}

func TestRateLimiterHitIsOneRoundTrip(t *testing.T) {
	flush(t)
	rdb := redis.NewClient(testRDB.Options())
	defer rdb.Close()
	ctx := context.Background()
	trips := 0
	rdb.AddHook(tripCounter{&trips})
	l := NewRateLimiter(NewCache(rdb, "trip_"))
	l.Hit(ctx, "warm", time.Minute) // opens the pooled connection: its handshake is not what is counted
	for want := int64(1); want <= 2; want++ {
		trips = 0
		n, err := l.Hit(ctx, "k", 90*time.Second)
		if err != nil || n != want || trips != 1 {
			t.Fatalf("hit %d: n=%d trips=%d err=%v", want, n, trips, err)
		}
	}
	for _, key := range []string{"trip_k", "trip_k:timer"} {
		if ttl := testRDB.TTL(ctx, key).Val(); ttl < 80*time.Second || ttl > 90*time.Second {
			t.Errorf("%s ttl %v", key, ttl)
		}
	}
}
