package laneshift

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Cache reads and writes the same Redis keys and value format as Laravel's
// redis cache store: key `<prefix><key>`, PHP-serialized values, with plain
// numbers stored unserialized.
type Cache struct {
	rdb    redis.Cmdable
	locks  redis.Cmdable // Laravel's lock_connection, not necessarily the cache's
	Prefix string
}

// NewCache returns a cache using the given key prefix, in full: go-redis adds none, so it is Laravel's Redis
// prefix followed by the cache prefix (e.g. "laravel-database-laravel-cache-").
func NewCache(rdb redis.Cmdable, prefix string) *Cache {
	return &Cache{rdb: rdb, locks: rdb, Prefix: prefix}
}

// NewCacheFromConfig uses cfg.Redis.Prefix + cfg.Cache.Prefix and the exported cache and lock databases.
func NewCacheFromConfig(rdb redis.Cmdable, cfg *Config) *Cache {
	c := NewCache(redisFor(rdb, cfg.Redis.CacheDB), cfg.Redis.Prefix+cfg.Cache.Prefix)
	lockDB := cfg.Redis.LockDB
	if lockDB == nil {
		lockDB = cfg.Redis.DefaultDB
	}
	c.locks = redisFor(rdb, lockDB)
	return c
}

// isNumeric is PHP's is_numeric && is_finite on a string: what Laravel stores unserialized.
func isNumeric(s string) bool {
	// A serialized value (`s:1:..`, `N;`) is no number: say so without the regexp, every one read from the cache
	// gets here.
	if len(s) > 1 && (s[1] == ':' || s[1] == ';') || !phpNumericRe.MatchString(s) {
		return false
	}
	f, err := strconv.ParseFloat(strings.Trim(s, " \t\n\r\x0B\x0C"), 64)
	return err == nil && !math.IsInf(f, 0)
}

func encodeCacheValue(v any) (any, error) {
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(x), nil
	case float32:
		return encodeCacheValue(float64(x))
	case float64:
		if !math.IsInf(x, 0) && !math.IsNaN(x) {
			return phpFloat(x), nil // PHP's (string) cast, precision 14
		}
	case string:
		if isNumeric(x) { // PHP is_numeric() strings are stored raw as well
			return x, nil
		}
	}
	b, err := PHPSerialize(v)
	return string(b), err
}

func decodeCacheValue(s string) (any, error) {
	// PHP reads a raw number back as the string; give a number only when it says the same thing.
	if isNumeric(s) {
		if i, err := strconv.ParseInt(s, 10, 64); err == nil && strconv.FormatInt(i, 10) == s {
			return i, nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && strings.Contains(s, ".") && !strings.Contains(s, "E") && phpFloat(f) == s {
			return f, nil
		}
		return s, nil
	}
	return PHPUnserialize([]byte(s))
}

// Get returns the decoded value; ok is false on a miss. Strings come back as
// string, ints as int64, arrays as *Array, objects as *Object.
func (c *Cache) Get(ctx context.Context, key string) (v any, ok bool, err error) {
	s, err := c.rdb.Get(ctx, c.Prefix+key).Result()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	v, err = decodeCacheValue(s)
	return v, err == nil, err
}

// Put stores a value for ttl. As in Laravel, ttl <= 0 removes the key; use Forever to keep it.
func (c *Cache) Put(ctx context.Context, key string, value any, ttl time.Duration) error {
	if ttl <= 0 {
		return c.rdb.Del(ctx, c.Prefix+key).Err()
	}
	enc, err := encodeCacheValue(value)
	if err != nil {
		return err
	}
	secs := int64(math.Max(1, math.Floor(ttl.Seconds())))
	return c.rdb.SetEx(ctx, c.Prefix+key, enc, time.Duration(secs)*time.Second).Err()
}

// Forever stores a value without expiry (Cache::forever).
func (c *Cache) Forever(ctx context.Context, key string, value any) error {
	enc, err := encodeCacheValue(value)
	if err != nil {
		return err
	}
	return c.rdb.Set(ctx, c.Prefix+key, enc, 0).Err()
}

// Add stores a value only if the key does not exist (Cache::add) and reports
// whether it was stored. As in Laravel, ttl <= 0 stores nothing.
func (c *Cache) Add(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		return false, nil
	}
	enc, err := encodeCacheValue(value)
	if err != nil {
		return false, err
	}
	d := time.Duration(math.Max(1, math.Floor(ttl.Seconds()))) * time.Second
	return c.rdb.SetNX(ctx, c.Prefix+key, enc, d).Result()
}

