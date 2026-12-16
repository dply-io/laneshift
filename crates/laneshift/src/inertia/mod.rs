//! Inertia protocol (ARCHITECTURE.md section 32), ported from inertiajs/inertia-laravel 3.8:
//! `Response`, `PropsResolver`, `Middleware` and the session keys. Framework-agnostic: build an `InertiaRequest`,
//! call `render` (or `render_ssr`)/`location`/`redirect`, pass the result through `finish`.
pub mod session;

use http::{HeaderMap, HeaderName, HeaderValue};
use serde_json::{Map, Value as J};
use std::sync::Arc;

pub use session::{ErrorBags, SessionState};

type Closure = Arc<dyn Fn() -> J + Send + Sync>;
type TryClosure = Arc<dyn Fn() -> Result<J, String> + Send + Sync>;
type MetaFn = Arc<dyn Fn(&J) -> ScrollMeta + Send + Sync>;

/// JavaScript's `Number.MAX_SAFE_INTEGER`.
const MAX_SAFE_INTEGER: i64 = 9_007_199_254_740_991;

/// Where an infinite-scroll prop is in its pages (`ProvidesScrollMetadata`). Pages are numbers, cursor strings or null.
#[derive(Clone, Debug, Default)]
pub struct ScrollMeta {
    pub page_name: String,
    pub previous: J,
    pub next: J,
    pub current: J,
}

/// A broadcast channel for a live prop: name without the Pusher prefix, plus its type.
#[derive(Clone, Debug, PartialEq)]
pub struct LiveChannel {
    name: String,
    kind: &'static str,
}

impl LiveChannel {
    pub fn public(name: &str) -> Self {
        Self { name: name.into(), kind: "public" }
    }
    pub fn private(name: &str) -> Self {
        Self { name: name.into(), kind: "private" }
    }
    pub fn presence(name: &str) -> Self {
        Self { name: name.into(), kind: "presence" }
    }
    pub fn encrypted_private(name: &str) -> Self {
        Self { name: name.into(), kind: "encrypted-private" }
    }
}

#[derive(Clone, Default)]
struct LiveOpts {
    listens: Vec<(LiveChannel, Vec<String>)>,
    throttle: Option<u64>,
}

#[derive(Clone)]
struct ScrollOpts {
    wrapper: String,
    meta: MetaFn,
}

// ---------- props ----------

#[derive(Clone, Default)]
pub struct MergeOpts {
    pub deep: bool,
    /// false after `prepend()`: root merges prepend instead of append.
    pub append_root: bool,
    pub match_on: Vec<String>,
    pub append_paths: Vec<String>,
    pub prepend_paths: Vec<String>,
}

#[derive(Clone)]
enum Kind {
    Value(J),
    Lazy(Closure),
    Optional(Closure),
    Defer(TryClosure, String),
    Always(J),
    Object(Props),
}

/// One page prop. Builders mirror `Inertia::{optional,defer,merge,deepMerge,always,once}`.
#[derive(Clone)]
pub struct Prop {
    kind: Kind,
    merge: Option<MergeOpts>,
    once: Option<OnceOpts>,
    live: Option<LiveOpts>,
    scroll: Option<ScrollOpts>,
}

#[derive(Clone, Default)]
struct OnceOpts {
    key: Option<String>,
    refresh: bool,
    /// unix milliseconds
    expires_at: Option<i64>,
}

