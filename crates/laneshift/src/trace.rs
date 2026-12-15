//! Cross-lane tracing: `X-Laneshift-Request-Id` + W3C `traceparent` propagation, one structured JSON log line
//! per event (always carrying the request id), and optional OTLP/HTTP-JSON span export.
//!
//! Export is on when `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` (full URL) or `OTEL_EXPORTER_OTLP_ENDPOINT`
//! (`/v1/traces` is appended) is set. `http://` and `https://` work; `OTEL_EXPORTER_OTLP_HEADERS` (`k=v,k=v`) adds request headers.
use crate::{Error, Result};
use http::{HeaderMap, HeaderName, HeaderValue};
use serde_json::{json, Value};
use std::{collections::VecDeque, sync::{Mutex, OnceLock}};

pub const REQUEST_ID: &str = "x-laneshift-request-id";
pub const TRACEPARENT: &str = "traceparent";

#[derive(Debug, Clone, PartialEq)]
pub struct TraceContext {
    pub request_id: String,
    pub trace_id: String,
    /// This lane's span for the request.
    pub span_id: String,
    /// The caller's span (from the incoming `traceparent`), if there was a valid one.
    pub parent_span_id: Option<String>,
    /// W3C trace-flags byte; bit 0 = sampled. Kept from the caller, sampled by default for a new trace.
    pub flags: u8,
}

fn hex_id(bytes: usize) -> String {
    loop {
        let s: String = (0..bytes).map(|_| format!("{:02x}", rand::random::<u8>())).collect();
        if s.bytes().any(|b| b != b'0') {
            return s;
        }
    }
}

fn is_hex(s: &str, len: usize) -> bool {
    s.len() == len && s.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
}

/// Parse `00-<trace 32hex>-<span 16hex>-<flags 2hex>`; anything malformed counts as absent.
pub fn parse_traceparent(v: &str) -> Option<(String, String, u8)> {
    let p: Vec<&str> = v.trim().splitn(5, '-').collect();
    if p.len() < 4 {
        return None;
    }
    let (ver, trace, span, flags) = (p[0], p[1], p[2], p[3]);
    // version 00 has exactly four fields; later versions may append more.
    if !is_hex(ver, 2) || ver == "ff" || (ver == "00" && p.len() != 4) || !is_hex(trace, 32) || !is_hex(span, 16) || !is_hex(flags, 2) {
        return None;
    }
    if trace.bytes().all(|b| b == b'0') || span.bytes().all(|b| b == b'0') {
        return None;
    }
    Some((trace.into(), span.into(), u8::from_str_radix(flags, 16).ok()?))
}

impl TraceContext {
    /// Adopt the caller's request id / trace, or start new ones. Always mints a fresh span id for this lane.
    pub fn from_headers(h: &HeaderMap) -> Self {
        let request_id = h
            .get(REQUEST_ID)
            .and_then(|v| v.to_str().ok())
            .map(str::trim)
            .filter(|v| !v.is_empty() && v.len() <= 128 && v.bytes().all(|b| b.is_ascii_graphic()))
            .map(String::from)
            .unwrap_or_else(|| uuid::Uuid::new_v4().to_string());
        match h.get(TRACEPARENT).and_then(|v| v.to_str().ok()).and_then(parse_traceparent) {
            Some((trace_id, parent, flags)) => Self { request_id, trace_id, span_id: hex_id(8), parent_span_id: Some(parent), flags },
            None => Self { request_id, trace_id: hex_id(16), span_id: hex_id(8), parent_span_id: None, flags: 1 },
        }
    }

    /// `traceparent` naming this lane's span as the parent for whatever it calls next.
    pub fn traceparent(&self) -> String {
        format!("00-{}-{}-{:02x}", self.trace_id, self.span_id, self.flags)
    }

