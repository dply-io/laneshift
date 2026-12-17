// laneshift-proxy: route-map reverse proxy with shadow requests.
package main

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

// watchConfig reloads path when its content changes (polling) or on SIGHUP.
// An invalid new config is logged and the previous one is kept.
func watchConfig(ctx context.Context, p *Proxy, path, php string, every time.Duration, hup <-chan os.Signal) {
	last := p.cfg.Load().hash
	reload := func() {
		data, err := os.ReadFile(path)
		if err != nil {
			return // transient (e.g. mid-rename); retry next tick
		}
		if sha256.Sum256(data) == last {
			return
		}
		c, err := ParseConfig(data, php)
		last = sha256.Sum256(data)
		if err != nil {
			p.logf("config reload rejected, keeping previous: %v", err)
			return
		}
		if err := p.checkFallback(c, 0); err != nil {
			p.logf("config reload rejected, keeping previous: %v", err)
			return
		}
		p.SetConfig(c)
		p.logf("config reloaded: %d routes", len(c.Routes))
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			reload()
		case <-hup:
			reload()
		}
	}
}

// listenOn binds addr before anything claims to be listening, and says what to change when it cannot.
func listenOn(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("laneshift-proxy cannot listen on %s: %v\nAnother process may already use that address. Pick a free one with -listen host:port (under `php artisan laneshift:dev`, set LANESHIFT_LISTEN in .env)", addr, err)
	}
	return ln, nil
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "address to listen on")
	cfgPath := flag.String("config", "storage/laneshift/config.json", "path to exported route map")
	php := flag.String("php", "http://127.0.0.1:8000", "PHP lane URL (used if config has no lanes.php)")
	every := flag.Duration("reload-interval", time.Second, "config change poll interval")
	redisURL := flag.String("redis", os.Getenv("REDIS_URL"), "Redis URL for the edge rate limit (default $REDIS_URL, on the exported cache database; else rate_limit.redis in the config)")
	prefix := flag.String("cache-prefix", "", "Laravel CACHE_PREFIX, without the Redis prefix (default $CACHE_PREFIX, else rate_limit.prefix, else the exported cache.prefix)")
	consoleToken := flag.String("console-token", os.Getenv("LANESHIFT_CONSOLE_TOKEN"), "bearer token for /__laneshift/console (default $LANESHIFT_CONSOLE_TOKEN, else console.token in the config; empty = closed unless --console-local)")
	consoleLocal := flag.Bool("console-local", os.Getenv("LANESHIFT_CONSOLE_LOCAL") == "1", "without a token, let local requests into the console (default: $LANESHIFT_CONSOLE_LOCAL=1; laneshift:dev sets it)")
	accessLog := flag.String("access-log", "-", `JSON access log: "-" stdout, "off", or a file path`)
	to := DefaultTimeouts()
	flag.DurationVar(&to.Dial, "dial-timeout", to.Dial, "connect timeout to a lane")
	flag.DurationVar(&to.ResponseHeader, "header-timeout", to.ResponseHeader, "max wait for a lane's response headers (0 = none)")
	flag.DurationVar(&to.Handshake, "ws-handshake-timeout", to.Handshake, "max wait for a lane to answer a WebSocket/Upgrade (0 = none)")
	flag.DurationVar(&to.StreamIdle, "stream-idle-timeout", to.StreamIdle, "close SSE streams and WebSockets silent for this long (0 = never)")
	force := flag.Bool("force", false, "start (and accept reloads) even when the fallback lane is not healthy")
	flag.Parse()

	cfg, err := LoadConfig(*cfgPath, *php)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	p := NewProxy(cfg)
	p.SetTimeouts(to)
	p.RedisURL = *redisURL
	p.ConsoleToken = *consoleToken
	p.ConsoleLocal = *consoleLocal
	if *prefix != "" {
		p.CachePrefix = prefix
	} else if v, ok := os.LookupEnv("CACHE_PREFIX"); ok {
		p.CachePrefix = &v
	}
	if v, ok := os.LookupEnv("REDIS_PREFIX"); ok {
		p.RedisPrefix = &v
	}
	p.Force = *force
	if p.DownFile = os.Getenv("LANESHIFT_DOWN_FILE"); p.DownFile == "" { // storage/laneshift/config.json -> storage/framework/down
		p.DownFile = filepath.Join(filepath.Dir(filepath.Dir(*cfgPath)), "framework", "down")
	}
	if err := p.checkFallback(cfg, fallbackStartupWait); err != nil {
		log.Fatalf("%v", err)
	}
	al, err := OpenAccessLog(*accessLog)
	if err != nil {
		log.Fatalf("access log: %v", err)
	}
	defer al.Close()
	p.AccessLog = al
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	p.SetBaseContext(ctx)
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go watchConfig(ctx, p, *cfgPath, *php, *every, hup)

	srv := &http.Server{Addr: *listen, Handler: p, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		sh, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		_ = srv.Shutdown(sh)
		p.wg.Wait()
	}()
	ln, err := listenOn(*listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("laneshift-proxy listening on %s (%d routes)", ln.Addr(), len(cfg.Routes))
	if err := srv.Serve(ln); err != http.ErrServerClosed {
		log.Fatal(err)
	}
	<-drained // requests still in flight log their line before the deferred Close flushes
}
