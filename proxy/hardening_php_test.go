package main

// The same against real PHP. TestLaravelRoutesNewlinePath needs LARAVEL_AUTOLOAD.

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func phpServer(t *testing.T, code string) string {
	t.Helper()
	router := filepath.Join(t.TempDir(), "router.php")
	os.WriteFile(router, []byte(code), 0o600)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command("php", "-S", addr, router)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return "http://" + addr
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("php did not start")
	return ""
}

// PHP folds `_` into `-`, so a client spelling must not replace what the proxy set.
func TestUnderscoreCannotOverrideProxyHeadersInPHP(t *testing.T) {
	php := phpServer(t, `<?php foreach (['LANESHIFT_LANE','LANESHIFT_REQUEST_ID','REAL_IP'] as $k) echo $k,'=',$_SERVER["HTTP_X_$k"] ?? '-',';';`)
	srv, _ := newProxyServer(t, ``, map[string]string{"php": php}, "", nil)
	b, _ := rawDo(t, "GET", srv.URL+"/", "", map[string]string{"X_Laneshift_Lane": "spoofed", "X_Laneshift_Request_Id": "not a valid id", "X_Real_Ip": "6.6.6.6"})
	t.Log(b)
	if strings.Contains(b, "spoofed") || strings.Contains(b, "not a valid id") || strings.Contains(b, "6.6.6.6") {
		t.Fatal("client headers won: " + b)
	}
}

// The behaviour the proxy mirrors: Laravel matches /items/{id} for a path ending in a newline.
func TestLaravelRoutesNewlinePath(t *testing.T) {
	if os.Getenv("LARAVEL_AUTOLOAD") == "" {
		t.Skip("set LARAVEL_AUTOLOAD")
	}
	php := phpServer(t, `<?php require getenv('LARAVEL_AUTOLOAD');
$c = new Illuminate\Container\Container;
$c->singleton(Illuminate\Routing\Contracts\CallableDispatcher::class, fn () => new Illuminate\Routing\CallableDispatcher($c));
$router = new Illuminate\Routing\Router(new Illuminate\Events\Dispatcher, $c);
$router->get('/items/{id}', fn ($id) => 'item '.json_encode($id));
try { echo $router->dispatch(Illuminate\Http\Request::capture())->getContent(); } catch (Throwable $e) { echo get_class($e); }`)
	b, _ := rawDo(t, "GET", php+"/items/1%0A", "", nil)
	t.Log(b)
	if !strings.HasPrefix(b, "item ") {
		t.Fatal("Laravel no longer matches it")
	}
}