impl Prop {
    fn of(kind: Kind) -> Self {
        Self { kind, merge: None, once: None, live: None, scroll: None }
    }
    pub fn value(v: impl Into<J>) -> Self {
        Self::of(Kind::Value(v.into()))
    }
    pub fn lazy(f: impl Fn() -> J + Send + Sync + 'static) -> Self {
        Self::of(Kind::Lazy(Arc::new(f)))
    }
    pub fn optional(f: impl Fn() -> J + Send + Sync + 'static) -> Self {
        Self::of(Kind::Optional(Arc::new(f)))
    }
    pub fn defer(f: impl Fn() -> J + Send + Sync + 'static, group: &str) -> Self {
        Self::defer_rescue(move || Ok::<_, String>(f()), group)
    }
    /// `Inertia::defer(..., rescue: true)`: an `Err` is logged and the prop is listed in `rescuedProps`.
    pub fn defer_rescue<E: std::fmt::Display>(f: impl Fn() -> Result<J, E> + Send + Sync + 'static, group: &str) -> Self {
        let f: TryClosure = Arc::new(move || f().map_err(|e| e.to_string()));
        Self::of(Kind::Defer(f, if group.is_empty() { "default".into() } else { group.into() }))
    }
    /// `Inertia::scroll`: a paginated prop the `<InfiniteScroll>` component merges at `data` (see `wrapper`).
    pub fn scroll(f: impl Fn() -> J + Send + Sync + 'static, meta: impl Fn(&J) -> ScrollMeta + Send + Sync + 'static) -> Self {
        let mut p = Self::lazy(f).merged();
        p.scroll = Some(ScrollOpts { wrapper: "data".into(), meta: Arc::new(meta) });
        p
    }
    /// The key of the list inside a `scroll` prop.
    pub fn wrapper(mut self, key: &str) -> Self {
        if let Some(s) = &mut self.scroll {
            s.wrapper = key.into();
        }
        self
    }
    /// `->defer()` on a `scroll` prop: not sent on the first load.
    pub fn deferred(mut self, group: &str) -> Self {
        if let Kind::Lazy(f) = &self.kind {
            let f = f.clone();
            self.kind = Self::defer(move || f(), group).kind;
        }
        self
    }
    /// `->live($event, $channel)`: the client reloads the prop when one of `events` arrives on `channel`.
    /// Call it again for more channels. Panics on a merge or scroll prop, or without events (PHP throws).
    pub fn live(mut self, channel: LiveChannel, events: &[&str]) -> Self {
        assert!(self.merge.is_none(), "live updates are not supported on merge props");
        assert!(!events.is_empty(), "a live prop needs at least one event");
        let events = events.iter().map(|e| e.to_string()).collect();
        self.live.get_or_insert_with(Default::default).listens.push((channel, events));
        self
    }
    /// Milliseconds between two live reloads of this prop.
    pub fn throttle(mut self, ms: u64) -> Self {
        self.live.get_or_insert_with(Default::default).throttle = Some(ms);
        self
    }
    pub fn always(v: impl Into<J>) -> Self {
        Self::of(Kind::Always(v.into()))
    }
    /// `Inertia::once`: resolved once per client, skipped while its key is in `X-Inertia-Except-Once-Props`.
    pub fn once(f: impl Fn() -> J + Send + Sync + 'static) -> Self {
        let mut p = Self::of(Kind::Lazy(Arc::new(f)));
        p.once = Some(OnceOpts::default());
        p
    }
    pub fn merge(v: impl Into<J>) -> Self {
        Self::value(v).merged()
    }
    pub fn object(props: Props) -> Self {
        Self::of(Kind::Object(props))
    }
    /// `->merge()` on any prop (e.g. a deferred one).
    pub fn merged(mut self) -> Self {
        self.opts();
        self
    }
    fn opts(&mut self) -> &mut MergeOpts {
        assert!(self.live.is_none(), "live updates are not supported on merge props");
        self.merge.get_or_insert(MergeOpts { append_root: true, ..Default::default() })
    }
    pub fn deep_merge(mut self) -> Self {
        self.opts().deep = true;
        self
    }
    pub fn prepend(mut self) -> Self {
        self.opts().append_root = false;
        self
    }
    pub fn match_on(mut self, keys: &[&str]) -> Self {
        self.opts().match_on = keys.iter().map(|s| s.to_string()).collect();
        self
    }
    pub fn append(mut self, path: &str, match_on: Option<&str>) -> Self {
        let o = self.opts();
        o.append_paths.push(path.into());
        if let Some(m) = match_on {
            o.match_on.push(format!("{path}.{m}"));
        }
        self
    }
    pub fn prepend_at(mut self, path: &str, match_on: Option<&str>) -> Self {
        let o = self.opts();
        o.prepend_paths.push(path.into());
        if let Some(m) = match_on {
            o.match_on.push(format!("{path}.{m}"));
        }
        self
    }
    /// `->once()->as(key)`.
    pub fn as_key(mut self, key: &str) -> Self {
        self.once.get_or_insert_with(Default::default).key = Some(key.into());
        self
    }
    /// `->once()` on any prop.
    pub fn once_flag(mut self) -> Self {
        self.once.get_or_insert_with(Default::default);
        self
    }
    pub fn fresh(mut self) -> Self {
        self.once.get_or_insert_with(Default::default).refresh = true;
        self
    }
    /// `->until($seconds)`: reported as `expiresAt` (unix ms).
    pub fn until(mut self, seconds: i64) -> Self {
        self.once.get_or_insert_with(Default::default).expires_at = Some((now_secs() + seconds) * 1000);
        self
    }
}

fn now_secs() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_secs() as i64).unwrap_or(0)
}

/// Ordered prop list (PHP array semantics: setting an existing key keeps its position).
#[derive(Clone, Default)]
pub struct Props(Vec<(String, Prop)>);

impl Props {
    pub fn new() -> Self {
        Self::default()
    }
    pub fn set(mut self, key: &str, p: Prop) -> Self {
        self.put(key, p);
        self
    }
    fn put(&mut self, key: &str, p: Prop) {
        match self.0.iter_mut().find(|(k, _)| k == key) {
            Some(e) => e.1 = p,
            None => self.0.push((key.into(), p)),
        }
    }
    /// Plain value shortcut.
    pub fn value(self, key: &str, v: impl Into<J>) -> Self {
        self.set(key, Prop::value(v))
    }
    pub fn len(&self) -> usize {
        self.0.len()
    }
    pub fn is_empty(&self) -> bool {
        self.0.is_empty()
    }
}

// ---------- config, request, response ----------

#[derive(Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum PageMode {
    /// v3: `<script data-page="app" type="application/json">`.
    #[default]
    Script,
    /// v1/v2: `<div id="app" data-page="...">`.
    Attribute,
}

#[derive(Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum VersionAlgo {
    #[default]
    Xxh128,
    Md5,
}

/// What a root view receives.
pub struct Page {
    pub value: J,
    pub root_id: String,
    pub mode: PageMode,
    /// `@inertiaHead`: the head tags from server-side rendering, else empty.
    pub head: String,
    /// The server-rendered root element; `tag` returns it in place of the client-side one.
    pub ssr_body: Option<String>,
}

impl Page {
    /// The `@inertia` directive output.
    pub fn tag(&self) -> String {
        if let Some(body) = &self.ssr_body {
            return body.clone();
        }
        match self.mode {
            PageMode::Script => format!(
                r#"<script data-page="{id}" type="application/json">{}</script><div id="{id}"></div>"#,
                php_json(&self.value, true),
                id = self.root_id
            ),
            PageMode::Attribute => format!(
                r#"<div id="{}" data-page="{}"></div>"#,
                self.root_id,
                html_escape(&php_json(&self.value, false))
            ),
        }
    }
}

pub type RootView = Arc<dyn Fn(&Page) -> String + Send + Sync>;
pub type ShareFn = Arc<dyn Fn(&InertiaRequest) -> Props + Send + Sync>;

