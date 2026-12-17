//! API resources and pagination, byte-for-byte what `JsonResource::collection($paginator)->toResponse()` prints
//! in Laravel 12: `{"data":..}` plus `links` and `meta` for length-aware, simple and cursor paginators.
use base64::{engine::general_purpose::URL_SAFE_NO_PAD as B64URL, Engine};
use serde_json::{json, Map, Value};

/// `JsonResource::make($item)` / `JsonResource::collection($items)` without a paginator.
pub struct Resource;

impl Resource {
    pub fn make(item: Value) -> Value {
        json!({ "data": item })
    }
    pub fn collection(items: Vec<Value>) -> Value {
        json!({ "data": items })
    }
}

const ON_EACH_SIDE: i64 = 3; // LengthAwarePaginator default

/// `http_build_query($pairs, '', '&', PHP_QUERY_RFC3986)`.
fn rawurlencode(s: &str) -> String {
    const SET: &percent_encoding::AsciiSet = &percent_encoding::NON_ALPHANUMERIC.remove(b'-').remove(b'_').remove(b'.').remove(b'~');
    percent_encoding::utf8_percent_encode(s, SET).to_string()
}

/// The paginator constructors trim trailing slashes, except from a bare `/`.
fn trim_path(path: &str) -> &str {
    if path == "/" { path } else { path.trim_end_matches('/') }
}

/// `$paginator->url($n)`: the caller's query first (`appends()` never keeps the page parameter), then the page.
fn url(path: &str, query: &[(&str, &str)], name: &str, value: &str) -> String {
    let mut pairs: Vec<(&str, &str)> = query.iter().filter(|(k, _)| *k != name).copied().collect();
    pairs.push((name, value));
    let q = pairs.iter().map(|(k, v)| format!("{}={}", rawurlencode(k), rawurlencode(v))).collect::<Vec<_>>().join("&");
    format!("{path}{}{q}", if path.contains('?') { '&' } else { '?' })
}

/// `UrlWindow::get()`: pages and `"..."` gaps (`None`) the paginator shows.
fn window(current: i64, last: i64) -> Vec<Option<i64>> {
    let range = |a: i64, b: i64| (a..=b).map(Some);
    let (first, slider, tail): (Vec<_>, Option<Vec<_>>, Option<Vec<_>>) = if last < ON_EACH_SIDE * 2 + 8 {
        (range(1, last).collect(), None, None)
    } else {
        let w = ON_EACH_SIDE + 4;
        if current <= w {
            (range(1, w + ON_EACH_SIDE).collect(), None, Some(range(last - 1, last).collect()))
        } else if current > last - w {
            (range(1, 2).collect(), None, Some(range(last - (w + ON_EACH_SIDE - 1), last).collect()))
        } else {
            (range(1, 2).collect(), Some(range(current - ON_EACH_SIDE, current + ON_EACH_SIDE).collect()), Some(range(last - 1, last).collect()))
        }
    };
    let mut out = first;
    if let Some(s) = slider {
        out.push(None);
        out.extend(s);
    }
    if let Some(t) = tail {
        out.push(None);
        out.extend(t);
    }
    out
}

/// `LengthAwarePaginator` as an API resource response. `items` is the current page only.
pub fn paginate(items: Vec<Value>, total: i64, per_page: i64, page: i64, path: &str, query: &[(&str, &str)]) -> Value {
    let (per_page, page, path) = (per_page.max(1), page.max(1), trim_path(path));
    let last = ((total + per_page - 1) / per_page).max(1);
    let u = |p: i64| url(path, query, "page", &p.to_string());
    let (prev, next) = ((page > 1).then(|| u(page - 1)), (page < last).then(|| u(page + 1)));
    let link = |url: Option<String>, label: String, page: Option<i64>, active: bool| json!({"url": url, "label": label, "page": page, "active": active});
    let mut links = vec![link(prev.clone(), "&laquo; Previous".into(), (page > 1).then_some(page - 1), false)];
    for p in window(page, last) {
        links.push(match p {
            Some(p) => link(Some(u(p)), p.to_string(), Some(p), p == page),
            None => json!({"url": null, "label": "...", "active": false}), // Laravel omits `page` here
        });
    }
    links.push(link(next.clone(), "Next &raquo;".into(), (page < last).then_some(page + 1), false));
    let n = items.len() as i64;
    let (from, to) = if n > 0 { (Some((page - 1) * per_page + 1), Some((page - 1) * per_page + n)) } else { (None, None) };
    json!({
        "data": items,
        "links": {"first": u(1), "last": u(last), "prev": prev, "next": next},
        "meta": {"current_page": page, "from": from, "last_page": last, "links": links, "path": path, "per_page": per_page, "to": to, "total": total},
    })
}

