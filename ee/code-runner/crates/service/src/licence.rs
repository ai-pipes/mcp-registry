// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The gateway's licence (design 8): the gateway sends its key with every start, and the runner
//! checks it offline with the issuer's public keys, as ee/platform/license reads it and as the
//! TypeScript runner's licence.ts did, step for step. Nothing here keeps, logs or returns the key:
//! the cache holds its SHA-256 only.

use std::{
    collections::HashMap,
    sync::{Arc, Mutex, PoisonError},
    time::{Duration, SystemTime, UNIX_EPOCH},
};

use base64::{
    Engine,
    engine::general_purpose::{STANDARD, URL_SAFE_NO_PAD},
};
use ed25519_dalek::{Signature, VerifyingKey};
use serde_json::{Value, value::RawValue};
use sha2::{Digest, Sha256};

use crate::auth::{Licence, Verdict};

/// The issuer's public keys and grace period built into this runner: `licence-keys.json`, the
/// output of `go run ./ee/platform/license/cmd/keysgen` (make code-runner-keys); with the feature
/// `test-keys`, the test pair's (`licence-keys.test.json`) in its place.
#[cfg(not(feature = "test-keys"))]
pub const BUILT_IN_KEYS: &str = include_str!("../../../licence-keys.json");
#[cfg(feature = "test-keys")]
pub const BUILT_IN_KEYS: &str = include_str!("../../../licence-keys.test.json");

/// The feature a gateway's licence must list.
const FEATURE: &str = "code_mode";
const PREFIX: &str = "mrl1";
/// How long a key found good is taken as good without checking it again, in ms.
const CACHE_MS: f64 = 60_000.0;

/// The keys a licence is checked with: Ed25519 public keys by kid, and the grace period.
pub struct Keys {
    keys: HashMap<String, VerifyingKey>,
    grace_ms: f64,
}

impl Keys {
    /// Reads keysgen's JSON: `{"keys":{"<kid>":"<base64 of the raw key>"},"gracePeriodMs":<n>}`.
    pub fn from_json(text: &str) -> Result<Self, String> {
        let file: Value = serde_json::from_str(text).map_err(|e| e.to_string())?;
        let keys = file
            .get("keys")
            .and_then(Value::as_object)
            .filter(|keys| !keys.is_empty())
            .ok_or("no keys")?;
        let keys = keys
            .iter()
            .map(|(kid, raw)| {
                let raw: [u8; 32] = raw
                    .as_str()
                    .and_then(|raw| STANDARD.decode(raw).ok())
                    .and_then(|raw| raw.try_into().ok())
                    .ok_or_else(|| format!("the key {kid} is not 32 bytes of base64"))?;
                let key = VerifyingKey::from_bytes(&raw)
                    .map_err(|_| format!("the key {kid} is not an Ed25519 key"))?;
                Ok((kid.clone(), key))
            })
            .collect::<Result<_, String>>()?;
        let grace_ms = file
            .get("gracePeriodMs")
            .and_then(Value::as_u64)
            .ok_or("no gracePeriodMs")?;
        Ok(Self {
            keys,
            grace_ms: grace_ms as f64,
        })
    }

    /// The keys built into this runner.
    ///
    /// # Panics
    /// If `BUILT_IN_KEYS` is not keys, which its tests rule out.
    #[must_use]
    pub fn built_in() -> Self {
        Self::from_json(BUILT_IN_KEYS).expect("the built-in licence keys")
    }
}

/// What the licence check says of a key: for a good one, until when it stays good (the end of its
/// grace; of exp for a trial).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Check {
    Ok { until: SystemTime },
    Missing,
    Invalid,
    NoFeature,
    Expired,
}

impl Check {
    #[must_use]
    pub fn verdict(self) -> Verdict {
        match self {
            Self::Ok { .. } => Verdict::Ok,
            Self::Missing => Verdict::Missing,
            Self::Invalid => Verdict::Invalid,
            Self::NoFeature => Verdict::NoFeature,
            Self::Expired => Verdict::Expired,
        }
    }
}

