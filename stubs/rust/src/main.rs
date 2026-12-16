use std::io::{Read, Write};
use std::net::TcpListener;

fn main() {
    let port = std::env::var("PORT").unwrap_or_else(|_| "7001".into());
    let host = std::env::var("HOST").unwrap_or_else(|_| "127.0.0.1".into()); // 0.0.0.0 in a container
    let listener = TcpListener::bind(format!("{host}:{port}")).expect("bind");
    println!("rust lane listening on {host}:{port}");
    for stream in listener.incoming().flatten() {
        let mut stream = stream;
        let mut buf = [0u8; 4096];
        let n = stream.read(&mut buf).unwrap_or(0);
        let req = String::from_utf8_lossy(&buf[..n]);
        let path = req.split_whitespace().nth(1).unwrap_or("/");
        let (ctype, body) = if path == "/__laneshift/health" {
            ("application/json", r#"{"ok":true,"lane":"rust"}"#.to_string())
        } else {
            ("text/plain", format!("Hello from Rust! path={path}\n"))
        };
        let _ = write!(
            stream,
            "HTTP/1.1 200 OK\r\nContent-Type: {ctype}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
            body.len()
        );
    }
}