#[derive(Clone)]
pub struct InertiaConfig {
    pub root_id: String,
    pub page_mode: PageMode,
    /// Explicit asset version; `None` = derive from `public_dir` (and `asset_url`).
    pub version: Option<String>,
    pub version_algo: VersionAlgo,
    pub public_dir: Option<String>,
    pub asset_url: Option<String>,
    pub encrypt_history: bool,
    pub with_all_errors: bool,
    /// Root view template function; default is a minimal HTML shell.
    pub root_view: RootView,
    /// Extra shared props (the `errors` always-prop is added for you).
    pub share: Option<ShareFn>,
    /// `inertia.preserve_big_integers`: integers outside JavaScript's safe range become `{"$bigint": "..."}`.
    pub preserve_big_integers: bool,
    /// `inertia.store_previous_url`: `finish` asks `SessionState::commit` to store Inertia GET visits.
    pub store_previous_url: bool,
    /// `inertia.ssr.url` of the Node SSR server (e.g. `http://127.0.0.1:13714`); `None` = no SSR. Used by `render_ssr`.
    pub ssr_url: Option<String>,
    pub ssr_timeout: std::time::Duration,
}

impl Default for InertiaConfig {
    fn default() -> Self {
        Self {
            root_id: "app".into(),
            page_mode: PageMode::Script,
            version: None,
            version_algo: VersionAlgo::Xxh128,
            public_dir: None,
            asset_url: None,
            encrypt_history: false,
            with_all_errors: false,
            root_view: Arc::new(|p: &Page| {
                format!("<!DOCTYPE html>\n<html lang=\"en\">\n<head><meta charset=\"utf-8\"><title>Inertia</title>{}</head>\n<body>\n{}</body>\n</html>\n", p.head, p.tag())
            }),
            share: None,
            preserve_big_integers: false,
            store_previous_url: false,
            ssr_url: None,
            ssr_timeout: std::time::Duration::from_secs(30),
        }
    }
}

#[derive(Clone)]
pub struct InertiaRequest {
    pub method: String,
    /// Path and query as the client sent it (becomes the page `url`).
    pub url: String,
    /// `scheme://host`, used to absolutize `X-Inertia-Location`.
    pub origin: String,
    pub headers: HeaderMap,
    pub session: SessionState,
    /// Request-scoped shared props (`Inertia::share` called from a middleware), e.g. `auth.user`.
    pub shared: Props,
    /// The route's name, stored as `_previous.route` with the previous URL.
    pub route_name: Option<String>,
    /// `->preserveBigIntegers()` for this response; `None` = the config value.
    pub preserve_big_integers: Option<bool>,
}

impl InertiaRequest {
    pub fn new(method: &str, url: &str, headers: HeaderMap) -> Self {
        Self { method: method.to_uppercase(), url: url.into(), origin: String::new(), headers, session: SessionState::default(), shared: Props::new(), route_name: None, preserve_big_integers: None }
    }
    pub fn with_origin(mut self, origin: &str) -> Self {
        self.origin = origin.trim_end_matches('/').into();
        self
    }
    pub fn with_session(mut self, s: SessionState) -> Self {
        self.session = s;
        self
    }
    pub fn with_shared(mut self, shared: Props) -> Self {
        self.shared = shared;
        self
    }
    pub fn header(&self, name: &str) -> Option<&str> {
        self.headers.get(name).and_then(|v| v.to_str().ok())
    }
    pub fn is_inertia(&self) -> bool {
        self.header("x-inertia").is_some_and(|v| !v.is_empty() && v != "0")
    }
    fn full_url(&self) -> String {
        format!("{}{}", self.origin, self.url)
    }
    /// `Request::prefetch()`.
    fn is_prefetch(&self) -> bool {
        ["x-moz", "purpose", "sec-purpose"].iter().any(|h| self.header(h).is_some_and(|v| v.eq_ignore_ascii_case("prefetch")))
    }
}

#[derive(Clone, Debug)]
pub struct InertiaResponse {
    pub status: u16,
    pub headers: HeaderMap,
    pub body: String,
    /// The request consumed flash data (errors, old input, flash) that must be flashed again (redirect or 409).
    pub reflash: bool,
    /// Session keys rendering consumed (`inertia.clear_history`, `inertia.preserve_fragment`).
    pub forget: Vec<&'static str>,
    /// The component `render` answered with.
    pub component: Option<String>,
    /// `(url, route name)` to store as the session's previous URL.
    pub previous_url: Option<(String, Option<String>)>,
}

impl InertiaResponse {
    pub fn new(status: u16, body: impl Into<String>) -> Self {
        Self { status, headers: HeaderMap::new(), body: body.into(), reflash: false, forget: vec![], component: None, previous_url: None }
    }
    pub fn header(&self, name: &str) -> Option<&str> {
        self.headers.get(name).and_then(|v| v.to_str().ok())
    }
    pub fn with_header(mut self, name: &str, value: &str) -> Self {
        self.set(name, value);
        self
    }
    fn set(&mut self, name: &str, value: &str) {
        if let (Ok(n), Ok(v)) = (HeaderName::from_bytes(name.as_bytes()), HeaderValue::from_str(value)) {
            self.headers.insert(n, v);
        }
    }
    pub fn is_redirect(&self) -> bool {
        matches!(self.status, 301 | 302 | 303 | 307 | 308)
    }
}

#[derive(Clone)]
pub struct Inertia {
    cfg: InertiaConfig,
    version: String,
}

/// Built on the first SSR call, so `Inertia::new` stays cheap enough to call per request.
static SSR_CLIENT: std::sync::LazyLock<reqwest::Client> = std::sync::LazyLock::new(reqwest::Client::new);

impl Inertia {
    pub fn new(cfg: InertiaConfig) -> Self {
        let version = cfg.version.clone().unwrap_or_else(|| {
            default_version(cfg.public_dir.as_deref(), cfg.asset_url.as_deref(), cfg.version_algo)
        });
        Self { cfg, version }
    }

    pub fn version(&self) -> &str {
        &self.version
    }
    pub fn config(&self) -> &InertiaConfig {
        &self.cfg
    }