/// Whether `key` lets a gateway start runs at `now`: `mrl1.<payload>.<sig>`, the signature Ed25519
/// over `mrl1.<payload>` by a key of `keys`, version 1, the feature `code_mode`, and `now` before
/// the end of the grace (none for a trial).
#[must_use]
pub fn judge(key: Option<&str>, keys: &Keys, now: SystemTime) -> Check {
    match end(key, keys, ms(now)) {
        Ok(end) => Check::Ok {
            until: time_at(end),
        },
        Err(check) => check,
    }
}

/// The checks of `judge` in the TypeScript runner's order, the first that fails deciding; for a
/// good key, the end of its grace in ms since the epoch. Times are ms in `f64`, as JavaScript's.
fn end(key: Option<&str>, keys: &Keys, now: f64) -> Result<f64, Check> {
    let key = key.filter(|k| !k.is_empty()).ok_or(Check::Missing)?;
    let text = js_trim(key);
    if text.contains(['\r', '\n']) {
        return Err(Check::Invalid);
    }
    let parts: Vec<&str> = text.split('.').collect();
    let &[PREFIX, encoded, signature] = parts.as_slice() else {
        return Err(Check::Invalid);
    };
    let body = decode(encoded).ok_or(Check::Invalid)?;
    let sig: [u8; 64] = decode(signature)
        .and_then(|sig| sig.try_into().ok())
        .ok_or(Check::Invalid)?;
    // As Node's Buffer.toString('utf8'): a byte that is not UTF-8 becomes U+FFFD. The claims are
    // read one level deep (serde_json skips a raw value without recursion), so a claim nested
    // deeper than serde_json's 128 levels is read as JSON.parse reads it; only the claims judged
    // are read further, and one that does not read is invalid.
    let claims: HashMap<String, Box<RawValue>> =
        serde_json::from_str(&String::from_utf8_lossy(&body)).map_err(|_| Check::Invalid)?;
    let claim = |name: &str| -> Result<Option<Value>, Check> {
        claims
            .get(name)
            .map(|raw| serde_json::from_str(raw.get()).map_err(|_| Check::Invalid))
            .transpose()
    };
    let kid = claim("kid")?;
    let public = kid
        .as_ref()
        .and_then(Value::as_str)
        .and_then(|kid| keys.keys.get(kid));
    let (Some(public), true) = (public, number(claim("v")?.as_ref()) == Some(1.0)) else {
        return Err(Check::Invalid);
    };
    let signed = format!("{PREFIX}.{encoded}");
    if public
        .verify_strict(signed.as_bytes(), &Signature::from_bytes(&sig))
        .is_err()
    {
        return Err(Check::Invalid);
    }
    let (iat, exp) = (time(claim("iat")?.as_ref()), time(claim("exp")?.as_ref()));
    let (Some(iat), Some(exp)) = (iat, exp) else {
        return Err(Check::Invalid);
    };
    let customer = claim("customer")?;
    let customer = customer.as_ref().and_then(Value::as_str);
    let seats = number(claim("seats")?.as_ref());
    let trial = claim("trial")?;
    let trial = trial.as_ref();
    let features = claim("features")?;
    let features = match &features {
        None | Some(Value::Null) => Some(Vec::new()),
        Some(Value::Array(all)) => all
            .iter()
            .map(|f| f.as_str().filter(|f| !js_trim(f).is_empty()))
            .collect::<Option<Vec<&str>>>(),
        Some(_) => None,
    };
    let valid = exp > iat
        && customer.is_some_and(|c| !js_trim(c).is_empty())
        && seats.is_some_and(|s| s.fract() == 0.0 && s >= 1.0)
        && trial.is_none_or(Value::is_boolean);
    let Some(features) = features.filter(|_| valid) else {
        return Err(Check::Invalid);
    };
    if !features.contains(&FEATURE) {
        return Err(Check::NoFeature);
    }
    let end = if trial == Some(&Value::Bool(true)) {
        exp
    } else {
        exp + keys.grace_ms
    };
    if now < end {
        Ok(end)
    } else {
        Err(Check::Expired)
    }
}