    /// Headers to put on an outgoing request (to another lane, or back to PHP).
    pub fn inject(&self, h: &mut HeaderMap) {
        h.insert(HeaderName::from_static(REQUEST_ID), HeaderValue::from_str(&self.request_id).unwrap());
        h.insert(HeaderName::from_static(TRACEPARENT), HeaderValue::from_str(&self.traceparent()).unwrap());
    }

    /// Same trace and request id, new span whose parent is this one (for an outgoing call).
    pub fn child(&self) -> Self {
        Self { span_id: hex_id(8), parent_span_id: Some(self.span_id.clone()), ..self.clone() }
    }
}

const RING: usize = 200;
static RECENT: Mutex<VecDeque<Value>> = Mutex::new(VecDeque::new());

/// A structured log record carrying the request id and trace ids.
pub fn record(level: &str, ctx: &TraceContext, msg: &str, fields: Value) -> Value {
    let mut r = json!({
        "ts": chrono::Utc::now().to_rfc3339_opts(chrono::SecondsFormat::Millis, true),
        "level": level, "lane": crate::LANE, "msg": msg,
        "request_id": ctx.request_id, "trace_id": ctx.trace_id, "span_id": ctx.span_id,
    });
    if let (Some(o), Some(f)) = (r.as_object_mut(), fields.as_object()) {
        for (k, v) in f {
            o.entry(k.clone()).or_insert(v.clone());
        }
    }
    r
}

/// Print one JSON line to stdout and keep it in the in-memory ring ([`recent_logs`]).
pub fn log(level: &str, ctx: &TraceContext, msg: &str, fields: Value) -> Value {
    let r = record(level, ctx, msg, fields);
    println!("{r}");
    let mut q = RECENT.lock().unwrap();
    if q.len() == RING {
        q.pop_front();
    }
    q.push_back(r.clone());
    r
}

/// Newest-last log records, optionally only those of one request id.
pub fn recent_logs(request_id: Option<&str>) -> Vec<Value> {
    RECENT.lock().unwrap().iter().filter(|r| request_id.is_none_or(|id| r["request_id"] == id)).cloned().collect()
}

#[derive(Debug, Clone)]
pub struct Span {
    pub ctx: TraceContext,
    pub name: String,
    pub start_ns: u128,
    pub end_ns: u128,
    pub attrs: Vec<(String, String)>,
    pub error: bool,
}

pub fn now_ns() -> u128 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map_or(0, |d| d.as_nanos())
}

/// OTLP/HTTP JSON `ExportTraceServiceRequest`. Trace/span ids are hex strings, per the OTLP JSON mapping.
pub fn otlp_body(service: &str, spans: &[Span]) -> Value {
    let kv = |k: &str, v: &str| json!({"key": k, "value": {"stringValue": v}});
    let spans: Vec<Value> = spans
        .iter()
        .map(|s| {
            let mut attrs: Vec<Value> = s.attrs.iter().map(|(k, v)| kv(k, v)).collect();
            attrs.push(kv("laneshift.request_id", &s.ctx.request_id));
            let mut o = json!({
                "traceId": s.ctx.trace_id, "spanId": s.ctx.span_id, "name": s.name, "kind": 2,
                "startTimeUnixNano": s.start_ns.to_string(), "endTimeUnixNano": s.end_ns.to_string(),
                "attributes": attrs, "status": {"code": if s.error { 2 } else { 1 }},
            });
            if let Some(p) = &s.ctx.parent_span_id {
                o["parentSpanId"] = json!(p);
            }
            o
        })
        .collect();
    json!({"resourceSpans": [{"resource": {"attributes": [kv("service.name", service)]},
        "scopeSpans": [{"scope": {"name": "laneshift"}, "spans": spans}]}]})
}

#[derive(Debug, Clone)]
pub struct Otlp {
    url: String,
    headers: Vec<(String, String)>,
    client: reqwest::Client,
    pub service: String,
}