    /// `Inertia::render`.
    pub fn render(&self, req: &InertiaRequest, component: &str, props: Props) -> InertiaResponse {
        let (page, forget) = self.page(req, component, props);
        self.respond(req, component, page, forget, None)
    }

    /// `render`, with full page loads server-rendered by the Node SSR server at `ssr_url` (what PHP's
    /// `@inertia` does). Falls back to client-side rendering when SSR is off or fails.
    pub async fn render_ssr(&self, req: &InertiaRequest, component: &str, props: Props) -> InertiaResponse {
        let (page, forget) = self.page(req, component, props);
        let ssr = if req.is_inertia() { None } else { self.ssr(&page).await };
        self.respond(req, component, page, forget, ssr)
    }

    /// `HttpGateway::dispatch`: `(head, body)`.
    async fn ssr(&self, page: &J) -> Option<(String, String)> {
        let base = self.cfg.ssr_url.as_deref()?;
        // `npm run dev` leaves public/hot: the Vite dev server renders
        let hot = self.cfg.public_dir.as_ref().and_then(|d| std::fs::read_to_string(std::path::Path::new(d).join("hot")).ok());
        let url = match &hot {
            Some(h) => format!("{}/__inertia_ssr", h.trim().trim_end_matches('/')),
            None => format!("{}/render", base.trim_end_matches('/')),
        };
        let sent = SSR_CLIENT
            .post(url)
            .timeout(self.cfg.ssr_timeout)
            .header("content-type", "application/json")
            .header("accept", "application/json")
            .body(php_json(page, false))
            .send()
            .await;
        let (status, text) = match sent {
            Ok(r) => (r.status(), r.text().await.unwrap_or_default()),
            Err(e) => {
                eprintln!("laneshift inertia: SSR failed: {e}");
                return None;
            }
        };
        if status.as_u16() >= 400 {
            // the body can echo the page props (user data), so it is not logged
            eprintln!("laneshift inertia: SSR failed: HTTP {status}");
            return None;
        }
        let data: J = serde_json::from_str(&text).ok()?;
        if data.as_object().is_none_or(|o| o.is_empty()) {
            return None;
        }
        let head = data["head"].as_array().map(|h| h.iter().filter_map(J::as_str).collect::<Vec<_>>().join("\n"));
        Some((head.unwrap_or_default(), data["body"].as_str().unwrap_or("").to_string()))
    }

    /// The page object, and the session keys it consumed.
    fn page(&self, req: &InertiaRequest, component: &str, props: Props) -> (J, Vec<&'static str>) {
        let mut shared = Props::new().set("errors", Prop::always(self.errors_json(req)));
        if let Some(f) = &self.cfg.share {
            for (k, p) in f(req).0 {
                shared.put(&k, p);
            }
        }
        for (k, p) in req.shared.0.iter().cloned() {
            shared.put(&k, p);
        }
        let mut r = Resolver::new(req, component);
        let mut resolved = J::Object(r.resolve(&shared, &props));
        let big = req.preserve_big_integers.unwrap_or(self.cfg.preserve_big_integers);
        if big {
            wrap_big_integers(&mut resolved);
        }
        let mut page = Map::new();
        page.insert("component".into(), component.into());
        page.insert("props".into(), resolved);
        page.insert("url".into(), page_url(&req.url).into());
        page.insert("version".into(), self.version.clone().into());
        for (k, v) in r.metadata() {
            page.insert(k.into(), v);
        }
        if big {
            page.insert("preserveBigIntegers".into(), true.into());
        }
        let mut forget = vec![];
        if req.session.clear_history {
            page.insert("clearHistory".into(), true.into());
            forget.push("inertia.clear_history");
        }
        if self.cfg.encrypt_history {
            page.insert("encryptHistory".into(), true.into());
        }
        if !req.session.flash.is_empty() {
            let mut flash = J::Object(req.session.flash.clone());
            if big {
                wrap_big_integers(&mut flash);
            }
            page.insert("flash".into(), flash);
        }
        if req.session.preserve_fragment {
            page.insert("preserveFragment".into(), true.into());
            forget.push("inertia.preserve_fragment");
        }
        (J::Object(page), forget)
    }

    fn respond(&self, req: &InertiaRequest, component: &str, page: J, forget: Vec<&'static str>, ssr: Option<(String, String)>) -> InertiaResponse {
        let mut res = if req.is_inertia() {
            InertiaResponse::new(200, php_json(&page, false))
                .with_header("content-type", "application/json")
                .with_header("x-inertia", "true")
        } else {
            let (head, ssr_body) = ssr.map_or((String::new(), None), |(h, b)| (h, Some(b)));
            let p = Page { value: page, root_id: self.cfg.root_id.clone(), mode: self.cfg.page_mode, head, ssr_body };
            InertiaResponse::new(200, (self.cfg.root_view)(&p)).with_header("content-type", "text/html; charset=utf-8")
        };
        res.forget = forget;
        res.component = Some(component.into());
        res
    }

    /// `Inertia::location`: a full-page visit to `url` (409 for Inertia requests, else a redirect).
    pub fn location(&self, req: &InertiaRequest, url: &str) -> InertiaResponse {
        if req.is_inertia() {
            InertiaResponse::new(409, "").with_header("x-inertia-location", url)
        } else {
            self.redirect(req, url)
        }
    }

    /// A 302 to `to` (`finish` turns it into a 303 where Inertia needs it).
    pub fn redirect(&self, _req: &InertiaRequest, to: &str) -> InertiaResponse {
        InertiaResponse::new(302, "").with_header("location", to)
    }