/// A JSON number as JavaScript reads it (a finite double), or `None` for anything else.
fn number(v: Option<&Value>) -> Option<f64> {
    v.and_then(Value::as_number)
        .and_then(serde_json::Number::as_f64)
        .filter(|n| n.is_finite())
}

/// JavaScript's `String.prototype.trim`: its white space and line terminators are Unicode's
/// White_Space without U+0085, and with U+FEFF.
fn js_trim(s: &str) -> &str {
    s.trim_matches(|c: char| (c.is_whitespace() && c != '\u{85}') || c == '\u{feff}')
}

/// Canonical base64url without padding, as Node decodes and re-encodes it, or `None`.
fn decode(s: &str) -> Option<Vec<u8>> {
    if !s
        .bytes()
        .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
    {
        return None;
    }
    let bytes = URL_SAFE_NO_PAD.decode(s).ok()?;
    (URL_SAFE_NO_PAD.encode(&bytes) == s).then_some(bytes)
}

/// An RFC 3339 time read as Go's `time.Parse(time.RFC3339)` reads it, in ms since the epoch (with
/// the fraction JavaScript's arithmetic gives): calendar fields in range (February 29 only in a
/// leap year, hours to 23, seconds to 59), a fraction after `.` or `,`, an hour of one or two
/// digits, and a zone of `Z` or an offset of up to 24:60. The grammar is the TypeScript runner's
/// `^(\d{4})-(\d{2})-(\d{2})T(\d{1,2}):(\d{2}):(\d{2})([.,]\d+)?(Z|([+-])(\d{2}):(\d{2}))$`.
fn time(v: Option<&Value>) -> Option<f64> {
    let mut r = Reader(v?.as_str()?.as_bytes());
    let year = r.digits(4)?;
    r.byte(b'-')?;
    let month = r.digits(2)?;
    r.byte(b'-')?;
    let day = r.digits(2)?;
    r.byte(b'T')?;
    let hour = r.digits(2).or_else(|| r.digits(1))?;
    r.byte(b':')?;
    let minute = r.digits(2)?;
    r.byte(b':')?;
    let second = r.digits(2)?;
    let mut fraction = 0.0;
    if r.byte(b'.').or_else(|| r.byte(b',')).is_some() {
        let digits = r.run();
        if digits.is_empty() {
            return None;
        }
        fraction = format!("0.{digits}").parse().ok()?;
    }
    let offset = if r.byte(b'Z').is_some() {
        0
    } else {
        let sign = if r.byte(b'+').is_some() {
            1
        } else {
            r.byte(b'-')?;
            -1
        };
        let hours = r.digits(2)?;
        r.byte(b':')?;
        let minutes = r.digits(2)?;
        if hours > 24 || minutes > 60 {
            return None;
        }
        sign * (hours * 60 + minutes) * 60_000
    };
    if !r.0.is_empty()
        || !(1..=12).contains(&month)
        || day < 1
        || day > days_in(year, month)
        || hour > 23
        || minute > 59
        || second > 59
    {
        return None;
    }
    let whole = days_from_civil(year, month, day) * 86_400_000
        + hour * 3_600_000
        + minute * 60_000
        + second * 1000;
    Some(whole as f64 + fraction * 1000.0 - offset as f64)
}

/// The rest of a time being read.
struct Reader<'a>(&'a [u8]);

