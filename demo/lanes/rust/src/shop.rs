//! The Rust lane's one page of the mixed-lane shop: GET /cart, rendered from the Laravel session cart PHP wrote.
//! The path -> lane table is demo/config/shop-flow.json, the file the proxy routes and the PHP and Go strips come from.
use crate::{fail, models::Product, AppState, COLS};
use axum::{
    extract::State,
    http::{header, HeaderValue},
    response::{Html, IntoResponse, Response},
};
use laneshift::{prelude::Ctx, Value};
use serde::Deserialize;
use std::time::Instant;

const FLOW: &str = include_str!("../../../config/shop-flow.json");
/// The one shared site header; the account links go between its acct markers.
const HEADER: &str = include_str!("../../../../site/public/shared/header.html");

#[derive(Deserialize)]
struct Step {
    id: String,
    chip: Option<String>,
    rule: String,
    methods: Vec<String>,
    lane: String,
}

impl Step {
    /// "GET /shop", "POST /cart/*", "GET|POST /checkout"
    fn label(&self) -> String {
        format!("{} {}", self.methods.join("|"), self.rule)
    }
}

/// Blade `{{ }}` escaping (`'` becomes `&#039;`).
fn e(s: &str) -> String {
    s.replace('&', "&amp;").replace('<', "&lt;").replace('>', "&gt;").replace('"', "&quot;").replace('\'', "&#039;")
}

/// The strip every shop page shows: this page's lane and rule, then one chip per step of the flow.
fn strip(now: &str) -> String {
    let flow: Vec<Step> = serde_json::from_str(FLOW).expect("config/shop-flow.json");
    let cur = flow.iter().find(|s| s.id == now).expect("step id");
    let mut o = format!(
        "<aside class=\"shop-strip\" data-lane=\"rust\" aria-label=\"Which lane answered this page\">\n<p class=\"strip-now\">This page: <span class=\"badge rust\">rust</span> · <code>{}</code> · <a href=\"/shop/routes\">all routes</a></p>\n<ol class=\"strip-flow\">\n",
        e(&cur.label())
    );
    for s in flow.iter().filter(|s| s.chip.is_some()) {
        let current = if s.id == now { " aria-current=\"step\"" } else { "" };
        o += &format!(
            "<li class=\"chip {l}\"{current}><span>{}</span> <code>{}</code> → <b>{l}</b></li>\n",
            e(s.chip.as_deref().unwrap_or_default()),
            e(&s.label()),
            l = e(&s.lane)
        );
    }
    o + "</ol>\n</aside>"
}

/// What the cart page needs, already read from the session and the database.
pub struct CartPage {
    pub csrf: String,
    pub email: Option<String>,
    pub lines: Vec<(Product, i64)>,
}

fn money(cents: i64) -> String {
    format!("{}.{:02}", cents / 100, cents % 100)
}

