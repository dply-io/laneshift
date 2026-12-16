//! Section 29: every fixture in tests/Fixtures/inertia was produced by the real inertia-laravel
//! (scripts/inertia-fixtures.php); the Rust lane must answer the same.
mod common;
use common::*;
use laneshift::inertia::*;
use serde_json::{json, Value as J};

fn fixtures() -> Vec<J> {
    let dir = format!("{}/../../tests/Fixtures/inertia", env!("CARGO_MANIFEST_DIR"));
    let mut v: Vec<J> = std::fs::read_dir(dir)
        .unwrap()
        .map(|e| serde_json::from_slice(&std::fs::read(e.unwrap().path()).unwrap()).unwrap())
        .collect();
    v.sort_by_key(|c| c["name"].as_str().unwrap().to_string());
    assert!(v.len() >= 28);
    v
}

fn strs(v: &J) -> Vec<String> {
    v.as_array().map(|a| a.iter().map(|s| s.as_str().unwrap().to_string()).collect()).unwrap_or_default()
}

/// The spec DSL of scripts/inertia-fixtures/cases.json -> Prop.
fn prop(s: &J) -> Prop {
    let Some(kind) = s.get("$").and_then(|k| k.as_str()) else { return Prop::value(s.clone()) };
    let v = s.get("value").cloned().unwrap_or(J::Null);
    let mut p = match kind {
        "lazy" => Prop::lazy(move || v.clone()),
        "optional" => Prop::optional(move || v.clone()),
        "defer" => Prop::defer(move || v.clone(), s.get("group").and_then(|g| g.as_str()).unwrap_or("default")),
        "always" => Prop::always(v),
        "once" => Prop::once(move || v.clone()),
        "merge" => Prop::merge(v),
        "object" => Prop::object(props(&s["props"])),
        "scroll" => {
            let m = s["scroll"].clone();
            Prop::scroll(move || v.clone(), move |_| ScrollMeta {
                page_name: m["page"].as_str().unwrap().into(),
                previous: m["prev"].clone(),
                next: m["next"].clone(),
                current: m["current"].clone(),
            })
        }
        "live" => Prop::lazy(move || v.clone()),
        "rescue" => {
            let throws = s["throws"] == true;
            Prop::defer_rescue(move || if throws { Err("boom") } else { Ok(v.clone()) }, "default")
        }
        k => panic!("unknown kind {k}"),
    };
    if kind == "once" {
        if let Some(a) = s.get("as").and_then(|a| a.as_str()) {
            p = p.as_key(a);
        }
    }
    if kind == "merge" {
        if s["deep"] == true {
            p = p.deep_merge();
        }
        let pre = &s["prepend"];
        if pre == &json!(true) || pre.as_array().is_some_and(|a| !a.is_empty()) {
            p = p.prepend();
        }
        for a in s["append"].as_array().into_iter().flatten() {
            p = match a {
                J::Array(pair) => p.append(pair[0].as_str().unwrap(), pair[1].as_str()),
                a => p.append(a.as_str().unwrap(), None),
            };
        }
        for a in pre.as_array().into_iter().flatten() {
            p = p.prepend_at(a.as_str().unwrap(), None);
        }
        if let Some(m) = s.get("match_on") {
            let m = strs(m);
            p = p.match_on(&m.iter().map(String::as_str).collect::<Vec<_>>());
        }
    } else if s.get("merge").is_some() {
        p = p.merged();
    }
    if kind == "scroll" {
        if let Some(w) = s["wrapper"].as_str() {
            p = p.wrapper(w);
        }
        if let Some(g) = s["defer"].as_str() {
            p = p.deferred(g);
        }
    }
    for l in s["live"].as_array().into_iter().flatten() {
        let name = l["channel"].as_str().unwrap();
        let channel = match l["type"].as_str() {
            Some("private") => LiveChannel::private(name),
            Some("presence") => LiveChannel::presence(name),
            Some("encrypted-private") => LiveChannel::encrypted_private(name),
            _ => LiveChannel::public(name),
        };
        let events = strs(&l["on"]);
        p = p.live(channel, &events.iter().map(String::as_str).collect::<Vec<_>>());
        if let Some(t) = l["throttle"].as_u64() {
            p = p.throttle(t);
        }
    }
    p
}

