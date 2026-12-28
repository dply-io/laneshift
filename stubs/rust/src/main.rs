use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};

// laneshift:features:mods (`php artisan laneshift:add <feature>` inserts one `mod feature_x;` line above this one per feature)

fn main() {
    let port = std::env::var("PORT").unwrap_or_else(|_| "7001".into());
    let host = std::env::var("HOST").unwrap_or_else(|_| "127.0.0.1".into()); // 0.0.0.0 in a container
    let listener = TcpListener::bind(format!("{host}:{port}")).expect("bind");
    println!("rust lane listening on {host}:{port}");
    // `php artisan down`: laneshift:dev and compose set the file; the default is for `cargo run` in lanes/rust.
    // Health stays up. No `except`, secret or cache driver here: use the laneshift crate for those.
    let down = std::env::var("LANESHIFT_DOWN_FILE").unwrap_or_else(|_| "../../storage/framework/down".into());
    for stream in listener.incoming().flatten() {
        handle(stream, &down);
    }
}

fn handle(mut stream: TcpStream, down: &str) {
    let mut buf = [0u8; 4096];
    let n = stream.read(&mut buf).unwrap_or(0);
    let req = String::from_utf8_lossy(&buf[..n]);
    let path = req.split_whitespace().nth(1).unwrap_or("/").split('?').next().unwrap_or("/").to_string();
    // `php artisan down`: a 503 for everything except the health check
    if path != "/__laneshift/health" && std::path::Path::new(down).exists() {
        let _ = stream.write_all(b"HTTP/1.1 503 Service Unavailable\r\nContent-Type: text/plain\r\nContent-Length: 20\r\nConnection: close\r\n\r\nService Unavailable\n");
        return;
    }
    // laneshift:features:calls (`php artisan laneshift:add <feature>` inserts one `if feature_x::serve(..) { return; }` line above this one per feature)
    let (status, ctype, body) = if path == "/__laneshift/health" {
        ("200 OK", "application/json", r#"{"ok":true,"lane":"rust"}"#.to_string())
    } else {
        ("200 OK", "text/plain", format!("Hello from Rust! path={path}\n"))
    };
    let _ = write!(
        stream,
        "HTTP/1.1 {status}\r\nContent-Type: {ctype}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
        body.len()
    );
}