pub fn render_cart(c: &CartPage) -> String {
    let n: i64 = c.lines.iter().map(|(_, q)| q).sum();
    let cart_label = if n > 0 { format!("Cart ({n})") } else { "Cart".to_string() };
    let account = match &c.email {
        Some(email) => format!(
            "<span class=\"who-am-i\">{}</span>\n<form method=\"post\" action=\"/logout\"><input type=\"hidden\" name=\"_token\" value=\"{}\" autocomplete=\"off\"> <button class=\"lsh-btn logout\" type=\"submit\">log out</button></form>",
            e(email), e(&c.csrf)
        ),
        None => "<a class=\"lsh-btn logout\" href=\"/login\">log in</a>".to_string(),
    };
    let mut body = String::from("<h1>Cart <span class=\"badge rust\">rust</span></h1>\n<p class=\"lead\">Rendered by Rust from the Laravel session cart PHP wrote: one session, three lanes.</p>\n");
    for (p, qty) in &c.lines {
        body += &format!("<div class=\"card\">{qty} × {} — ${}</div>\n", e(&p.name), e(&p.price));
    }
    if c.lines.is_empty() {
        body += "<p class=\"mut\">Empty. <a href=\"/shop\">Go shopping.</a></p>\n";
    } else {
        let total: i64 = c.lines.iter().map(|(p, q)| q * (p.price.parse::<f64>().unwrap_or(0.0) * 100.0).round() as i64).sum();
        body += &format!(
            "<p class=\"mut\">Total ${}</p>\n<div class=\"row\"><a class=\"btn\" href=\"/checkout\">Check out</a>\n<form method=\"post\" action=\"/cart/clear\"><input type=\"hidden\" name=\"_token\" value=\"{}\" autocomplete=\"off\"><button class=\"alt\">Clear</button></form></div>\n",
            money(total), e(&c.csrf)
        );
    }
    let (head, rest) = HEADER.split_once("<!--acct-->").unwrap_or((HEADER, ""));
    let tail = rest.split_once("<!--/acct-->").map_or("", |t| t.1);
    format!(
        r##"<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="csrf-token" content="{csrf}">
<meta name="color-scheme" content="dark light">
<title>Cart · laneshift</title>
<script>document.documentElement.classList.add('js');try{{var t=localStorage.getItem('vitepress-theme-appearance');if(t==='light'||t==='dark')document.documentElement.dataset.theme=t}}catch(e){{}}</script>
<link rel="stylesheet" href="/demo/demo.css">
<link rel="stylesheet" href="/shared/header.css">
<link rel="stylesheet" href="/shared/highlight.css">
</head>
<body>
<a class="skip" href="#main">Skip to content</a>
{head}{account}
<a class="lsh-btn logout" href="/cart">{cart_label}</a>{tail}<main id="main">
{strip}
{body}</main>
<footer class="statusbar" role="status" aria-label="Lane and timing">
  <div class="statusbar-in">
    <span title="Lane that rendered this page"><span class="badge rust" id="sb-lane">rust</span> <span class="hide-s">built this page</span></span>
    <span title="Time until the first byte of this page arrived: proxy hop plus the lane building the page">first byte <b class="ms" id="sb-ttfb">…</b></span>
    <span class="hide-s" title="Time until the page and all its files finished loading">fully loaded <b class="ms" id="sb-load">…</b></span>
    <button type="button" class="alt cmp-btn" id="sb-help" aria-expanded="false" aria-controls="sb-explain" title="What do these numbers mean?">?</button>
    <span id="sb-last" class="push" aria-live="polite"><span class="mut">no lane calls yet</span></span>
    <span class="hide-s"><kbd>t</kbd> theme</span>
  </div>
  <div class="sb-explain" id="sb-explain" hidden>
    <b>Reading the bar</b>
    <dl>
      <dt><span class="badge php">lane</span> built this page</dt><dd>Which lane rendered the HTML you are looking at. The proxy picks it by path; the shop pages list the whole path to lane table at the top.</dd>
      <dt>first byte</dt><dd>Milliseconds from your browser asking for this page until the first byte came back (proxy hop + the lane building the page).</dd>
      <dt>fully loaded</dt><dd>Milliseconds until the page and its CSS, JS and images had all finished.</dd>
      <dt>last call</dt><dd>The most recent API request this page made: which lane answered it and how long it took.</dd>
    </dl>
  </div>
</footer>
<script src="/demo/demo.js"></script>
<script src="/shared/header.js" defer></script>
<script src="/shared/highlight.js" defer></script>
</body></html>"##,
        csrf = e(&c.csrf),
        strip = strip("cart"),
        cart_label = e(&cart_label),
    )
}

