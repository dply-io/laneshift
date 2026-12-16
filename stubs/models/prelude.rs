// Column types that decode on `sqlx::Any` (`ls.db()`) and on typed pools, and serialize as Eloquent does.
enum Raw {
    Int(i64),
    Float(f64),
    Text(String),
}

impl Raw {
    fn text(self) -> String {
        match self {
            Raw::Int(i) => i.to_string(),
            Raw::Float(f) => f.to_string(),
            Raw::Text(s) => s,
        }
    }
}

trait Column: Sized {
    fn from_raw(raw: Raw) -> Result<Self, sqlx::error::BoxDynError>;
}

macro_rules! column {
    ($t:ident $(<const $s:ident>)?) => {
        impl<$(const $s: usize,)? DB: sqlx::Database> sqlx::Type<DB> for $t$(<$s>)?
        where String: sqlx::Type<DB>, i64: sqlx::Type<DB>, f64: sqlx::Type<DB>, bool: sqlx::Type<DB> {
            fn type_info() -> DB::TypeInfo { <String as sqlx::Type<DB>>::type_info() }
            fn compatible(t: &DB::TypeInfo) -> bool {
                <String as sqlx::Type<DB>>::compatible(t) || <i64 as sqlx::Type<DB>>::compatible(t)
                    || <f64 as sqlx::Type<DB>>::compatible(t) || <bool as sqlx::Type<DB>>::compatible(t)
            }
        }
        impl<'r, $(const $s: usize,)? DB: sqlx::Database> sqlx::Decode<'r, DB> for $t$(<$s>)?
        where String: sqlx::Decode<'r, DB> + sqlx::Type<DB>, i64: sqlx::Decode<'r, DB> + sqlx::Type<DB>,
              f64: sqlx::Decode<'r, DB> + sqlx::Type<DB>, bool: sqlx::Decode<'r, DB> + sqlx::Type<DB> {
            fn decode(v: DB::ValueRef<'r>) -> Result<Self, sqlx::error::BoxDynError> {
                let t = sqlx::ValueRef::type_info(&v).into_owned();
                let raw = if <i64 as sqlx::Type<DB>>::compatible(&t) {
                    Raw::Int(<i64 as sqlx::Decode<DB>>::decode(v)?)
                } else if <f64 as sqlx::Type<DB>>::compatible(&t) {
                    Raw::Float(<f64 as sqlx::Decode<DB>>::decode(v)?)
                } else if <String as sqlx::Type<DB>>::compatible(&t) {
                    Raw::Text(<String as sqlx::Decode<DB>>::decode(v)?)
                } else {
                    Raw::Int(<bool as sqlx::Decode<DB>>::decode(v)? as i64)
                };
                <Self as Column>::from_raw(raw)
            }
        }
    };
}

/// A stored time: wall clock in `app.timezone`, or a value with its own offset.
fn instant(s: &str) -> Result<chrono::DateTime<chrono::Utc>, sqlx::error::BoxDynError> {
    use chrono::{DateTime, NaiveDate, NaiveDateTime, TimeZone, Utc};
    if let Ok(t) = DateTime::parse_from_rfc3339(s).or_else(|_| DateTime::parse_from_str(s, "%Y-%m-%d %H:%M:%S%.f%#z")) {
        return Ok(t.with_timezone(&Utc));
    }
    let naive = NaiveDateTime::parse_from_str(s, "%Y-%m-%d %H:%M:%S%.f")
        .or_else(|_| NaiveDate::parse_from_str(s, "%Y-%m-%d").map(|d| d.and_time(Default::default())))?;
    let local = APP_TIMEZONE.from_local_datetime(&naive).earliest().ok_or("time does not exist in app.timezone")?;
    Ok(local.with_timezone(&Utc))
}

fn eloquent<S: serde::Serializer>(t: &chrono::DateTime<chrono::Utc>, s: S) -> Result<S::Ok, S::Error> {
    s.collect_str(&t.format("%Y-%m-%dT%H:%M:%S%.6fZ"))
}

fn rfc3339<'de, D: serde::Deserializer<'de>>(d: D) -> Result<chrono::DateTime<chrono::Utc>, D::Error> {
    instant(&String::deserialize(d)?).map_err(serde::de::Error::custom)
}

/// `datetime` casts and timestamps.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
pub struct DateTime(#[serde(serialize_with = "eloquent", deserialize_with = "rfc3339")] pub chrono::DateTime<chrono::Utc>);
column!(DateTime);

impl Column for DateTime {
    fn from_raw(r: Raw) -> Result<Self, sqlx::error::BoxDynError> {
        Ok(Self(instant(&r.text())?))
    }
}

/// `date` casts: midnight in `app.timezone`, as Eloquent prints them.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
pub struct Date(#[serde(serialize_with = "eloquent", deserialize_with = "rfc3339")] pub chrono::DateTime<chrono::Utc>);
column!(Date);

impl Column for Date {
    fn from_raw(r: Raw) -> Result<Self, sqlx::error::BoxDynError> {
        let s = r.text();
        Ok(Self(instant(s.get(..10).unwrap_or(&s))?))
    }
}

/// `array` / `json` / `object` casts.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(transparent)]
pub struct Json(pub serde_json::Value);
column!(Json);

impl Column for Json {
    fn from_raw(r: Raw) -> Result<Self, sqlx::error::BoxDynError> {
        Ok(Self(serde_json::from_str(&r.text())?))
    }
}

/// Booleans, which SQLite and MySQL store as integers.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
#[serde(transparent)]
pub struct Bool(pub bool);
column!(Bool);

impl Column for Bool {
    fn from_raw(r: Raw) -> Result<Self, sqlx::error::BoxDynError> {
        Ok(Self(!matches!(r.text().as_str(), "0" | "f" | "false" | "")))
    }
}

/// `decimal:S` casts: a string with `S` places.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(transparent)]
pub struct Decimal<const S: usize>(pub String);
column!(Decimal<const S>);

impl<const S: usize> Column for Decimal<S> {
    fn from_raw(r: Raw) -> Result<Self, sqlx::error::BoxDynError> {
        Ok(Self(match r {
            Raw::Int(i) => format!("{:.*}", S, i as f64),
            Raw::Float(f) => format!("{f:.*}", S),
            Raw::Text(s) => s,
        }))
    }
}

macro_rules! deref {
    ($($t:ty => $to:ty),*) => {$(
        impl std::ops::Deref for $t {
            type Target = $to;
            fn deref(&self) -> &$to { &self.0 }
        }
    )*};
}
deref!(DateTime => chrono::DateTime<chrono::Utc>, Date => chrono::DateTime<chrono::Utc>, Json => serde_json::Value, Bool => bool);

impl std::fmt::Display for Bool {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result { self.0.fmt(f) }
}

impl<const S: usize> std::fmt::Display for Decimal<S> {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result { self.0.fmt(f) }
}

impl<const S: usize> std::ops::Deref for Decimal<S> {
    type Target = str;
    fn deref(&self) -> &str { &self.0 }
}