    /// `Middleware::handle` after the controller ran.
    pub fn finish(&self, req: &InertiaRequest, mut res: InertiaResponse) -> InertiaResponse {
        let vary = match res.header("vary") {
            Some(v) if !v.split(',').any(|p| p.trim().eq_ignore_ascii_case("x-inertia")) => format!("{v}, X-Inertia"),
            Some(v) => v.to_string(),
            None => "X-Inertia".to_string(),
        };
        res.set("vary", &vary);
        let is_redirect = res.is_redirect();
        if is_redirect || (res.status == 409 && res.headers.contains_key("x-inertia-location")) {
            res.reflash = true;
        }
        if !req.is_inertia() {
            return res;
        }
        let previous = self.previous_url(req, &res);
        if req.method == "GET" && req.header("x-inertia-version").unwrap_or("") != self.version {
            // onVersionChange: replace whatever the controller produced with a location response.
            res = InertiaResponse::new(409, "")
                .with_header("x-inertia-location", &req.full_url())
                .with_header("x-inertia-version", &self.version)
                .with_header("vary", &vary);
            res.reflash = true;
        }
        if res.status == 200 && res.body.is_empty() {
            // onEmptyResponse: Redirect::back()
            let back = req.header("referer").filter(|r| !r.is_empty()).unwrap_or("/").to_string();
            res = InertiaResponse::new(302, "").with_header("location", &back).with_header("vary", &vary);
            res.reflash = true;
        }
        if res.status == 302 && matches!(req.method.as_str(), "PUT" | "PATCH" | "DELETE" | "QUERY") {
            res.status = 303;
        }
        if is_redirect_status(res.status)
            && res.header("location").is_some_and(|l| l.contains('#'))
            && !req.is_prefetch()
        {
            let loc = res.header("location").unwrap_or("").to_string();
            let reflash = res.reflash;
            res = InertiaResponse::new(409, "").with_header("x-inertia-redirect", &loc).with_header("vary", &vary);
            res.reflash = reflash;
        }
        res.previous_url = previous;
        res
    }

    /// `Middleware::shouldStoreCurrentUrl`, asked of the controller's response (before the version and redirect rules).
    fn previous_url(&self, req: &InertiaRequest, res: &InertiaResponse) -> Option<(String, Option<String>)> {
        let partial = req.header("x-inertia-partial-component").filter(|c| !c.is_empty());
        let store = self.cfg.store_previous_url
            && req.method == "GET"
            && req.header("x-requested-with") == Some("XMLHttpRequest")
            && !req.is_prefetch()
            && req.header("precognition") != Some("true")
            && !partial.is_some_and(|c| res.component.as_deref() == Some(c));
        store.then(|| (format!("{}{}", req.origin, full_path(&req.url)), req.route_name.clone()))
    }

    /// `Middleware::resolveValidationErrors`.
    fn errors_json(&self, req: &InertiaRequest) -> J {
        let bags: Map<String, J> = req
            .session
            .errors
            .iter()
            .map(|(bag, fields)| {
                let m: Map<String, J> = fields
                    .iter()
                    .map(|(f, msgs)| {
                        let v = if self.cfg.with_all_errors {
                            J::Array(msgs.iter().map(|s| s.as_str().into()).collect())
                        } else {
                            msgs.first().map(|s| s.as_str().into()).unwrap_or(J::Null)
                        };
                        (f.clone(), v)
                    })
                    .collect();
                (bag.clone(), J::Object(m))
            })
            .collect();
        match (bags.get("default"), req.header("x-inertia-error-bag").filter(|h| !h.is_empty())) {
            (Some(d), Some(name)) => J::Object(Map::from_iter([(name.to_string(), d.clone())])),
            (Some(d), None) => d.clone(),
            _ => J::Object(bags),
        }
    }
}

/// Symfony's `normalizeQueryString`: decoded, sorted by key, re-encoded (RFC 3986).
// ponytail: `a[]` lists and `a[k]` keep their order under `a`; deeper PHP array merging is not reproduced.
fn normalize_query(qs: &str) -> String {
    use percent_encoding::{percent_decode_str, utf8_percent_encode, AsciiSet, NON_ALPHANUMERIC};
    const ENCODE: &AsciiSet = &NON_ALPHANUMERIC.remove(b'-').remove(b'.').remove(b'_').remove(b'~');
    let dec = |s: &str| percent_decode_str(&s.replace('+', " ")).decode_utf8_lossy().into_owned();
    let mut pairs: Vec<(String, String)> = vec![];
    for part in qs.split('&').filter(|p| !p.is_empty()) {
        let (k, v) = part.split_once('=').unwrap_or((part, ""));
        let (mut k, v) = (dec(k).trim_start().to_string(), dec(v));
        if let Some(base) = k.strip_suffix("[]") {
            let prefix = format!("{base}[");
            k = format!("{base}[{}]", pairs.iter().filter(|(x, _)| x.starts_with(&prefix)).count());
        }
        match pairs.iter_mut().find(|(x, _)| *x == k) {
            Some(p) => p.1 = v,
            None => pairs.push((k, v)),
        }
    }
    pairs.sort_by(|a, b| a.0.split('[').next().cmp(&b.0.split('[').next()));
    let enc = |s: &str| utf8_percent_encode(s, ENCODE).to_string();
    pairs.iter().map(|(k, v)| format!("{}={}", enc(k), enc(v))).collect::<Vec<_>>().join("&")
}

/// `Request::fullUrl()` without the origin: no trailing slash, normalized query.
fn full_path(url: &str) -> String {
    let (path, qs) = url.split_once('?').unwrap_or((url, ""));
    let path = path.trim_matches('/');
    let path = if path.is_empty() { String::new() } else { format!("/{path}") };
    match normalize_query(qs) {
        q if q.is_empty() => path,
        q if path.is_empty() => format!("/?{q}"),
        q => format!("{path}?{q}"),
    }
}

/// `Response::getUrl`: `full_path`, keeping the request's trailing slash.
fn page_url(url: &str) -> String {
    let mut out = full_path(url);
    if !out.starts_with('/') {
        out.insert(0, '/');
    }
    if url.split('?').next().unwrap_or("").ends_with('/') {
        let at = out.find('?').unwrap_or(out.len());
        if !out[..at].ends_with('/') {
            out.insert(at, '/');
        }
    }
    out
}

