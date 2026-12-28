use std::io::{Read, Write};
use std::net::TcpListener;

fn main() {
    let port = std::env::var("PORT").unwrap_or_else(|_| "7001".into());
    let host = std::env::var("HOST").unwrap_or_else(|_| "127.0.0.1".into()); // 0.0.0.0 in a container
    let listener = TcpListener::bind(format!("{host}:{port}")).expect("bind");
    println!("rust lane listening on {host}:{port}");
    // `php artisan down`: laneshift:dev and compose set the file; the default is for `cargo run` in lanes/rust.
    // Health stays up. No `except`, secret or cache driver here: use the laneshift crate for those.
    let down = std::env::var("LANESHIFT_DOWN_FILE").unwrap_or_else(|_| "../../storage/framework/down".into());
    for stream in listener.incoming().flatten() {
        let mut stream = stream;
        let mut buf = [0u8; 4096];
        let n = stream.read(&mut buf).unwrap_or(0);
        let req = String::from_utf8_lossy(&buf[..n]);
        let path = req.split_whitespace().nth(1).unwrap_or("/");
        let (status, ctype, body) = if path == "/__laneshift/health" {
            ("200 OK", "application/json", r#"{"ok":true,"lane":"rust"}"#.to_string())
        } else if std::path::Path::new(&down).exists() {
            ("503 Service Unavailable", "text/plain", "Service Unavailable\n".to_string())
        } else {
            ("200 OK", "text/plain", format!("Hello from Rust! path={path}\n"))
        };
        let _ = write!(
            stream,
            "HTTP/1.1 {status}\r\nContent-Type: {ctype}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
            body.len()
        );
    }
}
