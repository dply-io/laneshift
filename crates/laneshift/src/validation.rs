//! Laravel validation: `Validator::make(input, rules).validate()` with Laravel's English messages and its 422 body.
//! Rule semantics follow `Illuminate\Validation\Validator` (implicit rules, `nullable`, `sometimes`, size by type,
//! wildcards). Known ceilings: `date` understands ISO-like formats, not all of `strtotime`; `regex` uses the Rust
//! `regex` crate (no look-around/backreferences); `email` is a pragmatic RFC 5322 subset; `unique`/`exists` bind
//! numbers as numbers and everything else as text. An unknown rule panics in `make` (Go panics too; Laravel throws).
use crate::Laneshift;
use regex::{Regex, RegexBuilder};
use serde_json::{json, Map, Value};
use sqlx::AnyPool;
use std::sync::LazyLock;

const SCHEMES: &str = "aaa|aaas|about|acap|acct|acd|acr|adiumxtra|adt|afp|afs|aim|amss|android|appdata|apt|ark|attachment|aw|barion|beshare|bitcoin|bitcoincash|blob|bolo|browserext|calculator|callto|cap|cast|casts|chrome|chrome-extension|cid|coap|coap+tcp|coap+ws|coaps|coaps+tcp|coaps+ws|com-eventbrite-attendee|content|conti|crid|cvs|dab|data|dav|diaspora|dict|did|dis|dlna-playcontainer|dlna-playsingle|dns|dntp|dpp|drm|drop|dtn|dvb|ed2k|elsi|example|facetime|fax|feed|feedready|file|filesystem|finger|first-run-pen-experience|fish|fm|ftp|fuchsia-pkg|geo|gg|git|gizmoproject|go|gopher|graph|gtalk|h323|ham|hcap|hcp|http|https|hxxp|hxxps|hydrazone|iax|icap|icon|im|imap|info|iotdisco|ipn|ipp|ipps|irc|irc6|ircs|iris|iris.beep|iris.lwz|iris.xpc|iris.xpcs|isostore|itms|jabber|jar|jms|keyparc|lastfm|ldap|ldaps|leaptofrogans|lorawan|lvlt|magnet|mailserver|mailto|maps|market|message|mid|mms|modem|mongodb|moz|ms-access|ms-browser-extension|ms-calculator|ms-drive-to|ms-enrollment|ms-excel|ms-eyecontrolspeech|ms-gamebarservices|ms-gamingoverlay|ms-getoffice|ms-help|ms-infopath|ms-inputapp|ms-lockscreencomponent-config|ms-media-stream-id|ms-mixedrealitycapture|ms-mobileplans|ms-officeapp|ms-people|ms-project|ms-powerpoint|ms-publisher|ms-restoretabcompanion|ms-screenclip|ms-screensketch|ms-search|ms-search-repair|ms-secondary-screen-controller|ms-secondary-screen-setup|ms-settings|ms-settings-airplanemode|ms-settings-bluetooth|ms-settings-camera|ms-settings-cellular|ms-settings-cloudstorage|ms-settings-connectabledevices|ms-settings-displays-topology|ms-settings-emailandaccounts|ms-settings-language|ms-settings-location|ms-settings-lock|ms-settings-nfctransactions|ms-settings-notifications|ms-settings-power|ms-settings-privacy|ms-settings-proximity|ms-settings-screenrotation|ms-settings-wifi|ms-settings-workplace|ms-spd|ms-sttoverlay|ms-transit-to|ms-useractivityset|ms-virtualtouchpad|ms-visio|ms-walk-to|ms-whiteboard|ms-whiteboard-cmd|ms-word|msnim|msrp|msrps|mss|mtqp|mumble|mupdate|mvn|news|nfs|ni|nih|nntp|notes|ocf|oid|onenote|onenote-cmd|opaquelocktoken|openpgp4fpr|pack|palm|paparazzi|payto|pkcs11|platform|pop|pres|prospero|proxy|pwid|psyc|pttp|qb|query|redis|rediss|reload|res|resource|rmi|rsync|rtmfp|rtmp|rtsp|rtsps|rtspu|s3|secondlife|service|session|sftp|sgn|shttp|sieve|simpleledger|sip|sips|skype|smb|sms|smtp|snews|snmp|soap.beep|soap.beeps|soldat|spiffe|spotify|ssh|steam|stun|stuns|submit|svn|tag|teamspeak|tel|teliaeid|telnet|tftp|tg|things|thismessage|tip|tn3270|tool|ts3server|turn|turns|tv|udp|unreal|urn|ut2004|v-event|vemmi|ventrilo|videotex|vnc|view-source|wais|webcal|wpid|ws|wss|wtai|wyciwyg|xcon|xcon-userid|xfire|xmlrpc.beep|xmlrpc.beeps|xmpp|xri|ymsgr|z39.50|z39.50r|z39.50s";

#[derive(Debug, Clone, PartialEq)]
pub struct ValidationErrors {
    /// Field -> messages, in the order Laravel reports them.
    pub errors: Vec<(String, Vec<String>)>,
}