fn wrap_big_integers(v: &mut J) {
    match v {
        J::Number(n) => {
            let big = n.as_i64().map_or(n.is_u64(), |i| !(-MAX_SAFE_INTEGER..=MAX_SAFE_INTEGER).contains(&i));
            if big {
                *v = J::Object(Map::from_iter([("$bigint".to_string(), J::String(n.to_string()))]));
            }
        }
        J::Array(a) => a.iter_mut().for_each(wrap_big_integers),
        J::Object(m) => m.values_mut().for_each(wrap_big_integers),
        _ => {}
    }
}

fn is_redirect_status(s: u16) -> bool {
    matches!(s, 301 | 302 | 303 | 307 | 308)
}

/// `Middleware::version` defaults.
pub fn default_version(public_dir: Option<&str>, asset_url: Option<&str>, algo: VersionAlgo) -> String {
    if let Some(u) = asset_url.filter(|u| !u.is_empty()) {
        return hash(u.as_bytes(), algo);
    }
    let Some(dir) = public_dir else { return String::new() };
    for f in ["build/manifest.json", "mix-manifest.json"] {
        if let Ok(b) = std::fs::read(std::path::Path::new(dir).join(f)) {
            return hash(&b, algo);
        }
    }
    String::new()
}

pub fn hash(b: &[u8], algo: VersionAlgo) -> String {
    match algo {
        VersionAlgo::Xxh128 => format!("{:032x}", xxhash_rust::xxh3::xxh3_128(b)),
        VersionAlgo::Md5 => {
            use md5::{Digest, Md5};
            hex::encode(Md5::digest(b))
        }
    }
}

// ---------- props resolver ----------

struct Resolver {
    is_partial: bool,
    is_inertia: bool,
    only: Option<Vec<String>>,
    except: Option<Vec<String>>,
    reset: Vec<String>,
    loaded_once: Vec<String>,
    prepend_intent: bool,
    rescued: Vec<String>,
    scroll: Vec<(String, J)>,
    live: Vec<(String, J)>,
    shared_keys: Vec<String>,
    deferred: Vec<(String, Vec<String>)>,
    merge: Vec<String>,
    prepend: Vec<String>,
    deep: Vec<String>,
    match_on: Vec<String>,
    once: Vec<(String, J)>,
}

fn header_list(req: &InertiaRequest, name: &str) -> Option<Vec<String>> {
    let v: Vec<String> =
        req.header(name).unwrap_or("").split(',').filter(|s| !s.is_empty() && *s != "0").map(String::from).collect();
    (!v.is_empty()).then_some(v)
}

fn same_or_desc(path: &str, parent: &str) -> bool {
    path == parent || path.strip_prefix(parent).is_some_and(|r| r.starts_with('.'))
}

impl Resolver {
    fn new(req: &InertiaRequest, component: &str) -> Self {
        Self {
            is_partial: req.header("x-inertia-partial-component") == Some(component),
            is_inertia: req.is_inertia(),
            only: header_list(req, "x-inertia-partial-data"),
            except: header_list(req, "x-inertia-partial-except"),
            reset: header_list(req, "x-inertia-reset").unwrap_or_default(),
            loaded_once: header_list(req, "x-inertia-except-once-props").unwrap_or_default(),
            prepend_intent: req.header("x-inertia-infinite-scroll-merge-intent") == Some("prepend"),
            rescued: vec![],
            scroll: vec![],
            live: vec![],
            shared_keys: vec![],
            deferred: vec![],
            merge: vec![],
            prepend: vec![],
            deep: vec![],
            match_on: vec![],
            once: vec![],
        }
    }

    fn resolve(&mut self, shared: &Props, props: &Props) -> Map<String, J> {
        for (k, _) in &shared.0 {
            let top = k.split('.').next().unwrap_or(k).to_string();
            if !self.shared_keys.contains(&top) {
                self.shared_keys.push(top);
            }
        }
        let mut all = shared.clone();
        for (k, p) in &props.0 {
            all.put(k, p.clone());
        }
        let all = unpack_dots(all);
        self.props(&all, "", false)
    }

    fn metadata(&self) -> Vec<(&'static str, J)> {
        let strs = |v: &Vec<String>| J::Array(v.iter().map(|s| s.as_str().into()).collect());
        let mut out = vec![];
        let mut add = |k, v: J, empty: bool| {
            if !empty {
                out.push((k, v))
            }
        };
        add("sharedProps", strs(&self.shared_keys), self.shared_keys.is_empty());
        add("mergeProps", strs(&self.merge), self.merge.is_empty());
        add("prependProps", strs(&self.prepend), self.prepend.is_empty());
        add("deepMergeProps", strs(&self.deep), self.deep.is_empty());
        add("matchPropsOn", strs(&self.match_on), self.match_on.is_empty());
        let d: Map<String, J> = self.deferred.iter().map(|(g, v)| (g.clone(), strs(v))).collect();
        add("deferredProps", J::Object(d), self.deferred.is_empty());
        add("rescuedProps", strs(&self.rescued), self.rescued.is_empty());
        let obj = |v: &Vec<(String, J)>| J::Object(v.iter().cloned().collect());
        add("scrollProps", obj(&self.scroll), self.scroll.is_empty());
        add("onceProps", obj(&self.once), self.once.is_empty());
        add("liveProps", obj(&self.live), self.live.is_empty());
        out
    }