fn props(m: &J) -> Props {
    m.as_object().into_iter().flatten().fold(Props::new(), |ps, (k, s)| ps.set(k, prop(s)))
}

fn state(s: &J) -> SessionState {
    let mut st = SessionState::default();
    for (bag, fields) in s["errors"].as_object().into_iter().flatten() {
        st.errors.push((bag.clone(), fields.as_object().unwrap().iter().map(|(f, m)| (f.clone(), strs(m))).collect()));
    }
    st.old = s["old"].as_object().cloned().unwrap_or_default();
    st.flash = s["flash"].as_object().cloned().unwrap_or_default();
    st.clear_history = s["clear_history"] == true;
    st
}

async fn run(c: &J, ssr_url: Option<String>) -> (InertiaResponse, InertiaRequest) {
    let r = &c["request"];
    let mut hs = http::HeaderMap::new();
    for (k, v) in r["headers"].as_object().into_iter().flatten() {
        hs.insert(http::HeaderName::from_bytes(k.as_bytes()).unwrap(), v.as_str().unwrap().parse().unwrap());
    }
    let mut req = InertiaRequest::new(r["method"].as_str().unwrap(), r["uri"].as_str().unwrap(), hs)
        .with_origin("http://localhost")
        .with_session(state(&r["session"]));
    req.route_name = Some("fx".into());
    let shared = props(&c["shared"]);
    let ls = Inertia::new(InertiaConfig {
        version: Some(c["version"].as_str().unwrap_or("").into()),
        encrypt_history: c["encrypt_history"] == true,
        preserve_big_integers: c["config"]["preserve_big_integers"] == true,
        store_previous_url: c["config"]["store_previous_url"] == true,
        ssr_url,
        share: Some(std::sync::Arc::new(move |_| shared.clone())),
        ..Default::default()
    });
    let res = match c.get("respond") {
        Some(x) if x.get("redirect").is_some() => ls.redirect(&req, &format!("http://localhost{}", x["redirect"].as_str().unwrap())),
        Some(x) if x.get("location").is_some() => ls.location(&req, x["location"].as_str().unwrap()),
        Some(_) => InertiaResponse::new(200, ""),
        None => ls.render_ssr(&req, c["component"].as_str().unwrap(), props(&c["props"])).await,
    };
    (ls.finish(&req, res), req)
}

fn page_of(html: &str) -> (J, String) {
    let (a, tag) = (html.find("<script data-page=\"app\" type=\"application/json\">").unwrap(), "<script data-page=\"app\" type=\"application/json\">");
    let b = html.find("</script>").unwrap();
    (serde_json::from_str(&html[a + tag.len()..b]).unwrap(), format!("{}@PAGE@{}", &html[..a], &html[b..]))
}

/// A one-request SSR server that answers like the fixture's and hands back the path and page it was sent.
async fn ssr_server(ssr: J) -> (String, tokio::task::JoinHandle<(String, J)>) {
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    let l = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let url = format!("http://{}", l.local_addr().unwrap());
    let task = tokio::spawn(async move {
        let (mut s, _) = l.accept().await.unwrap();
        let mut raw = vec![];
        loop {
            let mut buf = [0; 4096];
            let n = s.read(&mut buf).await.unwrap();
            assert!(n > 0, "SSR client hung up early");
            raw.extend_from_slice(&buf[..n]);
            let text = String::from_utf8_lossy(&raw).into_owned();
            let Some((head, body)) = text.split_once("\r\n\r\n") else { continue };
            let len: usize = head.to_lowercase().split("content-length:").nth(1).unwrap().lines().next().unwrap().trim().parse().unwrap();
            if body.len() < len {
                continue;
            }
            let reply = ssr["reply"].to_string();
            let status = ssr["status"].as_u64().unwrap_or(200);
            let out = format!(
                "HTTP/1.1 {status} X\r\ncontent-type: application/json\r\nconnection: close\r\ncontent-length: {}\r\n\r\n{reply}",
                reply.len()
            );
            s.write_all(out.as_bytes()).await.unwrap();
            return (head.split(' ').nth(1).unwrap().to_string(), serde_json::from_str(body).unwrap());
        }
    });
    (url, task)
}