impl Reader<'_> {
    /// Exactly `n` ASCII digits, as a number.
    fn digits(&mut self, n: usize) -> Option<i64> {
        let (head, rest) = self.0.split_at_checked(n)?;
        if !head.iter().all(u8::is_ascii_digit) {
            return None;
        }
        self.0 = rest;
        Some(head.iter().fold(0, |n, d| n * 10 + i64::from(d - b'0')))
    }

    fn byte(&mut self, b: u8) -> Option<()> {
        let (&first, rest) = self.0.split_first()?;
        (first == b).then(|| self.0 = rest)
    }

    /// The ASCII digits that come next, maybe none.
    fn run(&mut self) -> &str {
        let n = self.0.iter().take_while(|b| b.is_ascii_digit()).count();
        let (head, rest) = self.0.split_at(n);
        self.0 = rest;
        std::str::from_utf8(head).unwrap_or_default()
    }
}

fn days_in(year: i64, month: i64) -> i64 {
    match month {
        2 if year % 4 == 0 && (year % 100 != 0 || year % 400 == 0) => 29,
        2 => 28,
        4 | 6 | 9 | 11 => 30,
        _ => 31,
    }
}

/// Days from 1970-01-01 to a date of the proleptic Gregorian calendar (Howard Hinnant's
/// days_from_civil).
fn days_from_civil(year: i64, month: i64, day: i64) -> i64 {
    let y = if month <= 2 { year - 1 } else { year };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let mp = (month + 9) % 12;
    let doy = (153 * mp + 2) / 5 + day - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}

/// `t` in whole ms since the epoch, as JavaScript's `Date.now()`.
fn ms(t: SystemTime) -> f64 {
    match t.duration_since(UNIX_EPOCH) {
        Ok(d) => d.as_millis() as f64,
        Err(e) => -(e.duration().as_millis() as f64),
    }
}

/// The time `ms` after the epoch (the epoch for a time before it, which no good key ends at).
fn time_at(ms: f64) -> SystemTime {
    Duration::try_from_secs_f64(ms / 1000.0)
        .ok()
        .and_then(|d| UNIX_EPOCH.checked_add(d))
        .unwrap_or(UNIX_EPOCH)
}

/// Remembers good keys by the SHA-256 of the header they came in for a minute, never past the end
/// of their grace (of exp for a trial); other answers are not kept.
pub struct LicenceCache {
    keys: Keys,
    /// By the header's SHA-256: until when the key is taken as good, and the end of its grace.
    good: Mutex<HashMap<[u8; 32], (f64, f64)>>,
}

impl LicenceCache {
    #[must_use]
    pub fn new(keys: Keys) -> Self {
        Self {
            keys,
            good: Mutex::new(HashMap::new()),
        }
    }

    /// The licence check of the header `key` at `now`.
    pub fn check(&self, key: Option<&str>, now: SystemTime) -> Check {
        let Some(key) = key.filter(|k| !k.is_empty()) else {
            return Check::Missing;
        };
        let id: [u8; 32] = Sha256::digest(key.as_bytes()).into();
        let now = ms(now);
        {
            let mut good = self.good.lock().unwrap_or_else(PoisonError::into_inner);
            match good.get(&id) {
                Some(&(until, end)) if now < until => {
                    return Check::Ok {
                        until: time_at(end),
                    };
                }
                Some(_) => {
                    good.remove(&id);
                }
                None => {}
            }
        }
        match end(Some(key), &self.keys, now) {
            Ok(end) => {
                let mut good = self.good.lock().unwrap_or_else(PoisonError::into_inner);
                good.retain(|_, &mut (until, _)| until > now);
                // Never past the end of the licence itself.
                good.insert(id, ((now + CACHE_MS).min(end), end));
                Check::Ok {
                    until: time_at(end),
                }
            }
            Err(check) => check,
        }
    }

    /// The service's licence check: this cache at the time of each start.
    #[must_use]
    pub fn into_licence(self) -> Licence {
        Arc::new(move |key| self.check(key, SystemTime::now()).verdict())
    }
}
