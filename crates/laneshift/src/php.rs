//! Minimal PHP `serialize` / `unserialize` — enough for Laravel sessions, cache values and queued commands.
use crate::Error;
use std::io::Write;

#[derive(Debug, Clone, PartialEq)]
pub enum Value {
    Null,
    Bool(bool),
    Int(i64),
    Float(f64),
    Str(Vec<u8>),
    Array(Vec<(Value, Value)>),
    /// Object props with `\0Class\0` / `\0*\0` visibility prefixes stripped.
    Object { class: String, props: Vec<(String, Value)> },
}

impl Value {
    pub fn str(s: &str) -> Value {
        Value::Str(s.as_bytes().to_vec())
    }
    pub fn as_str(&self) -> Option<&str> {
        match self {
            Value::Str(b) => std::str::from_utf8(b).ok(),
            _ => None,
        }
    }
    pub fn as_i64(&self) -> Option<i64> {
        match self {
            Value::Int(i) => Some(*i),
            Value::Str(_) => self.as_str()?.parse().ok(),
            _ => None,
        }
    }
    /// Look up an array key or object property by name.
    pub fn get(&self, key: &str) -> Option<&Value> {
        match self {
            Value::Array(kv) => kv.iter().find(|(k, _)| key_is(k, key)).map(|(_, v)| v),
            Value::Object { props, .. } => props.iter().find(|(k, _)| k == key).map(|(_, v)| v),
            _ => None,
        }
    }
    /// Lossy JSON view: sequential int-keyed arrays become JSON arrays, everything else objects.
    pub fn to_json(&self) -> serde_json::Value {
        use serde_json::Value as J;
        match self {
            Value::Null => J::Null,
            Value::Bool(b) => J::Bool(*b),
            Value::Int(i) => J::from(*i),
            Value::Float(f) => serde_json::Number::from_f64(*f).map(J::Number).unwrap_or(J::Null),
            Value::Str(b) => J::String(String::from_utf8_lossy(b).into_owned()),
            Value::Array(kv) => {
                if kv.iter().enumerate().all(|(i, (k, _))| matches!(k, Value::Int(n) if *n == i as i64)) {
                    J::Array(kv.iter().map(|(_, v)| v.to_json()).collect())
                } else {
                    J::Object(kv.iter().map(|(k, v)| (key_string(k), v.to_json())).collect())
                }
            }
            Value::Object { props, .. } => J::Object(props.iter().map(|(k, v)| (k.clone(), v.to_json())).collect()),
        }
    }
}

fn key_is(k: &Value, key: &str) -> bool {
    match k {
        Value::Str(b) => b == key.as_bytes(),
        Value::Int(i) => i.to_string() == key,
        _ => false,
    }
}
fn key_string(k: &Value) -> String {
    match k {
        Value::Str(b) => String::from_utf8_lossy(b).into_owned(),
        Value::Int(i) => i.to_string(),
        _ => String::new(),
    }
}

impl From<&serde_json::Value> for Value {
    fn from(j: &serde_json::Value) -> Value {
        use serde_json::Value as J;
        match j {
            J::Null => Value::Null,
            J::Bool(b) => Value::Bool(*b),
            J::Number(n) => n.as_i64().map(Value::Int).unwrap_or_else(|| Value::Float(n.as_f64().unwrap_or(0.0))),
            J::String(s) => Value::str(s),
            J::Array(a) => Value::Array(a.iter().enumerate().map(|(i, v)| (Value::Int(i as i64), v.into())).collect()),
            J::Object(o) => Value::Array(o.iter().map(|(k, v)| (Value::str(k), v.into())).collect()),
        }
    }
}

pub fn serialize(v: &Value) -> Vec<u8> {
    let mut o = Vec::new();
    ser(v, &mut o);
    o
}

// `write!` into the output, not through a `String` per item. Writing to a Vec cannot fail.
fn ser(v: &Value, o: &mut Vec<u8>) {
    match v {
        Value::Null => o.extend_from_slice(b"N;"),
        Value::Bool(b) => _ = write!(o, "b:{};", *b as u8),
        Value::Int(i) => _ = write!(o, "i:{i};"),
        Value::Float(f) if f.is_nan() => o.extend_from_slice(b"d:NAN;"),
        Value::Float(f) if f.is_infinite() => _ = write!(o, "d:{}INF;", if *f < 0.0 { "-" } else { "" }),
        Value::Float(f) => _ = write!(o, "d:{f};"),
        Value::Str(b) => ser_str(b, o),
        Value::Array(kv) => {
            _ = write!(o, "a:{}:{{", kv.len());
            for (k, v) in kv {
                ser(k, o);
                ser(v, o);
            }
            o.push(b'}');
        }
        Value::Object { class, props } => {
            _ = write!(o, "O:{}:\"{}\":{}:{{", class.len(), class, props.len());
            for (k, v) in props {
                ser_str(k.as_bytes(), o);
                ser(v, o);
            }
            o.push(b'}');
        }
    }
}