    fn props(&mut self, props: &Props, prefix: &str, parent_resolved: bool) -> Map<String, J> {
        let mut out = Map::new();
        for (key, prop) in &props.0 {
            let path = if prefix.is_empty() { key.clone() } else { format!("{prefix}.{key}") };
            if !self.should_include(prop, &path, parent_resolved) {
                continue;
            }
            if !self.is_partial && self.exclude_from_initial(prop, &path) {
                continue;
            }
            // resolve before the metadata: a rescued prop leaves none, scroll metadata reads the value
            let value = match &prop.kind {
                Kind::Object(_) => None,
                Kind::Value(v) | Kind::Always(v) => Some(v.clone()),
                Kind::Lazy(f) | Kind::Optional(f) => Some(f()),
                Kind::Defer(f, _) => match f() {
                    Ok(v) => Some(v),
                    Err(e) => {
                        eprintln!("laneshift inertia: rescued prop {path}: {e}");
                        self.rescued.push(path);
                        continue;
                    }
                },
            };
            match (&prop.scroll, &value) {
                (Some(s), Some(v)) => {
                    // ScrollProp::configureMergeIntent
                    let mut p = prop.clone();
                    let opts = p.opts();
                    if self.prepend_intent { &mut opts.prepend_paths } else { &mut opts.append_paths }.push(s.wrapper.clone());
                    self.collect_merge(&p, &path);
                    let m = (s.meta)(v);
                    let reset = self.reset.contains(&path);
                    let meta = serde_json::json!({"pageName": m.page_name, "previousPage": m.previous,
                        "nextPage": m.next, "currentPage": m.current, "reset": reset});
                    self.scroll.push((path.clone(), meta));
                }
                _ => self.collect_merge(prop, &path),
            }
            self.collect_once(prop, &path);
            self.collect_live(prop, &path, parent_resolved);
            let v = match (&prop.kind, value) {
                (Kind::Object(inner), _) => J::Object(self.props(inner, &path, parent_resolved)),
                (Kind::Value(_) | Kind::Always(_), Some(v)) => self.children(&v, &path, parent_resolved),
                (_, v) => self.children(&v.unwrap_or_default(), &path, true),
            };
            out.insert(key.clone(), v);
        }
        out
    }

    /// Arrays and objects are walked so partial `only`/`except` paths can reach into them.
    fn children(&self, v: &J, path: &str, parent_resolved: bool) -> J {
        if !self.is_partial || parent_resolved {
            return v.clone();
        }
        let keep = |p: &str| self.path_matches(p);
        match v {
            J::Object(m) => J::Object(
                m.iter()
                    .filter_map(|(k, c)| {
                        let p = format!("{path}.{k}");
                        keep(&p).then(|| (k.clone(), self.children(c, &p, false)))
                    })
                    .collect(),
            ),
            J::Array(a) => {
                let kept: Vec<(usize, J)> = a
                    .iter()
                    .enumerate()
                    .filter_map(|(i, c)| {
                        let p = format!("{path}.{i}");
                        keep(&p).then(|| (i, self.children(c, &p, false)))
                    })
                    .collect();
                if kept.len() == a.len() {
                    J::Array(kept.into_iter().map(|(_, c)| c).collect())
                } else {
                    // PHP: a list with holes encodes as an object.
                    J::Object(kept.into_iter().map(|(i, c)| (i.to_string(), c)).collect())
                }
            }
            _ => v.clone(),
        }
    }

    fn should_include(&self, prop: &Prop, path: &str, parent_resolved: bool) -> bool {
        if !self.is_partial || matches!(prop.kind, Kind::Always(_)) || parent_resolved {
            return true;
        }
        self.path_matches(path)
    }

    fn path_matches(&self, path: &str) -> bool {
        if let Some(only) = &self.only {
            let hit = only.iter().any(|o| same_or_desc(path, o) || o.starts_with(&format!("{path}.")));
            if !hit {
                return false;
            }
        }
        !self.except.as_ref().is_some_and(|ex| ex.iter().any(|e| same_or_desc(path, e)))
    }

    fn included_in_partial_metadata(&self, path: &str) -> bool {
        if self.only.as_ref().is_some_and(|o| !o.iter().any(|p| same_or_desc(path, p))) {
            return false;
        }
        !self.except.as_ref().is_some_and(|ex| ex.iter().any(|e| same_or_desc(path, e)))
    }

    fn loaded_by_client(&self, prop: &Prop, path: &str) -> bool {
        prop.once.as_ref().is_some_and(|o| {
            !o.refresh && self.loaded_once.iter().any(|k| k == o.key.as_deref().unwrap_or(path))
        })
    }

    fn exclude_from_initial(&mut self, prop: &Prop, path: &str) -> bool {
        // excluding a prop from the first load never removes its live listeners
        self.collect_live(prop, path, false);
        match &prop.kind {
            Kind::Optional(_) | Kind::Defer(..) => {
                if let Kind::Defer(_, group) = &prop.kind {
                    if !self.loaded_by_client(prop, path) {
                        match self.deferred.iter_mut().find(|(g, _)| g == group) {
                            Some((_, v)) => v.push(path.into()),
                            None => self.deferred.push((group.clone(), vec![path.into()])),
                        }
                    }
                }
                self.collect_merge(prop, path);
                self.collect_once(prop, path);
                true
            }
            _ if self.is_inertia && self.loaded_by_client(prop, path) => {
                self.collect_once(prop, path);
                true
            }
            _ => false,
        }
    }

    fn collect_live(&mut self, prop: &Prop, path: &str, parent_resolved: bool) {
        let Some(live) = &prop.live else { return };
        let bypasses = matches!(prop.kind, Kind::Always(_)) || parent_resolved;
        if self.is_partial && !bypasses && !self.included_in_partial_metadata(path) {
            return;
        }
        let mut listeners: Vec<(&LiveChannel, Vec<&String>)> = vec![];
        for (channel, events) in &live.listens {
            let at = listeners.iter().position(|(c, _)| *c == channel).unwrap_or_else(|| {
                listeners.push((channel, vec![]));
                listeners.len() - 1
            });
            for e in events {
                if !listeners[at].1.contains(&e) {
                    listeners[at].1.push(e);
                }
            }
        }
        let listeners: Vec<J> = listeners
            .into_iter()
            .map(|(c, e)| serde_json::json!({"channel": {"name": c.name, "type": c.kind}, "events": e}))
            .collect();
        let mut v = serde_json::json!({"listeners": listeners});
        if let Some(ms) = live.throttle {
            v["throttle"] = ms.into();
        }
        match self.live.iter_mut().find(|(p, _)| p == path) {
            Some(e) => e.1 = v,
            None => self.live.push((path.into(), v)),
        }
    }