/// GET /cart: `Ctx` carries the session `.web_api(&app)` loaded; the cart is the one PHP wrote.
pub async fn cart(State(s): State<AppState>, ctx: Ctx) -> Response {
    let started = Instant::now();
    let sess = ctx.session();
    let email = match ctx.user_id() {
        Some(id) => sqlx::query_scalar::<_, String>("SELECT email FROM users WHERE id = ?1").bind(id).fetch_optional(&s.pool).await.ok().flatten(),
        None => None,
    };
    let cart: Vec<(i64, i64)> = match sess.get("cart") {
        Some(Value::Array(kv)) => kv.iter().filter_map(|(k, v)| Some((k.as_i64()?, v.as_i64()?))).collect(),
        _ => vec![],
    };
    let mut lines = vec![];
    if !cart.is_empty() {
        let ids = cart.iter().map(|(i, _)| i.to_string()).collect::<Vec<_>>().join(",");
        match sqlx::query_as::<_, Product>(sqlx::AssertSqlSafe(format!("SELECT {COLS} FROM products WHERE id IN ({ids}) ORDER BY id"))).fetch_all(&s.pool).await {
            Ok(ps) => lines = ps.into_iter().map(|p| { let q = cart.iter().find(|(i, _)| *i == p.id).map_or(0, |x| x.1); (p, q) }).collect(),
            Err(err) => return fail(err),
        }
    }
    let page = CartPage { csrf: sess.csrf_token.clone().unwrap_or_default(), email, lines };
    let mut res = Html(render_cart(&page)).into_response();
    let h = res.headers_mut();
    h.insert(header::CONTENT_TYPE, HeaderValue::from_static("text/html; charset=UTF-8"));
    h.insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
    h.insert("x-served-by", HeaderValue::from_static("rust"));
    h.insert("server-timing", HeaderValue::from_str(&format!("render;dur={:.2}", started.elapsed().as_secs_f64() * 1000.0)).unwrap());
    res
}

#[cfg(test)]
mod tests {
    use super::*;

    fn product(id: i64, name: &str, price: &str) -> Product {
        serde_json::from_value(serde_json::json!({"id": id, "name": name, "slug": "x", "description": "d", "price": price, "stock": 1,
            "featured": false, "tags": [], "released_at": "2026-01-05T00:00:00Z", "created_at": "2026-01-05T00:00:00Z", "updated_at": "2026-01-05T00:00:00Z"})).unwrap()
    }

    #[test]
    fn empty_cart_guest_has_strip_with_cart_current() {
        let html = render_cart(&CartPage { csrf: String::new(), email: None, lines: vec![] });
        assert!(html.contains("data-lane=\"rust\""));
        assert!(html.contains("This page: <span class=\"badge rust\">rust</span> · <code>GET /cart</code>"));
        assert!(html.contains("<li class=\"chip rust\" aria-current=\"step\"><span>cart</span> <code>GET /cart</code> → <b>rust</b></li>"));
        assert!(html.contains("<li class=\"chip go\"><span>catalog</span> <code>GET /shop</code> → <b>go</b></li>"));
        assert!(html.contains("<li class=\"chip php\"><span>add to cart</span> <code>POST /cart/*</code> → <b>php</b></li>"));
        assert_eq!(html.matches("aria-current").count(), 1);
        assert!(html.contains("<a href=\"/shop\">Go shopping.</a>") && html.contains(">log in</a>") && html.contains(">Cart</a>"));
        assert!(!html.contains("/cart/clear"));
    }

    #[test]
    fn session_cart_is_listed_with_total_count_and_user() {
        let html = render_cart(&CartPage {
            csrf: "tok\"en".into(),
            email: Some("a@b.test".into()),
            lines: vec![(product(1, "Brass <Lamp>", "12.50"), 2), (product(2, "Mug", "3.00"), 1)],
        });
        assert!(html.contains("2 × Brass &lt;Lamp&gt; — $12.50"));
        assert!(html.contains("Total $28.00"));
        assert!(html.contains(">Cart (3)</a>") && html.contains("who-am-i\">a@b.test") && html.contains("value=\"tok&quot;en\""));
    }
}
