# Quick start

At the end, one URL of your app is answered by your lane.

<div data-for-app="laravel">

You need PHP 8.2+, Composer and Go (the proxy is written in Go).

</div>
<div data-for-app="rails">

You need your Rails 8.1 app, Ruby 3.2+ and Go (the proxy is written in Go).

</div>
<div data-for-app="adonis">

You need your AdonisJS 7 app with the `aes256gcm` encryption driver, Node 24+ and Go (the proxy is written in Go).

</div>
<div data-for-lane="rust">

For the lane you also need a Rust toolchain.

</div>
<div data-for-app="rails adonis">
<div data-for-lane="php">

For the lane you also need PHP.

</div>
<div data-for-lane="node">

For the lane you also need Node 24+.

</div>
</div>

## 1. Install

<div data-for-app="laravel">

No app yet? Run `composer create-project laravel/laravel shop && cd shop`. Then, in your app's folder:

```bash
composer config repositories.laneshift git https://github.com/dply-io/laneshift
composer require dply-io/laneshift:dev-main
php artisan laneshift:install
(cd vendor/dply-io/laneshift/proxy && go build -o ../../../../bin/laneshift-proxy .)
```

`laneshift:install` writes `config/laneshift.php` and a hello-world server in `lanes/rust` and `lanes/go`.

</div>
<div data-for-app="rails">

In your app's folder:

```bash
git clone https://github.com/dply-io/laneshift vendor/laneshift
(cd vendor/laneshift/proxy && go build -o laneshift-proxy .)
```

Add the gem to your `Gemfile`:

```ruby
gem "laneshift-rails", path: "vendor/laneshift/adapters/rails"
```

```bash
bundle install
bin/rails generate laneshift:install
```

</div>
<div data-for-app="adonis">

In your app's folder:

```bash
git clone https://github.com/dply-io/laneshift vendor/laneshift
(cd vendor/laneshift/proxy && go build -o laneshift-proxy .)
npm install --install-links file:vendor/laneshift/adapters/adonis/package
node ace configure laneshift-adonis
```

</div>

## 2. Send one route to the lane

<div data-for-app="laravel">

In `config/laneshift.php`, add to `routes`:

<div data-for-lane="rust">

```php
['path' => '/hello', 'lane' => 'rust'],
```

</div>
<div data-for-lane="go">

```php
['path' => '/hello', 'lane' => 'go'],
```

</div>

Under `lanes` in the same file, keep only your lane. A listed lane that is not running fails the health check.

</div>

<div data-for-app="rails">

In `config/initializers/laneshift.rb`, inside `Laneshift.configure`:

<div data-for-lane="rust">

```ruby
c.lane :rust, "http://127.0.0.1:7001"
c.route "/hello", :rust
```

</div>
<div data-for-lane="go">

```ruby
c.lane :go, "http://127.0.0.1:7002"
c.route "/hello", :go
```

</div>
<div data-for-lane="php">

```ruby
c.lane :php, "http://127.0.0.1:7003"
c.route "/hello", :php
```

</div>
<div data-for-lane="node">

```ruby
c.lane :node, "http://127.0.0.1:7004"
c.route "/hello", :node
```

</div>

Then write the route map:

```bash
bin/rails laneshift:export
```

</div>

<div data-for-app="adonis">

In `config/laneshift.ts`:

<div data-for-lane="rust">

```ts
lanes: { rust: { url: 'http://127.0.0.1:7001' } },
routes: [{ path: '/hello', lane: 'rust' }],
```

</div>
<div data-for-lane="go">

```ts
lanes: { go: { url: 'http://127.0.0.1:7002' } },
routes: [{ path: '/hello', lane: 'go' }],
```

</div>
<div data-for-lane="php">

```ts
lanes: { php: { url: 'http://127.0.0.1:7003' } },
routes: [{ path: '/hello', lane: 'php' }],
```

</div>

Then write the route map:

```bash
node ace laneshift:export-config
```

</div>

## 3. Start it

<div data-for-app="laravel">

The lane is already written. One command starts your app, the lane and the proxy:

```bash
PATH="$PWD/bin:$PATH" php artisan laneshift:dev
```

</div>

<div data-for-app="rails adonis">

Save this hello-world lane.

<div data-for-lane="rust">

```toml
# lanes/rust/Cargo.toml
[package]
name = "lane"
version = "0.1.0"
edition = "2021"

[dependencies]
```

```rust
// lanes/rust/src/main.rs
use std::io::{Read, Write};
use std::net::TcpListener;

fn main() {
    let listener = TcpListener::bind("127.0.0.1:7001").expect("bind");
    for mut stream in listener.incoming().flatten() {
        let _ = stream.read(&mut [0u8; 4096]);
        let body = "Hello from Rust!\n";
        let _ = write!(stream, "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}", body.len());
    }
}
```

```bash
cd lanes/rust && cargo run
```

</div>
<div data-for-lane="go">

```go
// lanes/go/main.go
package main

import (
	"fmt"
	"log"
	"net/http"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "Hello from Go!")
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:7002", nil))
}
```

```bash
cd lanes/go && go mod init lane && go run .
```

</div>
<div data-for-lane="php">

```php
<?php
// lanes/php/index.php
echo "Hello from PHP!\n";
```

```bash
php -S 127.0.0.1:7003 lanes/php/index.php
```

</div>
<div data-for-lane="node">

```js
// lanes/node/server.mjs
import { createServer } from 'node:http'

createServer((req, res) => res.end('Hello from Node!\n')).listen(7004, '127.0.0.1')
```

```bash
node lanes/node/server.mjs
```

</div>
</div>

<div data-for-app="rails">

In two more terminals, start your app and the proxy:

```bash
bin/rails server
```

```bash
vendor/laneshift/proxy/laneshift-proxy --config storage/laneshift/config.json
```

</div>
<div data-for-app="adonis">

In two more terminals, start your app and the proxy:

```bash
npm run dev
```

```bash
vendor/laneshift/proxy/laneshift-proxy --config tmp/laneshift/config.json
```

</div>

## Check it

The proxy listens on port 8080. Ask it for `/hello`:

```bash
curl -i http://127.0.0.1:8080/hello
```

The answer says `X-Laneshift-Lane:` with your lane's name, and `Hello from` your lane. Every other URL is still your app.

**Next:** [Read the signed-in user](/login) in the lane.
