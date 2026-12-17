//! What Laravel's URL generator does to a path and query before it signs them: PHP's `parse_str`, `ksort` and
//! `http_build_query` (RFC 3986), then `RouteUrlGenerator`'s placement of numeric keys. Only signing uses this;
//! verification reads the request's bytes as they are.
use crate::php::is_numeric;
use percent_encoding::{percent_decode, percent_encode, AsciiSet, NON_ALPHANUMERIC};
use std::cmp::Ordering;

const RAW: &AsciiSet = &NON_ALPHANUMERIC.remove(b'-').remove(b'_').remove(b'.').remove(b'~');

/// PHP's `rawurlencode`.
fn encode(b: &[u8]) -> String {
    percent_encode(b, RAW).to_string()
}

enum Val {
    Str(Vec<u8>),
    Array(PhpArray),
}

/// A PHP array of query values: insertion order, a later write keeps the key's place.
#[derive(Default)]
pub(super) struct PhpArray {
    items: Vec<(Vec<u8>, Val)>,
    /// The key `[]` takes.
    next: Option<i64>,
}

fn int_key(k: &[u8]) -> Option<i64> {
    let n: i64 = std::str::from_utf8(k).ok()?.parse().ok()?;
    (n.to_string().as_bytes() == k).then_some(n)
}

impl PhpArray {
    fn position(&self, k: &[u8]) -> Option<usize> {
        self.items.iter().position(|(key, _)| key == k)
    }

    /// The index of `k`, adding it with `v` when it is new.
    fn entry(&mut self, k: Vec<u8>, v: impl FnOnce() -> Val) -> usize {
        self.position(&k).unwrap_or_else(|| {
            if let Some(n) = int_key(&k) {
                if self.next.is_none_or(|next| n >= next) {
                    self.next = Some(n.saturating_add(1));
                }
            }
            self.items.push((k, v()));
            self.items.len() - 1
        })
    }

    pub(super) fn set(&mut self, k: &[u8], v: Vec<u8>) {
        let i = self.entry(k.to_vec(), || Val::Str(Vec::new()));
        self.items[i].1 = Val::Str(v);
    }

    pub(super) fn del(&mut self, k: &[u8]) {
        self.items.retain(|(key, _)| key != k);
    }

    /// `ksort`. An insertion sort, as PHP's is for small arrays: PHP's order over mixed keys is not a total one,
    /// which `sort_by` may panic on.
    pub(super) fn ksort(&mut self) {
        for i in 1..self.items.len() {
            let mut j = i;
            while j > 0 && compare(&self.items[j - 1].0, &self.items[j].0) == Ordering::Greater {
                self.items.swap(j - 1, j);
                j -= 1;
            }
        }
    }
}

/// How PHP 8 orders two keys: numbers by value when both are numeric, else bytes.
fn compare(a: &[u8], b: &[u8]) -> Ordering {
    let number = |k: &[u8]| std::str::from_utf8(k).ok().filter(|s| is_numeric(s)).and_then(|s| s.trim().parse::<f64>().ok());
    match (number(a), number(b)) {
        (Some(x), Some(y)) => x.partial_cmp(&y).unwrap_or(Ordering::Equal),
        _ => a.cmp(b),
    }
}

/// `urldecode` (`plus`) or `rawurldecode`: a bad escape stays as written.
fn decode(s: &str, plus: bool) -> Vec<u8> {
    let s = if plus { s.replace('+', " ") } else { s.to_string() };
    percent_decode(s.as_bytes()).collect()
}

/// PHP's `parse_str`.
pub(super) fn parse_str(query: &str) -> PhpArray {
    let mut out = PhpArray::default();
    for part in query.split('&').filter(|p| !p.is_empty()) {
        let (name, val) = part.split_once('=').unwrap_or((part, ""));
        register(&mut out, &decode(name, true), decode(val, true));
    }
    out
}