/// `OTEL_EXPORTER_OTLP_HEADERS` style: `k=v,k=v`. Pairs without `=` are ignored; no percent-decoding (same as Go).
pub fn parse_headers(s: &str) -> Vec<(String, String)> {
    s.split(',').filter_map(|p| p.split_once('=')).map(|(k, v)| (k.trim().to_string(), v.trim().to_string())).collect()
}

impl Otlp {
    /// `None` when no endpoint env var is set; `Err` for an endpoint this exporter cannot use (not `http(s)://`).
    pub fn from_env() -> Result<Option<Self>> {
        let get = |k: &str| std::env::var(k).ok().filter(|v| !v.is_empty());
        let url = match (get("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"), get("OTEL_EXPORTER_OTLP_ENDPOINT")) {
            (Some(u), _) => u,
            (None, Some(u)) => format!("{}/v1/traces", u.trim_end_matches('/')),
            _ => return Ok(None),
        };
        let service = get("OTEL_SERVICE_NAME").unwrap_or_else(|| format!("laneshift-{}", crate::LANE));
        let headers = get("OTEL_EXPORTER_OTLP_HEADERS").map(|h| parse_headers(&h)).unwrap_or_default();
        Self::new(&url, &service).map(|o| o.with_headers(headers)).map(Some)
    }

    pub fn new(url: &str, service: &str) -> Result<Self> {
        if !(url.starts_with("http://") || url.starts_with("https://")) {
            return Err(Error::Config(format!("OTLP endpoint must be http:// or https:// (got {url})")));
        }
        let client = reqwest::Client::builder().timeout(std::time::Duration::from_secs(10)).build().map_err(|e| Error::Config(e.to_string()))?;
        Ok(Self { url: url.into(), headers: vec![], client, service: service.into() })
    }

    /// Extra request headers (an API key, say) sent with every export.
    pub fn with_headers(mut self, headers: Vec<(String, String)>) -> Self {
        self.headers = headers;
        self
    }

    /// POST the spans; resolves when the collector answered 2xx.
    pub async fn export(&self, spans: &[Span]) -> Result<()> {
        let mut rb = self.client.post(&self.url).header("content-type", "application/json").body(otlp_body(&self.service, spans).to_string());
        for (k, v) in &self.headers {
            rb = rb.header(k, v);
        }
        let status = rb.send().await.map_err(|e| Error::Config(format!("OTLP export failed: {}", e.without_url())))?.status();
        if status.is_success() { Ok(()) } else { Err(Error::Config(format!("OTLP collector answered {status:?}"))) }
    }
}

/// Paths the trace layer neither logs nor exports: the health probe plus `LANESHIFT_TRACE_SKIP_PATHS`
/// (comma-separated exact paths). Same names and rules as Go's `tracing.skip_paths`.
pub fn skip_paths() -> &'static [String] {
    static S: OnceLock<Vec<String>> = OnceLock::new();
    S.get_or_init(|| parse_skip_paths(std::env::var("LANESHIFT_TRACE_SKIP_PATHS").ok().as_deref()))
}

pub fn parse_skip_paths(extra: Option<&str>) -> Vec<String> {
    let mut v = vec!["/__laneshift/health".to_string()];
    v.extend(extra.unwrap_or("").split(',').map(str::trim).filter(|p| !p.is_empty()).map(String::from));
    v
}

impl TraceContext {
    /// W3C sampled flag (trace-flags bit 0). Only sampled spans are exported, like the Go lane.
    pub fn sampled(&self) -> bool {
        self.flags & 1 == 1
    }
}

/// Process-wide exporter from the environment, resolved once. A bad endpoint is logged once, then export stays off.
pub fn exporter() -> Option<&'static Otlp> {
    static E: OnceLock<Option<Otlp>> = OnceLock::new();
    E.get_or_init(|| match Otlp::from_env() {
        Ok(o) => o,
        Err(e) => {
            eprintln!("{}", json!({"level": "error", "lane": crate::LANE, "msg": format!("otlp disabled: {e}")}));
            None
        }
    })
    .as_ref()
}