#[tokio::test]
async fn matches_real_inertia_laravel() {
    for c in fixtures() {
        let name = c["name"].as_str().unwrap();
        let server = match c.get("ssr") {
            Some(s) => Some(ssr_server(s.clone()).await),
            None => None,
        };
        let (got, _) = run(&c, server.as_ref().map(|(u, _)| u.clone())).await;
        if let Some((_, task)) = server {
            let (path, sent) = task.await.unwrap();
            assert!(c["ssr"]["url"].as_str().unwrap().ends_with(&path), "{name}: ssr path {path}");
            assert_eq!(sent, serde_json::from_str::<J>(c["ssr"]["sent"].as_str().unwrap()).unwrap(), "{name}: ssr page");
        }
        if let Some(p) = c.get("previous") {
            let got = got.previous_url.as_ref().map(|(url, route)| json!({"url": url, "route": route}));
            assert_eq!(got.unwrap_or_default(), *p, "{name}: previous url");
        }
        let exp = &c["response"];
        assert_eq!(got.status as u64, exp["status"].as_u64().unwrap(), "{name}: status");
        for (k, v) in exp["headers"].as_object().unwrap() {
            // Laravel's redirect/409 bodies are HTML boilerplate; the lane sends none, so no content-type to compare
            if k == "content-type" && !(exp["status"] == 200) {
                continue;
            }
            let g = got.header(k).unwrap_or_else(|| panic!("{name}: missing header {k}"));
            let strip = |s: &str| s.replace("http://localhost", "");
            assert_eq!(strip(g), strip(v.as_str().unwrap()), "{name}: header {k}");
        }
        for k in ["x-inertia", "x-inertia-location", "x-inertia-version", "x-inertia-redirect"] {
            assert_eq!(got.header(k).is_some(), exp["headers"].get(k).is_some(), "{name}: unexpected header {k}");
        }
        let (eb, gb) = (exp["body"].as_str().unwrap(), got.body.as_str());
        let ct = exp["headers"]["content-type"].as_str().unwrap_or("");
        if ct.starts_with("application/json") {
            assert_eq!(serde_json::from_str::<J>(gb).unwrap(), serde_json::from_str::<J>(eb).unwrap(), "{name}: json");
            // same escaping as PHP's json_encode; key order is serde's (sorted), so compare the sorted PHP bytes
            let sorted = php_json(&serde_json::from_str::<J>(eb).unwrap(), false);
            assert_eq!(gb, sorted, "{name}: bytes");
        } else if eb.contains("data-server-rendered") {
            assert_eq!(gb, eb, "{name}: server-rendered html");
        } else if exp["status"] == 200 && !eb.is_empty() {
            let ((ep, es), (gp, gs)) = (page_of(eb), page_of(gb));
            assert_eq!(gp, ep, "{name}: page");
            assert_eq!(gs, es, "{name}: shell");
            assert!(gb.contains("</script><div id=\"app\"></div>"));
        }
    }
}