/// `php_register_variable_ex`: `.` and space become `_` in the base name, `[..]` makes arrays.
fn register(out: &mut PhpArray, name: &[u8], val: Vec<u8>) {
    let name = name.split(|&c| c == 0).next().unwrap_or_default();
    let name = &name[name.iter().take_while(|&&c| c == b' ').count()..];
    let open = name.iter().position(|&c| c == b'[');
    let mut base: Vec<u8> = name[..open.unwrap_or(name.len())].iter().map(|&c| if c == b' ' || c == b'.' { b'_' } else { c }).collect();
    if base.is_empty() {
        return;
    }
    let mut path: Vec<Option<Vec<u8>>> = Vec::new(); // the keys under `base`, None for `[]`
    let mut rest = open.map(|i| &name[i + 1..]);
    while let Some(after_open) = rest {
        let blank = after_open.first().is_some_and(|c| b" \t\n\r\x0B\x0C".contains(c));
        let index = &after_open[usize::from(blank)..];
        let after = if index.first() == Some(&b']') {
            path.push(None);
            &index[1..]
        } else {
            let Some(end) = index.iter().position(|&c| c == b']') else {
                // not an index: the "[" is an underscore on the first level, dropped below it
                if path.is_empty() {
                    base.push(b'_');
                    base.extend_from_slice(after_open);
                }
                break;
            };
            path.push(Some(after_open[..usize::from(blank) + end].to_vec()));
            &index[end + 1..]
        };
        rest = after.strip_prefix(b"[");
        if path.len() > 64 {
            return; // max_input_nesting_level
        }
    }
    let mut array = out;
    let mut key = Some(base);
    for next in path {
        let k = key.take().unwrap_or_else(|| array.next.unwrap_or(0).to_string().into_bytes());
        let i = array.entry(k, || Val::Array(PhpArray::default()));
        if !matches!(array.items[i].1, Val::Array(_)) {
            array.items[i].1 = Val::Array(PhpArray::default());
        }
        let Val::Array(child) = &mut array.items[i].1 else { unreachable!("just made an array") };
        array = child;
        key = next;
    }
    let k = key.unwrap_or_else(|| array.next.unwrap_or(0).to_string().into_bytes());
    array.set(&k, val);
}

fn build(out: &mut Vec<String>, prefix: String, v: &Val) {
    match v {
        Val::Str(s) => out.push(format!("{prefix}={}", encode(s))),
        Val::Array(a) => a.items.iter().for_each(|(k, v)| build(out, format!("{prefix}%5B{}%5D", encode(k)), v)),
    }
}

/// `getRouteQueryString`: string keys as `key=value`, then (when there is an int key) the bare values of the
/// numeric ones. `signature`, when given, is the last string key, as `route()` receives it.
pub(super) fn route_query(params: &PhpArray, signature: Option<&str>) -> String {
    let (mut keyed, mut numeric, mut ints) = (Vec::new(), Vec::new(), false);
    for (k, v) in &params.items {
        if int_key(k).is_some() {
            ints = true;
        } else {
            build(&mut keyed, encode(k), v);
        }
        // ponytail: PHP raises on a numeric key holding an array; the lane leaves it out of the bare values.
        if let Val::Str(s) = v {
            if std::str::from_utf8(k).is_ok_and(is_numeric) {
                numeric.push(encode(s));
            }
        }
    }
    keyed.extend(signature.map(|s| format!("signature={s}")));
    let mut q = keyed.join("&");
    if ints {
        q = format!("{q}&{}", numeric.join("&"));
    }
    match q.trim_matches('&') {
        "" => String::new(),
        q => format!("?{q}"),
    }
}

/// A route parameter's path: decoded, then rawurlencoded with the characters of `RouteUrlGenerator::$dontEncode`
/// put back (`%`, `?` and `#` stay encoded: they were escaped before).
pub(super) fn encode_path(path: &str) -> String {
    const PATH: &AsciiSet = &RAW.remove(b'/').remove(b'@').remove(b':').remove(b';').remove(b',').remove(b'=').remove(b'+').remove(b'!').remove(b'*').remove(b'|').remove(b'&');
    let decoded = decode(path, false);
    let trimmed = &decoded[decoded.iter().take_while(|&&c| c == b'/').count()..];
    let trimmed = &trimmed[..trimmed.len() - trimmed.iter().rev().take_while(|&&c| c == b'/').count()];
    percent_encode(trimmed, PATH).to_string()
}