/// `simplePaginate`: pass up to `per_page + 1` rows (Laravel fetches one extra to learn if there is a next page).
pub fn simple_paginate(mut items: Vec<Value>, per_page: i64, page: i64, path: &str, query: &[(&str, &str)]) -> Value {
    let (per_page, page, path) = (per_page.max(1), page.max(1), trim_path(path));
    let more = items.len() as i64 > per_page;
    items.truncate(per_page as usize);
    let u = |p: i64| url(path, query, "page", &p.to_string());
    let n = items.len() as i64;
    let (from, to) = if n > 0 { (Some((page - 1) * per_page + 1), Some((page - 1) * per_page + n)) } else { (None, None) };
    json!({
        "data": items,
        "links": {"first": u(1), "last": null, "prev": (page > 1).then(|| u(page - 1)), "next": more.then(|| u(page + 1))},
        "meta": {"current_page": page, "current_page_url": u(page), "from": from, "path": path, "per_page": per_page, "to": to},
    })
}

/// A cursor: the sort-column values of the boundary row plus the direction (`_pointsToNextItems`).
#[derive(Debug, Clone, PartialEq)]
pub struct Cursor {
    pub params: Vec<(String, Value)>,
    pub points_to_next: bool,
}

impl Cursor {
    /// `Cursor::fromEncoded`. `None` for anything Laravel would reject.
    pub fn decode(s: &str) -> Option<Cursor> {
        let raw = crate::php::base64(&s.replace('-', "+").replace('_', "/"));
        let Value::Object(mut o) = serde_json::from_slice(&raw).ok()? else { return None };
        let points_to_next = crate::flags::truthy(&o.shift_remove("_pointsToNextItems")?); // only its truthiness counts
        Some(Cursor { params: o.into_iter().collect(), points_to_next })
    }
    pub fn encode(&self) -> String {
        let mut o: Map<String, Value> = self.params.iter().cloned().collect();
        o.insert("_pointsToNextItems".into(), self.points_to_next.into());
        B64URL.encode(crate::php::json_encode(&Value::Object(o)))
    }
    fn for_item(item: &Value, columns: &[&str], next: bool) -> Cursor {
        Cursor { params: columns.iter().map(|c| (c.to_string(), item.get(*c).cloned().unwrap_or(Value::Null))).collect(), points_to_next: next }
    }
}

/// `cursorPaginate`: pass what the query returned (`per_page + 1` rows, in query order; for a cursor that points to
/// previous items Laravel reverses them, so do the same: this does it for you). `columns` = the order-by columns.
pub fn cursor_paginate(mut items: Vec<Value>, per_page: i64, cursor: Option<&Cursor>, columns: &[&str], path: &str, query: &[(&str, &str)]) -> Value {
    let (per_page, path) = (per_page.max(1), trim_path(path));
    let more = items.len() as i64 > per_page;
    items.truncate(per_page as usize);
    if cursor.is_some_and(|c| !c.points_to_next) {
        items.reverse();
    }
    let next = (!items.is_empty() && !(cursor.is_none() && !more) && !(cursor.is_some_and(|c| c.points_to_next) && !more))
        .then(|| Cursor::for_item(items.last().unwrap(), columns, true).encode());
    let prev = (!items.is_empty() && !(cursor.is_none() || (cursor.is_some_and(|c| !c.points_to_next) && !more)))
        .then(|| Cursor::for_item(&items[0], columns, false).encode());
    let u = |c: &Option<String>| c.as_ref().map(|c| url(path, query, "cursor", c));
    json!({
        "data": items,
        "links": {"first": null, "last": null, "prev": u(&prev), "next": u(&next)},
        "meta": {"path": path, "per_page": per_page, "next_cursor": next, "prev_cursor": prev},
    })
}