#[test]
fn lazy_closures_only_run_when_included() {
    use std::sync::atomic::{AtomicUsize, Ordering::SeqCst};
    use std::sync::Arc;
    let n = Arc::new(AtomicUsize::new(0));
    let mk = |n: &Arc<AtomicUsize>| {
        let n2 = n.clone();
        Props::new()
            .value("a", 1)
            .set("opt", Prop::optional(move || { n2.fetch_add(1, SeqCst); json!("o") }))
            .set("def", { let n = n.clone(); Prop::defer(move || { n.fetch_add(1, SeqCst); json!("d") }, "g") })
    };
    let i = Inertia::new(InertiaConfig { version: Some("v".into()), ..Default::default() });
    let h = headers(&[("x-inertia", "true")]);
    let first = i.render(&InertiaRequest::new("GET", "/", h.clone()), "C", mk(&n));
    assert_eq!(n.load(SeqCst), 0, "optional/deferred are not evaluated on the first load");
    assert!(first.body.contains(r#""deferredProps":{"g":["def"]}"#), "{}", first.body);
    let h2 = headers(&[("x-inertia", "true"), ("x-inertia-partial-component", "C"), ("x-inertia-partial-data", "def")]);
    let part = i.render(&InertiaRequest::new("GET", "/", h2), "C", mk(&n));
    assert_eq!(n.load(SeqCst), 1);
    assert!(part.body.contains(r#""def":"d""#) && !part.body.contains(r#""opt""#));
}

#[test]
fn version_is_xxh128_or_md5_of_the_manifest() {
    let d = std::env::temp_dir().join(format!("inertia-v-{}", rid()));
    std::fs::create_dir_all(d.join("build")).unwrap();
    std::fs::write(d.join("build/manifest.json"), br#"{"app.js":{"file":"assets/app-1.js"}}"#).unwrap();
    let dir = d.to_str().unwrap().to_string();
    assert_eq!(default_version(None, None, VersionAlgo::Xxh128), "");
    let php_hash = |algo: &str| {
        let o = std::process::Command::new("php")
            .args(["-r", &format!("echo hash_file('{algo}', '{dir}/build/manifest.json');")])
            .output()
            .expect("php");
        String::from_utf8(o.stdout).unwrap()
    };
    assert_eq!(default_version(Some(&dir), None, VersionAlgo::Xxh128), php_hash("xxh128"));
    assert_eq!(default_version(Some(&dir), None, VersionAlgo::Md5), php_hash("md5"));
    assert_eq!(default_version(Some(&dir), Some("https://cdn/x"), VersionAlgo::Xxh128), hash(b"https://cdn/x", VersionAlgo::Xxh128));
}

#[test]
fn attribute_mode_is_the_v2_shell() {
    let i = Inertia::new(InertiaConfig { page_mode: PageMode::Attribute, root_id: "root".into(), version: Some("v".into()), ..Default::default() });
    let r = i.render(&InertiaRequest::new("GET", "/x", Default::default()), "A", Props::new().value("t", "a\"b<c"));
    assert!(r.body.contains(r#"<div id="root" data-page="{&quot;component&quot;:&quot;A&quot;,"#), "{}", r.body);
    assert!(r.body.contains("a\\&quot;b&lt;c"), "{}", r.body);
}

const SID: &str = "inertiasession0123456789inertiasession01";

/// The same round trip for `'serialization' => 'json'`, where errors are plain arrays.
#[tokio::test]
async fn json_session_flash_roundtrip_with_php() {
    let l = ls(json!({})).await;
    let id = "inertiajson0123456789inertiajson01234567";
    let args = json!({"key": KEY, "cache_prefix": l.config().cache.prefix, "id": id, "csrf": "t", "serialization": "json"});
    let cookie = php("session_redis", args.clone());
    let h = headers(&[("cookie", &format!("laravel_session={}", cookie.as_str().unwrap()))]);

    let mut want = SessionState::default();
    want.errors.push(("default".into(), vec![("name".to_string(), vec!["Required.".to_string()])]));
    want.old = json!({"name": "", "n": 2}).as_object().unwrap().clone();
    want.flash = json!({"toast": "Saved"}).as_object().unwrap().clone();
    want.write_flash(&l, id).await.unwrap();

    let php_view = php("session_read", args);
    assert_eq!(php_view["errors"], json!({"name": ["Required."]}));
    assert_eq!(php_view["flash"], json!({"toast": "Saved"}));
    assert_eq!(php_view["_flash"]["old"], json!(["errors", "_old_input", "inertia.flash_data"]));

    let (_, st) = SessionState::read(&l, &h).await.unwrap();
    assert_eq!(st, want);
    let (_, st) = SessionState::read(&l, &h).await.unwrap();
    assert_eq!(st, SessionState::default(), "flash data lives for one request");
    l.cache().unwrap().forget(id).await.unwrap();
}

/// Real Laravel writes the session; the lane reads errors/flash, ages them, and writes a ViewErrorBag PHP can use.
#[tokio::test]
async fn session_flash_roundtrip_with_php() {
    let l = ls(json!({})).await;
    let cookie = php("session_redis", json!({"key": KEY, "cache_prefix": l.config().cache.prefix, "id": SID, "csrf": "t"}));
    let h = headers(&[("cookie", &format!("laravel_session={}", cookie.as_str().unwrap()))]);

    let (s, st) = SessionState::read(&l, &h).await.unwrap();
    assert!(s.exists && st == SessionState::default());

    let mut want = SessionState::default();
    want.errors.push(("default".into(), vec![("name".to_string(), vec!["Required.".to_string(), "Short.".to_string()])]));
    want.old = json!({"name": "", "n": 2}).as_object().unwrap().clone();
    want.flash = json!({"toast": {"type": "ok", "text": "Saved"}}).as_object().unwrap().clone();
    want.write_flash(&l, SID).await.unwrap();

    // real PHP sees what Laravel's own flash would have written
    let key = l.config().cache_key(SID);
    let script = format!(
        r#"require '{}/vendor/autoload.php'; $u = parse_url('{}'); $r = new Redis; $r->connect($u['host'], $u['port'] ?? 6379); $r->select((int) ltrim($u['path'], '/'));
        $raw = $r->get('{key}'); $d = unserialize($raw); if (is_string($d)) {{ $d = unserialize($d); }}
        echo json_encode(['errors' => $d['errors']->getBag('default')->messages(), 'old' => $d['_old_input'],
          'flash' => Illuminate\Support\Arr::get($d, 'inertia.flash_data'), '_flash' => $d['_flash']]);"#,
        dir(), redis_url(),
    );
    let out = std::process::Command::new("php").args(["-r", &script]).output().unwrap();
    assert!(out.status.success(), "{}{}", String::from_utf8_lossy(&out.stdout), String::from_utf8_lossy(&out.stderr));
    let php_view: J = serde_json::from_slice(&out.stdout).unwrap();
    assert_eq!(php_view["errors"], json!({"name": ["Required.", "Short."]}));
    assert_eq!(php_view["flash"], json!({"toast": {"type": "ok", "text": "Saved"}}));
    assert_eq!(php_view["_flash"]["old"], json!(["errors", "_old_input", "inertia.flash_data"]));

    // next lane request sees it once, then it is gone (aging)
    let (_, st) = SessionState::read(&l, &h).await.unwrap();
    assert_eq!(st, want);
    let (_, st) = SessionState::read(&l, &h).await.unwrap();
    assert_eq!(st, SessionState::default(), "flash data lives for one request");

    // a redirect response re-flashes what the request consumed
    let i = Inertia::new(InertiaConfig::default());
    let req = InertiaRequest::new("PUT", "/u/1", headers(&[("x-inertia", "true"), ("x-inertia-version", "")])).with_session(want.clone());
    let res = i.finish(&req, i.redirect(&req, "/u"));
    assert_eq!((res.status, res.reflash), (303, true));
    want.commit(&l, SID, &res).await.unwrap();
    assert_eq!(SessionState::read(&l, &h).await.unwrap().1, want);

    // the previous-url store: an Inertia GET visit lands in `_previous`
    let i = Inertia::new(InertiaConfig { version: Some(String::new()), store_previous_url: true, ..Default::default() });
    let visit = InertiaRequest::new("GET", "/u?b=2&a=1", headers(&[("x-inertia", "true"), ("x-requested-with", "XMLHttpRequest")]))
        .with_origin("http://localhost");
    want.commit(&l, SID, &i.finish(&visit, i.render(&visit, "U", Props::new()))).await.unwrap();
    let (s, _) = SessionState::read(&l, &h).await.unwrap();
    assert_eq!(s.get("_previous").unwrap().to_json(), json!({"url": "http://localhost/u?a=1&b=2", "route": null}));

    l.cache().unwrap().forget(SID).await.unwrap();
}