    fn collect_merge(&mut self, prop: &Prop, path: &str) {
        if let Some(m) = &prop.merge {
            if !self.reset.iter().any(|r| r == path) && (!self.is_partial || self.included_in_partial_metadata(path)) {
                if m.deep {
                    self.deep.push(path.into());
                } else if m.append_paths.is_empty() && m.prepend_paths.is_empty() {
                    if m.append_root { self.merge.push(path.into()) } else { self.prepend.push(path.into()) }
                } else {
                    self.merge.extend(m.append_paths.iter().map(|p| format!("{path}.{p}")));
                    self.prepend.extend(m.prepend_paths.iter().map(|p| format!("{path}.{p}")));
                }
                self.match_on.extend(m.match_on.iter().map(|s| format!("{path}.{s}")));
            }
        }
    }

    fn collect_once(&mut self, prop: &Prop, path: &str) {
        let Some(o) = &prop.once else { return };
        if self.is_partial && !self.included_in_partial_metadata(path) {
            return;
        }
        let key = o.key.clone().unwrap_or_else(|| path.to_string());
        let v = serde_json::json!({"prop": path, "expiresAt": o.expires_at});
        match self.once.iter_mut().find(|(k, _)| *k == key) {
            Some(e) => e.1 = v,
            None => self.once.push((key, v)),
        }
    }
}

/// `unpackDotProps`: `a.b` keys become nested objects (closures run now).
fn unpack_dots(props: Props) -> Props {
    let mut out = Props::new();
    let mut dotted = vec![];
    for (k, p) in props.0 {
        if k.contains('.') { dotted.push((k, p)) } else { out.put(&k, p) }
    }
    for (k, p) in dotted {
        let p = match p.kind {
            Kind::Lazy(f) if p.once.is_none() && p.merge.is_none() && p.live.is_none() => Prop::value(f()),
            _ => p,
        };
        let parts: Vec<&str> = k.split('.').collect();
        set_nested(&mut out, &parts, p);
    }
    out
}

fn set_nested(props: &mut Props, parts: &[&str], p: Prop) {
    if parts.len() == 1 {
        props.put(parts[0], p);
        return;
    }
    let idx = props.0.iter().position(|(k, _)| k == parts[0]);
    match idx {
        Some(i) if matches!(props.0[i].1.kind, Kind::Object(_)) => {
            if let Kind::Object(inner) = &mut props.0[i].1.kind {
                set_nested(inner, &parts[1..], p);
            }
        }
        _ => {
            let mut inner = Props::new();
            set_nested(&mut inner, &parts[1..], p);
            props.put(parts[0], Prop::object(inner));
        }
    }
}

// ---------- PHP json_encode ----------

fn html_escape(s: &str) -> String {
    s.replace('&', "&amp;").replace('<', "&lt;").replace('>', "&gt;").replace('"', "&quot;").replace('\'', "&#039;")
}

/// `json_encode` as PHP does it: `/` escaped, non-ASCII as `\uXXXX`; `hex_tag` = `JSON_HEX_TAG`.
pub fn php_json(v: &J, hex_tag: bool) -> String {
    let mut o = String::new();
    enc(v, hex_tag, &mut o);
    o
}

fn enc(v: &J, hex_tag: bool, o: &mut String) {
    match v {
        J::Null => o.push_str("null"),
        J::Bool(b) => o.push_str(if *b { "true" } else { "false" }),
        J::Number(n) => o.push_str(&n.to_string()),
        J::String(s) => enc_str(s, hex_tag, o),
        J::Array(a) => {
            o.push('[');
            for (i, x) in a.iter().enumerate() {
                if i > 0 {
                    o.push(',');
                }
                enc(x, hex_tag, o);
            }
            o.push(']');
        }
        J::Object(m) => {
            o.push('{');
            for (i, (k, x)) in m.iter().enumerate() {
                if i > 0 {
                    o.push(',');
                }
                enc_str(k, hex_tag, o);
                o.push(':');
                enc(x, hex_tag, o);
            }
            o.push('}');
        }
    }
}

fn enc_str(s: &str, hex_tag: bool, o: &mut String) {
    use std::fmt::Write;
    o.push('"');
    for c in s.chars() {
        match c {
            '"' => o.push_str("\\\""),
            '\\' => o.push_str("\\\\"),
            '/' => o.push_str("\\/"),
            '\u{8}' => o.push_str("\\b"),
            '\u{c}' => o.push_str("\\f"),
            '\n' => o.push_str("\\n"),
            '\r' => o.push_str("\\r"),
            '\t' => o.push_str("\\t"),
            '<' if hex_tag => o.push_str("\\u003C"),
            '>' if hex_tag => o.push_str("\\u003E"),
            c if (c as u32) < 0x20 || (c as u32) > 0x7f => {
                let mut b = [0u16; 2];
                for u in c.encode_utf16(&mut b) {
                    let _ = write!(o, "\\u{:04x}", u);
                }
            }
            c => o.push(c),
        }
    }
    o.push('"');
}

#[cfg(feature = "axum")]
impl axum::response::IntoResponse for InertiaResponse {
    fn into_response(self) -> axum::response::Response {
        let mut r = axum::response::Response::new(axum::body::Body::from(self.body));
        *r.status_mut() = http::StatusCode::from_u16(self.status).unwrap_or(http::StatusCode::OK);
        *r.headers_mut() = self.headers;
        r
    }
}
