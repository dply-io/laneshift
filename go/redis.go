package laneshift

import (
	"net"

	"github.com/redis/go-redis/v9"
)

// redisFor returns rdb switched to database db: Laravel keeps sessions and the cache in different
// databases (0 and 1 by default) while a lane is given one REDIS_URL.
// ponytail: each caller that needs another database opens its own pool (three at most); share them if it shows up.
func redisFor(rdb redis.Cmdable, db *int) redis.Cmdable {
	c, ok := rdb.(*redis.Client)
	if !ok || c == nil || db == nil || c.Options().DB == *db {
		return rdb
	}
	o := *c.Options()
	o.DB = *db
	o.PushNotificationProcessor = nil // go-redis wrote c's own into its options
	return redis.NewClient(&o)
}

// NewRedis builds a go-redis client from the config (REDIS_URL, else host/port), on the database of
// Laravel's default connection when the export names it.
func (c *Config) NewRedis() (*redis.Client, error) {
	if c.Redis.URL != "" {
		o, err := redis.ParseURL(c.Redis.URL)
		if err != nil {
			return nil, err
		}
		if c.Redis.DefaultDB != nil {
			o.DB = *c.Redis.DefaultDB
		}
		return redis.NewClient(o), nil
	}
	host, port := c.Redis.Host, c.Redis.Port
	if host == "" {
		host = "127.0.0.1"
	}
	if port == "" {
		port = "6379"
	}
	db := c.Redis.DB
	if c.Redis.DefaultDB != nil {
		db = *c.Redis.DefaultDB
	}
	return redis.NewClient(&redis.Options{
		Addr:     net.JoinHostPort(host, port),
		Password: c.Redis.Password,
		DB:       db,
	}), nil
}