fn ser_str(b: &[u8], o: &mut Vec<u8>) {
    _ = write!(o, "s:{}:\"", b.len());
    o.extend_from_slice(b);
    o.extend_from_slice(b"\";");
}

pub fn unserialize(data: &[u8]) -> Result<Value, Error> {
    let mut p = P { d: data, i: 0 };
    p.value()
}

/// The top-level entries of a serialized array: each key with the bytes of its value, so a rewrite can copy the
/// values it does not change exactly as PHP wrote them.
pub(crate) fn entries(data: &[u8]) -> Result<Vec<(Value, &[u8])>, Error> {
    let mut p = P { d: data, i: 0 };
    p.expect(b'a')?;
    p.expect(b':')?;
    let n: usize = p.until(b':')?.parse().or_else(|_| p.err("bad count"))?;
    p.expect(b'{')?;
    let mut out = Vec::with_capacity(n.min(1024));
    for _ in 0..n {
        let key = p.value()?;
        let start = p.i;
        p.value()?;
        out.push((key, &data[start..p.i]));
    }
    p.expect(b'}')?;
    Ok(out)
}

struct P<'a> {
    d: &'a [u8],
    i: usize,
}

impl P<'_> {
    fn err<T>(&self, m: &str) -> Result<T, Error> {
        Err(Error::Php(format!("{m} at byte {}", self.i)))
    }
    fn expect(&mut self, c: u8) -> Result<(), Error> {
        if self.d.get(self.i) == Some(&c) {
            self.i += 1;
            Ok(())
        } else {
            self.err(&format!("expected '{}'", c as char))
        }
    }
    /// Read bytes up to (and consume) `end`.
    fn until(&mut self, end: u8) -> Result<&str, Error> {
        let s = self.i;
        while self.d.get(self.i).is_some_and(|&c| c != end) {
            self.i += 1;
        }
        let r = std::str::from_utf8(&self.d[s..self.i]).or_else(|_| self.err("bad utf8"))?;
        self.expect(end)?;
        Ok(r)
    }
    fn len_str(&mut self) -> Result<Vec<u8>, Error> {
        let n: usize = self.until(b':')?.parse().or_else(|_| self.err("bad length"))?;
        self.expect(b'"')?;
        let end = self.i + n;
        if end > self.d.len() {
            return self.err("string past end");
        }
        let s = self.d[self.i..end].to_vec();
        self.i = end;
        self.expect(b'"')?;
        Ok(s)
    }
    fn value(&mut self) -> Result<Value, Error> {
        let t = *self.d.get(self.i).ok_or_else(|| Error::Php("unexpected end".into()))?;
        self.i += 1;
        if t == b'N' {
            self.expect(b';')?;
            return Ok(Value::Null);
        }
        self.expect(b':')?;
        match t {
            b'b' => Ok(Value::Bool(self.until(b';')? == "1")),
            b'i' => Ok(Value::Int(self.until(b';')?.parse().or_else(|_| self.err("bad int"))?)),
            b'd' => Ok(Value::Float(match self.until(b';')? {
                "NAN" => f64::NAN,
                "INF" => f64::INFINITY,
                "-INF" => f64::NEG_INFINITY,
                s => s.parse().or_else(|_| self.err("bad float"))?,
            })),
            b's' => {
                let s = self.len_str()?;
                self.expect(b';')?;
                Ok(Value::Str(s))
            }
            b'a' => {
                let n: usize = self.until(b':')?.parse().or_else(|_| self.err("bad count"))?;
                self.expect(b'{')?;
                let mut kv = Vec::with_capacity(n.min(1024));
                for _ in 0..n {
                    let k = self.value()?;
                    kv.push((k, self.value()?));
                }
                self.expect(b'}')?;
                Ok(Value::Array(kv))
            }
            b'O' => {
                let class = String::from_utf8_lossy(&self.len_str()?).into_owned();
                self.expect(b':')?;
                let n: usize = self.until(b':')?.parse().or_else(|_| self.err("bad count"))?;
                self.expect(b'{')?;
                let mut props = Vec::with_capacity(n.min(1024));
                for _ in 0..n {
                    let k = self.value()?;
                    let name = key_string(&k);
                    let name = name.rsplit('\0').next().unwrap_or("").to_string();
                    props.push((name, self.value()?));
                }
                self.expect(b'}')?;
                Ok(Value::Object { class, props })
            }
            _ => self.err("unsupported type"),
        }
    }
}

// ---- PHP semantics the lanes must share with Laravel ----