impl ValidationErrors {
    pub const STATUS: u16 = 422;
    /// `ValidationException::summarize`: first message + "(and N more error(s))".
    pub fn message(&self) -> String {
        let all: Vec<&String> = self.errors.iter().flat_map(|(_, m)| m).collect();
        match all.as_slice() {
            [] => "The given data was invalid.".into(),
            [one] => (*one).clone(),
            [first, rest @ ..] => format!("{first} (and {} more {})", rest.len(), if rest.len() == 1 { "error" } else { "errors" }),
        }
    }
    /// The HTTP 422 body Laravel sends for JSON requests.
    pub fn to_json(&self) -> Value {
        let errors: Map<String, Value> = self.errors.iter().map(|(k, v)| (k.clone(), json!(v))).collect();
        json!({"message": self.message(), "errors": errors})
    }
}
impl std::fmt::Display for ValidationErrors {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.message())
    }
}
impl std::error::Error for ValidationErrors {}

/// The validated data: only keys that have rules, like `$validator->validated()`.
#[derive(Debug, Clone, PartialEq)]
pub struct Validated(pub Value);

#[derive(Clone)]
struct Rule {
    name: String,
    args: Vec<String>,
}

pub struct Validator {
    input: Value,
    rules: Vec<(String, Vec<Rule>)>,
    db: Option<(AnyPool, bool)>,
}

fn parse_rules(s: &str) -> Vec<Rule> {
    s.split('|')
        .filter(|r| !r.is_empty())
        .map(|r| {
            let (name, args) = r.split_once(':').unwrap_or((r, ""));
            let name = name.trim().to_ascii_lowercase();
            let args = if args.is_empty() { vec![] } else if name == "regex" || name == "not_regex" { vec![args.to_string()] } else { args.split(',').map(String::from).collect() };
            Rule { name, args }
        })
        .collect()
}

fn get<'a>(v: &'a Value, path: &str) -> Option<&'a Value> {
    path.split('.').try_fold(v, |cur, seg| match cur {
        Value::Object(o) => o.get(seg),
        Value::Array(a) => seg.parse::<usize>().ok().and_then(|i| a.get(i)),
        _ => None,
    })
}

/// Concrete paths a (possibly wildcard) rule key applies to.
fn expand(input: &Value, pattern: &str) -> Vec<String> {
    let mut out = vec![(String::new(), Some(input))];
    for seg in pattern.split('.') {
        let mut next = vec![];
        for (path, cur) in out {
            let join = |k: &str| if path.is_empty() { k.to_string() } else { format!("{path}.{k}") };
            if seg == "*" {
                match cur {
                    Some(Value::Array(a)) => next.extend(a.iter().enumerate().map(|(i, v)| (join(&i.to_string()), Some(v)))),
                    Some(Value::Object(o)) => next.extend(o.iter().map(|(k, v)| (join(k), Some(v)))),
                    _ => {}
                }
            } else {
                let child = cur.and_then(|c| get(c, seg));
                next.push((join(seg), child));
            }
        }
        out = next;
    }
    out.into_iter().map(|(p, _)| p).collect()
}

/// `str_replace('_', ' ', Str::snake($attribute))`.
fn display(attr: &str) -> String {
    let mut up = String::new();
    let mut start = true;
    for c in attr.chars() {
        up.extend(if start { c.to_uppercase().collect::<Vec<_>>() } else { vec![c] });
        start = c.is_whitespace();
    }
    let chars: Vec<char> = up.chars().filter(|c| !c.is_whitespace()).collect();
    let mut s = String::new();
    for (i, c) in chars.iter().enumerate() {
        s.push(*c);
        if chars.get(i + 1).is_some_and(|n| n.is_ascii_uppercase()) {
            s.push('_');
        }
    }
    s.to_lowercase().replace('_', " ")
}

fn sval(v: &Value) -> String {
    match v {
        Value::Null => String::new(),
        Value::Bool(b) => if *b { "1".into() } else { String::new() },
        Value::String(s) => s.clone(),
        // json_decode reads an integer past PHP_INT_MAX as a float
        Value::Number(n) if n.is_i64() => n.to_string(),
        Value::Number(n) => crate::php::float_string(n.as_f64().unwrap_or(0.0)),
        other => other.to_string(),
    }
}

/// What Laravel's `DatabasePresenceVerifier::prepareValue` and PDO bind: always a string.
fn bind_str(v: &Value) -> String {
    match v {
        Value::Bool(b) => (*b as i64).to_string(),
        other => sval(other),
    }
}

static NUMERIC: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"^[ \t\n\r\x0B\x0C]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\x0B\x0C]*$").unwrap());
fn is_numeric(v: &Value) -> bool {
    match v {
        Value::Number(_) => true,
        Value::String(s) => NUMERIC.is_match(s),
        _ => false,
    }
}
fn num(v: &Value) -> Option<f64> {
    match v {
        Value::Number(n) => n.as_f64(),
        Value::String(s) if NUMERIC.is_match(s) => s.trim().parse().ok(),
        _ => None,
    }
}