// Has reports whether a key exists (Cache::has; a stored null counts as missing, like Laravel).
func (c *Cache) Has(ctx context.Context, key string) (bool, error) {
	v, ok, err := c.Get(ctx, key)
	return ok && v != nil, err
}

// Forget deletes a key and reports whether it existed.
func (c *Cache) Forget(ctx context.Context, key string) (bool, error) {
	n, err := c.rdb.Del(ctx, c.Prefix+key).Result()
	return n > 0, err
}

// Remember returns the cached value or computes, stores and returns it.
func (c *Cache) Remember(ctx context.Context, key string, ttl time.Duration, fn func() (any, error)) (any, error) {
	if v, ok, err := c.Get(ctx, key); err != nil {
		return nil, err
	} else if ok {
		return v, nil
	}
	v, err := fn()
	if err != nil {
		return nil, err
	}
	if err := c.Put(ctx, key, v, ttl); err != nil {
		return nil, err
	}
	// Return what a later Get would return (normalizes ints etc).
	if enc, err := encodeCacheValue(v); err == nil {
		if d, err := decodeCacheValue(enc.(string)); err == nil {
			return d, nil
		}
	}
	return v, nil
}

// Increment atomically adds n to an integer key (Cache::increment).
func (c *Cache) Increment(ctx context.Context, key string, n int64) (int64, error) {
	return c.rdb.IncrBy(ctx, c.Prefix+key, n).Result()
}

const releaseLua = `if redis.call("get",KEYS[1]) == ARGV[1] then return redis.call("del",KEYS[1]) else return 0 end`

const refreshLua = `if redis.call("get",KEYS[1]) == ARGV[1] then
  if tonumber(ARGV[2]) > 0 then return redis.call("expire",KEYS[1],ARGV[2]) else return redis.call("persist",KEYS[1]) end
else return 0 end`

// Lock is a Laravel-compatible Redis lock (Cache::lock): `SET key owner EX ttl NX`,
// released by a compare-and-delete script so only the owner can release it.
type Lock struct {
	rdb   redis.Cmdable
	name  string // fully prefixed
	ttl   time.Duration
	owner string
}

// Lock creates a lock handle. A ttl <= 0 never expires. Pass an owner to
// restore a lock acquired elsewhere (e.g. by PHP); "" generates one.
func (c *Cache) Lock(name string, ttl time.Duration, owner ...string) *Lock {
	o := ""
	if len(owner) > 0 {
		o = owner[0]
	}
	if o == "" {
		o = randomString(16)
	}
	return &Lock{rdb: c.locks, name: c.Prefix + name, ttl: ttl, owner: o}
}

// Owner returns the owner token stored in Redis.
func (l *Lock) Owner() string { return l.owner }

// Acquire tries once; it returns false if somebody else holds the lock.
func (l *Lock) Acquire(ctx context.Context) (bool, error) {
	if l.ttl > 0 {
		secs := time.Duration(math.Max(1, math.Floor(l.ttl.Seconds()))) * time.Second
		return l.rdb.SetNX(ctx, l.name, l.owner, secs).Result()
	}
	return l.rdb.SetNX(ctx, l.name, l.owner, 0).Result()
}

// Block retries Acquire every 250ms until wait elapses.
func (l *Lock) Block(ctx context.Context, wait time.Duration) (bool, error) {
	deadline := time.Now().Add(wait)
	for {
		ok, err := l.Acquire(ctx)
		if ok || err != nil {
			return ok, err
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Release deletes the lock only if we still own it.
func (l *Lock) Release(ctx context.Context) (bool, error) {
	n, err := l.rdb.Eval(ctx, releaseLua, []string{l.name}, l.owner).Int()
	return n > 0, err
}

// Refresh re-arms the ttl if we still own the lock (ttl<=0 uses the lock's ttl).
func (l *Lock) Refresh(ctx context.Context, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		ttl = l.ttl
	}
	n, err := l.rdb.Eval(ctx, refreshLua, []string{l.name}, l.owner, int64(ttl.Seconds())).Int()
	return n > 0, err
}

// ForceRelease deletes the lock regardless of owner.
func (l *Lock) ForceRelease(ctx context.Context) error {
	return l.rdb.Del(ctx, l.name).Err()
}

// WithLock runs fn while holding the lock; returns acquired=false (fn not run) when busy.
func (c *Cache) WithLock(ctx context.Context, name string, ttl time.Duration, fn func() error) (acquired bool, err error) {
	l := c.Lock(name, ttl)
	ok, err := l.Acquire(ctx)
	if err != nil || !ok {
		return false, err
	}
	defer l.Release(context.WithoutCancel(ctx))
	return true, fn()
}

const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = alnum[int(b[i])%len(alnum)]
	}
	return string(b)
}