/// PHP's `trim()`: ASCII blanks and NUL only, so a no-break space is content.
pub(crate) fn trim(s: &str) -> &str {
    s.trim_matches([' ', '\t', '\n', '\r', '\0', '\x0B'])
}

/// PHP's `is_numeric && is_finite` on a string.
pub(crate) fn is_numeric(s: &str) -> bool {
    static NUMERIC: std::sync::LazyLock<regex::Regex> = std::sync::LazyLock::new(|| {
        regex::Regex::new(r"^[ \t\n\r\x0B\x0C]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\x0B\x0C]*$").unwrap()
    });
    NUMERIC.is_match(s) && s.trim().parse::<f64>().is_ok_and(f64::is_finite)
}

/// PHP's `(string)` of a float (precision 14).
pub(crate) fn float_string(f: f64) -> String {
    if f.is_nan() {
        return "NAN".into();
    }
    if f.is_infinite() {
        return if f < 0.0 { "-INF" } else { "INF" }.into();
    }
    if f == 0.0 {
        return if f.is_sign_negative() { "-0" } else { "0" }.into();
    }
    let sci = format!("{f:.13e}");
    let (mant, exp) = sci.split_once('e').unwrap_or((&sci, "0"));
    let exp: i32 = exp.parse().unwrap_or(0);
    let zeros = |s: String| if s.contains('.') { s.trim_end_matches('0').trim_end_matches('.').to_string() } else { s };
    if !(-4..14).contains(&exp) {
        let mut m = zeros(mant.to_string());
        if !m.contains('.') {
            m.push_str(".0");
        }
        return format!("{m}E{exp:+}");
    }
    zeros(format!("{f:.*}", (13 - exp).max(0) as usize))
}

fn b64_char(c: u8) -> bool {
    c.is_ascii_alphanumeric() || c == b'+' || c == b'/'
}

fn b64_body(body: &[u8]) -> Option<Vec<u8>> {
    use base64::{alphabet, engine, Engine};
    const LAX: engine::GeneralPurpose = engine::GeneralPurpose::new(
        &alphabet::STANDARD,
        engine::GeneralPurposeConfig::new().with_decode_padding_mode(engine::DecodePaddingMode::Indifferent).with_decode_allow_trailing_bits(true),
    );
    LAX.decode(body).ok()
}

/// PHP `json_encode` default flags: `/` -> `\/`, non-ASCII -> `\uXXXX`.
pub(crate) fn json_encode(v: &serde_json::Value) -> String {
    let s = serde_json::to_string(v).expect("json value");
    let mut out = String::with_capacity(s.len());
    for c in s.chars() {
        match c {
            '/' => out.push_str("\\/"),
            c if c.is_ascii() => out.push(c),
            c => {
                let mut b = [0u16; 2];
                for u in c.encode_utf16(&mut b) {
                    out.push_str(&format!("\\u{:04x}", u));
                }
            }
        }
    }
    out
}

/// `base64_decode($s)`: anything outside the alphabet (padding too) is skipped.
pub(crate) fn base64(s: &str) -> Vec<u8> {
    let mut b: Vec<u8> = s.bytes().filter(|c| b64_char(*c)).collect();
    if b.len() % 4 == 1 {
        b.pop();
    }
    b64_body(&b).unwrap_or_default()
}

/// `base64_decode($s, true)`: blanks are skipped, padding is optional but must be right when present.
pub(crate) fn base64_strict(s: &str) -> Option<Vec<u8>> {
    let b: Vec<u8> = s.bytes().filter(|c| !matches!(c, b' ' | b'\t' | b'\r' | b'\n')).collect();
    let n = b.iter().rposition(|c| *c != b'=').map_or(0, |i| i + 1);
    let (body, pad) = (&b[..n], b.len() - n);
    if body.len() % 4 == 1 || pad > 2 || (pad > 0 && (body.len() + pad) % 4 != 0) || !body.iter().all(|c| b64_char(*c)) {
        return None;
    }
    b64_body(body)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn serialize_bytes() {
        let v = Value::Array(vec![
            (Value::Int(-5), Value::Null),
            (Value::str("a\0"), Value::Bool(true)),
            (Value::Int(1), Value::Float(1.5)),
            (Value::Int(2), Value::Float(f64::NEG_INFINITY)),
            (Value::Int(3), Value::Float(f64::NAN)),
            (Value::Int(4), Value::Object { class: "Foo".into(), props: vec![("p".into(), Value::Int(i64::MIN))] }),
        ]);
        let want = "a:6:{i:-5;N;s:2:\"a\0\";b:1;i:1;d:1.5;i:2;d:-INF;i:3;d:NAN;i:4;O:3:\"Foo\":1:{s:1:\"p\";i:-9223372036854775808;}}";
        assert_eq!(serialize(&v), want.as_bytes());
    }
}