/// PHP loose `==` between two strings: numeric strings compare as numbers.
/// PHP's `===`: two arrays are identical with the same keys in the same order (`Map`'s `==` ignores the order),
/// and `{"0":1}` is the same array as `[1]`.
fn identical(a: &Value, b: &Value) -> bool {
    fn pairs(v: &Value) -> Option<Vec<(String, &Value)>> {
        match v {
            Value::Array(a) => Some(a.iter().enumerate().map(|(i, v)| (i.to_string(), v)).collect()),
            Value::Object(o) => Some(o.iter().map(|(k, v)| (k.clone(), v)).collect()),
            _ => None,
        }
    }
    match (pairs(a), pairs(b)) {
        (Some(a), Some(b)) => a.len() == b.len() && a.iter().zip(&b).all(|((ka, a), (kb, b))| ka == kb && identical(a, b)),
        _ => a == b,
    }
}

#[cfg(test)]
mod identical_tests {
    // the same table as the Go test
    #[test]
    fn identical_is_phps() {
        for (a, b, same) in [
            (r#"{"a":1,"b":2}"#, r#"{"a":1,"b":2}"#, true),
            (r#"{"a":1,"b":2}"#, r#"{"b":2,"a":1}"#, false),
            (r#"[{"a":1,"b":2}]"#, r#"[{"b":2,"a":1}]"#, false),
            (r#"{"0":"a"}"#, r#"["a"]"#, true),
            (r#"{"1":"b","0":"a"}"#, r#"["a","b"]"#, false),
            ("[1]", "[1.0]", false),
            (r#"{"a":2,"a":1}"#, r#"{"a":1}"#, true),
            ("{}", "[]", true),
        ] {
            let parse = |s| serde_json::from_str(s).unwrap();
            assert_eq!(super::identical(&parse(a), &parse(b)), same, "{a} {b}");
        }
    }
}

fn loose_eq(a: &str, b: &str) -> bool {
    match (NUMERIC.is_match(a).then(|| a.trim().parse::<f64>().ok()).flatten(), NUMERIC.is_match(b).then(|| b.trim().parse::<f64>().ok()).flatten()) {
        (Some(x), Some(y)) => x == y,
        _ => a == b,
    }
}

fn re(p: &str) -> Regex {
    Regex::new(p).unwrap()
}
static ALPHA: LazyLock<Regex> = LazyLock::new(|| re(r"^[\pL\pM]+$"));
static ALNUM: LazyLock<Regex> = LazyLock::new(|| re(r"^[\pL\pM\pN]+$"));
static DASH: LazyLock<Regex> = LazyLock::new(|| re(r"^[\pL\pM\pN_-]+$"));
static UUID: LazyLock<Regex> = LazyLock::new(|| re(r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$"));
static URL: LazyLock<Regex> = LazyLock::new(|| {
    let p = format!(
        r"^(?:{SCHEMES})://(?:(?:(?:[_.\pL\pN-]|%[0-9A-Fa-f]{{2}})+:)?(?:[_.\pL\pN-]|%[0-9A-Fa-f]{{2}})+@)?(?:(?:(?:(?:[\pL\pN\pS\pM\-_]+\.)+(?:xn--[a-z0-9-]+|[\pL\pN\pM]+))|[a-z0-9\-_]+)\.?|\d{{1,3}}\.\d{{1,3}}\.\d{{1,3}}\.\d{{1,3}}|\[[0-9a-f:.]+\])(?::[0-9]+)?(?:/(?:[\pL\pN\-._~!$&'()*+,;=:@]|%[0-9A-Fa-f]{{2}})*)*(?:\?(?:[\pL\pN\-._~!$&'\[\]()*+,;=:@/?]|%[0-9A-Fa-f]{{2}})*)?(?:\#(?:[\pL\pN\-._~!$&'()*+,;=:@/?]|%[0-9A-Fa-f]{{2}})*)?\n?$"
    );
    RegexBuilder::new(&p).case_insensitive(true).build().unwrap()
});

/// `Str::isUuid`: with a version, ramsey's parser drops `urn:`, braces and dashes first.
fn valid_uuid(s: &str, version: Option<&str>) -> bool {
    let Some(version) = version else { return UUID.is_match(s) };
    let h = ["urn:", "uuid:", "URN:", "UUID:", "{", "}", "-"].iter().fold(s.to_string(), |s, x| s.replace(x, "")).to_ascii_lowercase();
    if h.len() != 32 || !h.bytes().all(|c| c.is_ascii_hexdigit()) {
        return false;
    }
    match version {
        "nil" | "0" => h.bytes().all(|c| c == b'0'),
        "max" => h.bytes().all(|c| c == b'f'),
        v => v.parse::<u8>().is_ok_and(|v| v <= 9 && h.as_bytes()[12] == b'0' + v && b"89ab".contains(&h.as_bytes()[16])),
    }
}

fn valid_email(s: &str) -> bool {
    if s.len() > 254 || s.contains(['\r', '\n']) {
        return false;
    }
    let Some((mut local, domain)) = s.rsplit_once('@') else { return false };
    while local.starts_with('(') {
        // RFC comments before the local part
        let Some(end) = local.find(')') else { return false };
        local = &local[end + 1..];
    }
    let atext = |c: char| c.is_ascii_alphanumeric() || "!#$%&'*+/=?^_`{|}~-".contains(c);
    let quoted = local.len() > 2 && local.starts_with('"') && local.ends_with('"') && !local[1..local.len() - 1].contains(['"', '\\']);
    let local_ok = !local.is_empty()
        && local.len() <= 64
        && (quoted || local.split('.').all(|p| !p.is_empty() && p.chars().all(|c| atext(c) || (!c.is_ascii() && c.is_alphanumeric()))));
    let domain_ok = if let Some(lit) = domain.strip_prefix('[').and_then(|d| d.strip_suffix(']')) {
        // egulias accepts any dotted-quad-looking literal (it only warns); IPv6 must parse
        (!lit.is_empty() && lit.chars().all(|c| c.is_ascii_digit() || c == '.')) || lit.strip_prefix("IPv6:").is_some_and(|v| v.parse::<std::net::Ipv6Addr>().is_ok())
    } else {
        !domain.is_empty()
            && domain.len() <= 253
            && domain.split('.').all(|l| !l.is_empty() && l.len() <= 63 && !l.starts_with('-') && !l.ends_with('-') && l.chars().all(|c| c.is_alphanumeric() || c == '-'))
    };
    local_ok && domain_ok
}

/// `strtotime` + `checkdate` for the shapes forms actually send.
fn valid_date(s: &str) -> bool {
    use chrono::{NaiveDate, NaiveDateTime};
    static PARTIAL: LazyLock<Regex> = LazyLock::new(|| re(r"^(@-?[0-9]+|[0-9]{4}-(0?[1-9]|1[0-2])|[0-9]{4}-?W(0[1-9]|[1-4][0-9]|5[0-3])(-?[1-7])?|[0-9]{4}-(00[1-9]|0[1-9][0-9]|[12][0-9][0-9]|3[0-5][0-9]|36[0-6]))$"));
    static ZONE: LazyLock<Regex> = LazyLock::new(|| re(r"\s+[A-Z][A-Za-z_]+/[A-Z][A-Za-z_]+$"));
    let s = s.trim();
    if PARTIAL.is_match(s) {
        return true;
    }
    // PHP rolls 24:00 over to the next day; the date itself is what has to exist
    let s = ZONE.replace(s, "").replace(" 24:00", " 00:00").replace("T24:00", "T00:00");
    let s = s.as_str();
    if chrono::DateTime::parse_from_rfc3339(s).is_ok() || chrono::DateTime::parse_from_rfc2822(s).is_ok() {
        return true;
    }
    let date_only = ["%Y-%m-%d", "%Y/%m/%d", "%m/%d/%Y", "%d-%m-%Y", "%d.%m.%Y", "%Y%m%d", "%B %d, %Y", "%b %d, %Y", "%d %B %Y", "%d %b %Y", "%B %d %Y"];
    let date_time = ["%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M", "%Y-%m-%dT%H:%M:%S", "%Y-%m-%dT%H:%M", "%Y-%m-%d %H:%M:%S%.f", "%Y-%m-%dT%H:%M:%S%.f", "%Y/%m/%d %H:%M:%S", "%m/%d/%Y %H:%M:%S"];
    date_only.iter().any(|f| NaiveDate::parse_from_str(s, f).is_ok()) || date_time.iter().any(|f| NaiveDateTime::parse_from_str(s, f).is_ok())
}

/// `regex:/pattern/flags` -> compiled regex (`None` when the Rust engine cannot express it).
fn php_regex(spec: &str) -> Option<Regex> {
    let delim = spec.chars().next()?;
    let end = spec.rfind(delim).filter(|e| *e > 0)?;
    let (pat, flags) = (&spec[1..end], &spec[end + 1..]);
    // Without `u` PCRE's \d \w \s are ASCII; without `m`/`D` its `$` also matches before a final newline.
    let (unicode, dollar) = (flags.contains('u'), !flags.contains(['m', 'D']));
    let mut out = String::new();
    let (mut chars, mut class) = (pat.chars(), false);
    while let Some(c) = chars.next() {
        match c {
            '\\' => {
                let n = chars.next()?;
                match n {
                    'd' if !unicode => out.push_str("[0-9]"),
                    'D' if !unicode => out.push_str("[^0-9]"),
                    'w' if !unicode => out.push_str("[0-9A-Za-z_]"),
                    'W' if !unicode => out.push_str("[^0-9A-Za-z_]"),
                    's' if !unicode => out.push_str(r"[\t\n\x0B\x0C\r ]"),
                    'S' if !unicode => out.push_str(r"[^\t\n\x0B\x0C\r ]"),
                    n => out.extend(['\\', n]),
                }
                continue;
            }
            '[' => class = true,
            ']' => class = false,
            '$' if dollar && !class => {
                out.push_str(r"(?:\n?\z)");
                continue;
            }
            _ => {}
        }
        out.push(c);
    }
    let mut b = RegexBuilder::new(&out);
    for f in flags.chars() {
        match f {
            'i' => b.case_insensitive(true),
            'm' => b.multi_line(true),
            's' => b.dot_matches_new_line(true),
            'x' => b.ignore_whitespace(true),
            _ => &mut b,
        };
    }
    b.build().ok()
}

const KNOWN: &[&str] = &[
    "required", "nullable", "sometimes", "bail", "present", "filled", "string", "integer", "numeric", "boolean", "array", "email", "url", "uuid", "alpha", "alpha_num", "alpha_dash", "date",
    "min", "max", "size", "between", "in", "not_in", "regex", "not_regex", "confirmed", "same", "different", "accepted", "declined", "digits", "digits_between", "exists", "unique",
];

fn ident_ok(s: &str) -> bool {
    !s.is_empty() && s.chars().all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '.')
}

impl Validator {
    /// `rules`: field (dot / `*` paths allowed) -> `"rule|rule:arg,arg"`, in the order errors should be reported.
    /// Panics on a rule this lane does not know (Go does the same); use [`Validator::try_make`] to get an error instead.
    pub fn make<K: Into<String>, V: AsRef<str>>(input: Value, rules: impl IntoIterator<Item = (K, V)>) -> Self {
        Self::try_make(input, rules).unwrap_or_else(|e| panic!("laneshift: {e}"))
    }

    /// Like [`Validator::make`], but an unknown rule is an `Err("validation rule \"x\" is not supported")`.
    pub fn try_make<K: Into<String>, V: AsRef<str>>(input: Value, rules: impl IntoIterator<Item = (K, V)>) -> Result<Self, String> {
        let rules: Vec<(String, Vec<Rule>)> = rules.into_iter().map(|(k, v)| (k.into(), parse_rules(v.as_ref()))).collect();
        if let Some(r) = rules.iter().flat_map(|(_, rs)| rs).find(|r| !KNOWN.contains(&r.name.as_str())) {
            return Err(format!("validation rule {:?} is not supported", r.name));
        }
        Ok(Self { input, rules, db: None })
    }

    /// Connection used by `exists` / `unique` (the lane's `DATABASE_URL`).
    pub fn with_db(mut self, ls: &Laneshift) -> Self {
        self.db = ls.db().map(|p| (p.clone(), ls.is_postgres()));
        self
    }

    /// Laravel's rule order: explicit keys as given, then wildcard-expanded ones.
    /// (concrete attribute, the rule key it came from, its rules).
    fn attributes(&self) -> Vec<(String, &str, &Vec<Rule>)> {
        let explicit = self.rules.iter().filter(|(k, _)| !k.contains('*')).map(|(k, r)| (k.clone(), k.as_str(), r));
        let wild = self.rules.iter().filter(|(k, _)| k.contains('*')).flat_map(|(k, r)| expand(&self.input, k).into_iter().map(move |p| (p, k.as_str(), r)));
        explicit.chain(wild).collect()
    }

    pub async fn validate(self) -> Result<Validated, ValidationErrors> {
        let attrs = self.attributes();
        let mut errors: Vec<(String, Vec<String>)> = vec![];
        for (attr, key, rules) in &attrs {
            let msgs = self.check_attribute(attr, key, rules).await;
            if !msgs.is_empty() {
                match errors.iter_mut().find(|(k, _)| k == attr) {
                    Some((_, m)) => m.extend(msgs),
                    None => errors.push((attr.clone(), msgs)),
                }
            }
        }
        if !errors.is_empty() {
            return Err(ValidationErrors { errors });
        }
        // validated(): copy rule keys out of the input; an `array` rule with child rules is skipped
        // (excludeUnvalidatedArrayKeys), so unvalidated siblings do not leak.
        let keys: Vec<&String> = attrs.iter().map(|(k, _, _)| k).collect();
        let mut out = Value::Object(Map::new());
        for (attr, _, rules) in &attrs {
            let v = get(&self.input, attr);
            let skip = rules.iter().any(|r| r.name == "array") && v.is_some_and(|v| !v.is_null()) && keys.iter().any(|k| k.starts_with(&format!("{attr}.")));
            if let (Some(v), false) = (v, skip) {
                set_path(&mut out, attr, v.clone());
            }
        }
        Ok(Validated(listify(out)))
    }

    async fn check_attribute(&self, attr: &str, key: &str, rules: &[Rule]) -> Vec<String> {
        let value = get(&self.input, attr);
        let has = |names: &[&str]| rules.iter().any(|r| names.contains(&r.name.as_str()));
        if has(&["sometimes"]) && value.is_none() {
            return vec![];
        }
        let nullable = has(&["nullable"]);
        let numeric = has(&["numeric", "integer", "decimal"]);
        let ty = if numeric { "numeric" } else if has(&["array"]) { "array" } else { "string" };
        let mut out = vec![];
        for r in rules {
            // Laravel stops at the first failure after `bail`, and after a failed implicit rule (required, accepted)
            if matches!(r.name.as_str(), "nullable" | "sometimes" | "bail") {
                continue;
            }
            let implicit = matches!(r.name.as_str(), "required" | "accepted" | "declined" | "filled" | "present");
            if !implicit {
                let blank = matches!(value, Some(Value::String(s)) if crate::php::trim(s).is_empty());
                if value.is_none() || blank || (nullable && value == Some(&Value::Null)) {
                    continue;
                }
            }
            let v = value.unwrap_or(&Value::Null);
            if !self.passes(attr, key, r, v, value.is_some(), numeric).await {
                out.push(self.message(attr, key != attr, r, ty));
                if implicit || has(&["bail"]) {
                    break;
                }
            }
        }
        out
    }

    fn size(v: &Value, numeric: bool) -> Option<f64> {
        match v {
            _ if numeric && is_numeric(v) => num(v),
            Value::Array(a) => Some(a.len() as f64),
            Value::Object(o) => Some(o.len() as f64),
            other => Some(sval(other).chars().count() as f64),
        }
    }

    async fn passes(&self, attr: &str, key: &str, r: &Rule, v: &Value, present: bool, numeric: bool) -> bool {
        let arg = |i: usize| r.args.get(i).map(String::as_str).unwrap_or("");
        let other = |i: usize| get(&self.input, arg(i));
        let text = || match v { Value::String(_) | Value::Number(_) => Some(sval(v)), _ => None };
        let param_num = |i: usize| arg(i).trim().parse::<f64>().ok();
        match r.name.as_str() {
            "required" => present && required(v),
            "present" => present,
            "filled" => !present || required(v),
            "string" => v.is_string(),
            "array" => v.is_array() || v.is_object(),
            "boolean" => matches!(v, Value::Bool(_)) || matches!(v, Value::Number(n) if n.as_i64().is_some_and(|i| i == 0 || i == 1)) || matches!(v, Value::String(s) if s == "0" || s == "1"),
            "integer" => match v {
                Value::Bool(b) => *b,
                // filter_var casts to string first
                Value::Number(_) | Value::String(_) => {
                    let s = sval(v);
                    let t = s.trim_matches([' ', '\t', '\n', '\r', '\x0B']);
                    let d = t.strip_prefix(['+', '-']).unwrap_or(t);
                    t.parse::<i64>().is_ok() && (d == "0" || !d.starts_with('0'))
                }
                _ => false,
            },
            "numeric" => is_numeric(v),
            "email" => v.as_str().is_some_and(valid_email),
            "url" => v.as_str().is_some_and(|s| URL.is_match(s)),
            "uuid" => v.as_str().is_some_and(|s| valid_uuid(s, (r.args.len() == 1).then(|| arg(0)))),
            "alpha" => v.as_str().is_some_and(|s| if arg(0) == "ascii" { !s.is_empty() && s.chars().all(|c| c.is_ascii_alphabetic()) } else { ALPHA.is_match(s) }),
            "alpha_num" => text().is_some_and(|s| ALNUM.is_match(&s)),
            "alpha_dash" => text().is_some_and(|s| DASH.is_match(&s)),
            "date" => text().is_some_and(|s| valid_date(&s)),
            "min" => Self::size(v, numeric).zip(param_num(0)).is_some_and(|(s, p)| s >= p),
            "max" => Self::size(v, numeric).zip(param_num(0)).is_some_and(|(s, p)| s <= p),
            "size" => Self::size(v, numeric).zip(param_num(0)).is_some_and(|(s, p)| s == p),
            "between" => Self::size(v, numeric).zip(param_num(0)).zip(param_num(1)).is_some_and(|((s, a), b)| s >= a && s <= b),
            // `in` compares strings and takes a list only next to an `array` rule; `not_in` checks every element and
            // also matches numerically equal values (`01` is `1`).
            "in" => {
                let listed = |x: &Value| !x.is_array() && !x.is_object() && r.args.contains(&sval(x));
                let array_rule = || self.rules.iter().any(|(k, rs)| k == key && rs.iter().any(|r| r.name == "array"));
                match v {
                    Value::Array(a) => array_rule() && a.iter().all(listed),
                    Value::Object(o) => array_rule() && o.values().all(listed),
                    x => listed(x),
                }
            }
            "not_in" => {
                let listed = |x: &Value| !x.is_array() && !x.is_object() && r.args.iter().any(|p| loose_eq(&sval(x), p));
                match v {
                    Value::Array(a) => !a.iter().any(listed),
                    Value::Object(o) => !o.values().any(listed),
                    x => !listed(x),
                }
            }
            "regex" | "not_regex" => text().is_some_and(|s| php_regex(arg(0)).is_some_and(|rx| rx.is_match(&s) == (r.name == "regex"))),
            "confirmed" => {
                let name = if r.args.is_empty() { format!("{attr}_confirmation") } else { arg(0).to_string() };
                get(&self.input, &name).is_some_and(|o| identical(v, o))
            }
            "same" => identical(other(0).unwrap_or(&Value::Null), v),
            "different" => r.args.iter().all(|p| get(&self.input, p).is_none_or(|o| !identical(o, v))),
            "accepted" => matches!(v, Value::Bool(true)) || matches!(v, Value::Number(n) if n.as_i64() == Some(1)) || matches!(v, Value::String(s) if ["yes", "on", "1", "true"].contains(&s.as_str())),
            "declined" => matches!(v, Value::Bool(false)) || matches!(v, Value::Number(n) if n.as_i64() == Some(0)) || matches!(v, Value::String(s) if ["no", "off", "0", "false"].contains(&s.as_str())),
            "digits_between" => text().is_some_and(|s| s.chars().all(|c| c.is_ascii_digit()) && param_num(0).zip(param_num(1)).is_some_and(|(a, b)| s.len() as f64 >= a && s.len() as f64 <= b)),
            "digits" => text().is_some_and(|s| s.chars().all(|c| c.is_ascii_digit()) && param_num(0).is_some_and(|n| s.len() as f64 == n)),
            "exists" => self.db_count(key, r, v, false).await.is_some_and(|n| n >= expected(v)),
            "unique" => self.db_count(key, r, v, true).await == Some(0),
            _ => true, // unknown rules are ignored here; Laravel would throw BadMethodCallException
        }
    }

    /// `select count(*) from <table> where <column> in (...)`, for `exists` / `unique[:ignore,id_column]`.
    /// `key` is the rule's own key (`items.*.sku`), never a request-supplied object key: the default column is its
    /// last non-`*` segment, so input cannot choose which column gets queried.
    async fn db_count(&self, key: &str, r: &Rule, v: &Value, unique: bool) -> Option<i64> {
        let (pool, pg) = self.db.as_ref()?;
        let table = r.args.first()?;
        let guess = key.rsplit('.').find(|s| *s != "*").unwrap_or(key);
        let column = r.args.get(1).map(String::as_str).filter(|c| !c.is_empty() && *c != "NULL").unwrap_or(guess);
        if !ident_ok(table) || !ident_ok(column) {
            return None;
        }
        let values: Vec<&Value> = match v {
            Value::Array(a) if !unique => a.iter().collect(),
            x => vec![x],
        };
        // Laravel's PDO sends parameters untyped, so the column decides how one is read. sqlx declares a string as
        // TEXT, which Postgres only compares with text, so there each placeholder is cast to its column's type.
        let ph = |i: usize, ty: &str| if *pg { format!("CAST(${i} AS {ty})") } else { "?".to_string() };
        let ty = column_type(pool, *pg, table, column).await?;
        let list = (1..=values.len()).map(|i| ph(i, &ty)).collect::<Vec<_>>().join(",");
        // DISTINCT, like Laravel's `getMultiCount` (`whereIn(...)->distinct()->count($column)`)
        let mut sql = format!("SELECT COUNT(DISTINCT {column}) FROM {table} WHERE {column} IN ({list})");
        let ignore = if unique { r.args.get(2).filter(|i| !i.is_empty() && i.as_str() != "NULL") } else { None };
        if let Some(_) = ignore {
            let idc = r.args.get(3).map(String::as_str).filter(|c| !c.is_empty()).unwrap_or("id");
            if !ident_ok(idc) {
                return None;
            }
            sql += &format!(" AND {idc} != {}", ph(values.len() + 1, &column_type(pool, *pg, table, idc).await?));
        }
        // extra `column,value` where clauses (Go's `extraConds`): after the column, or after unique's ignore pair
        let mut binds: Vec<&str> = Vec::new();
        let mut n = values.len() + ignore.is_some() as usize;
        for c in r.args.get(if unique { 4 } else { 2 }..).unwrap_or(&[]).chunks_exact(2) {
            let (col, val) = (c[0].as_str(), c[1].as_str());
            if !ident_ok(col) {
                return None;
            }
            let (op, val) = match val {
                "NULL" => {
                    sql += &format!(" AND {col} IS NULL");
                    continue;
                }
                "NOT_NULL" => {
                    sql += &format!(" AND {col} IS NOT NULL");
                    continue;
                }
                v => v.strip_prefix('!').map_or(("=", v), |v| ("!=", v)),
            };
            n += 1;
            sql += &format!(" AND {col} {op} {}", ph(n, &column_type(pool, *pg, table, col).await?));
            binds.push(val);
        }
        let mut q = sqlx::query_scalar::<_, i64>(sqlx::AssertSqlSafe(sql.clone()));
        // MySQL compares a number against a text column numerically, so 0 or false would match any non-numeric
        // string: bind strings, as Laravel does.
        for x in &values {
            q = q.bind(bind_str(x));
        }
        for i in ignore.map(String::as_str).into_iter().chain(binds) {
            q = q.bind(i.to_string());
        }
        q.fetch_one(pool).await.ok()
    }

    /// `implicit`: the attribute came from a wildcard rule key; Laravel names those verbatim (`lines.0.unit_cents`).
    fn message(&self, attr: &str, implicit: bool, r: &Rule, ty: &str) -> String {
        let arg = |i: usize| r.args.get(i).map(String::as_str).unwrap_or("");
        let m: &str = match (r.name.as_str(), ty) {
            ("required", _) => "The :attribute field is required.",
            ("string", _) => "The :attribute field must be a string.",
            ("integer", _) => "The :attribute field must be an integer.",
            ("numeric", _) => "The :attribute field must be a number.",
            ("boolean", _) => "The :attribute field must be true or false.",
            ("array", _) => "The :attribute field must be an array.",
            ("email", _) => "The :attribute field must be a valid email address.",
            ("url", _) => "The :attribute field must be a valid URL.",
            ("uuid", _) => "The :attribute field must be a valid UUID.",
            ("alpha", _) => "The :attribute field must only contain letters.",
            ("alpha_num", _) => "The :attribute field must only contain letters and numbers.",
            ("alpha_dash", _) => "The :attribute field must only contain letters, numbers, dashes, and underscores.",
            ("date", _) => "The :attribute field must be a valid date.",
            ("min", "numeric") => "The :attribute field must be at least :min.",
            ("min", "array") => "The :attribute field must have at least :min items.",
            ("min", _) => "The :attribute field must be at least :min characters.",
            ("max", "numeric") => "The :attribute field must not be greater than :max.",
            ("max", "array") => "The :attribute field must not have more than :max items.",
            ("max", _) => "The :attribute field must not be greater than :max characters.",
            ("between", "numeric") => "The :attribute field must be between :min and :max.",
            ("between", "array") => "The :attribute field must have between :min and :max items.",
            ("between", _) => "The :attribute field must be between :min and :max characters.",
            ("size", "numeric") => "The :attribute field must be :size.",
            ("size", "array") => "The :attribute field must contain :size items.",
            ("size", _) => "The :attribute field must be :size characters.",
            ("in" | "not_in" | "exists", _) => "The selected :attribute is invalid.",
            ("regex" | "not_regex", _) => "The :attribute field format is invalid.",
            ("confirmed", _) => "The :attribute field confirmation does not match.",
            ("same", _) => "The :attribute field must match :other.",
            ("different", _) => "The :attribute field and :other must be different.",
            ("accepted", _) => "The :attribute field must be accepted.",
            ("declined", _) => "The :attribute field must be declined.",
            ("filled", _) => "The :attribute field must have a value.",
            ("present", _) => "The :attribute field must be present.",
            ("digits_between", _) => "The :attribute field must be between :min and :max digits.",
            ("digits", _) => "The :attribute field must be :digits digits.",
            ("unique", _) => "The :attribute has already been taken.",
            _ => "The :attribute field is invalid.",
        };
        let (min, max) = if matches!(r.name.as_str(), "between" | "digits_between") { (arg(0), arg(1)) } else { (arg(0), arg(0)) };
        m.replace(":attribute", &if implicit { attr.to_string() } else { display(attr) })
            .replace(":min", min)
            .replace(":max", max)
            .replace(":size", arg(0))
            .replace(":digits", arg(0))
            .replace(":other", &display(arg(0)))
    }
}

/// The Postgres type of `table.column`, without a length: `CAST(x AS varchar(5))` would cut a long value to fit
/// and match it. Empty on other databases, which need no cast. `None` when there is no such column.
pub(crate) async fn column_type(pool: &sqlx::AnyPool, pg: bool, table: &str, column: &str) -> Option<String> {
    if !pg {
        return Some(String::new());
    }
    // unquoted identifiers, as in the query itself, are stored in lower case
    let name = column.rsplit('.').next()?.to_ascii_lowercase();
    sqlx::query_scalar("SELECT format_type(atttypid, -1) FROM pg_attribute WHERE attrelid = CAST($1 AS regclass) AND attname = $2")
        .bind(table.to_string())
        .bind(name)
        .fetch_one(pool)
        .await
        .ok()
}

/// `validateRequired` for a value that is present.
fn required(v: &Value) -> bool {
    match v {
        Value::Null => false,
        Value::String(s) => !crate::php::trim(s).is_empty(),
        Value::Array(a) => !a.is_empty(),
        Value::Object(o) => !o.is_empty(),
        _ => true,
    }
}

/// How many distinct matches `exists` needs: one per distinct value of an array, else 1.
fn expected(v: &Value) -> i64 {
    match v {
        // PHP's array_unique compares as strings: 1, "1" and true are one value
        Value::Array(a) => a.iter().map(sval).collect::<std::collections::HashSet<_>>().len() as i64,
        _ => 1,
    }
}

/// `Arr::set` on a JSON tree built from dotted paths (numeric segments become list indexes in [`listify`]).
fn set_path(root: &mut Value, path: &str, v: Value) {
    let mut cur = root;
    let segs: Vec<&str> = path.split('.').collect();
    for (i, seg) in segs.iter().enumerate() {
        let o = cur.as_object_mut().unwrap();
        if i == segs.len() - 1 {
            o.insert(seg.to_string(), v);
            return;
        }
        cur = o.entry(seg.to_string()).or_insert_with(|| Value::Object(Map::new()));
        if !cur.is_object() {
            *cur = Value::Object(Map::new());
        }
    }
}

/// Objects keyed "0","1",.. in order (and empty ones) become arrays (what `json_encode` does to a PHP list).
fn listify(v: Value) -> Value {
    match v {
        Value::Object(o) => {
            let o: Map<String, Value> = o.into_iter().map(|(k, v)| (k, listify(v))).collect();
            if o.keys().enumerate().all(|(i, k)| *k == i.to_string()) { Value::Array(o.into_values().collect()) } else { Value::Object(o) }
        }
        Value::Array(a) => Value::Array(a.into_iter().map(listify).collect()),
        v => v,
    }
}
