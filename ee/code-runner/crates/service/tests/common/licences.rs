// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Licence keys for tests, signed by the test pair of ee/platform/license (its seed is committed for
//! tests only and is in no build), as the TypeScript runner's test/licences.ts signs them.

use std::time::{Duration, SystemTime, UNIX_EPOCH};

use base64::{
    Engine,
    engine::general_purpose::{STANDARD, URL_SAFE_NO_PAD},
};
use code_runner::licence::Keys;
use ed25519_dalek::{Signer, SigningKey};
use serde_json::{Map, Value, json};

/// 2027-06-01T00:00:00Z in ms since the epoch.
pub const NOW: i64 = 1_811_808_000_000;
pub const DAY: i64 = 86_400_000;

/// The test pair, from ee/platform/license/testdata/test-seed.b64.
pub fn test_pair() -> SigningKey {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../platform/license/testdata/test-seed.b64"
    );
    let raw = std::fs::read_to_string(path).expect("the test seed");
    let seed: [u8; 32] = STANDARD
        .decode(raw.trim())
        .expect("base64")
        .try_into()
        .expect("32 bytes");
    SigningKey::from_bytes(&seed)
}

/// A key pair no kid stands for.
pub fn foreign_pair() -> SigningKey {
    SigningKey::from_bytes(&[7; 32])
}

/// The keys of the runner's test build: the test pair's public key under the kid "test".
pub fn test_keys() -> Keys {
    Keys::from_json(include_str!("../../../../licence-keys.test.json")).expect("test keys")
}

/// The issuer's keys, as the runner builds them in without the feature test-keys.
pub fn production_keys() -> Keys {
    Keys::from_json(include_str!("../../../../licence-keys.json")).expect("production keys")
}

/// The time `ms` after the epoch.
pub fn at(ms: i64) -> SystemTime {
    UNIX_EPOCH + Duration::from_millis(u64::try_from(ms).expect("after the epoch"))
}

/// `ms` after the epoch as JavaScript's toISOString writes it: `2027-06-01T00:00:00.000Z`.
pub fn iso(ms: i64) -> String {
    let (days, rest) = (ms.div_euclid(DAY), ms.rem_euclid(DAY));
    // Howard Hinnant's civil_from_days.
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z - era * 146_097;
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let y = yoe + era * 400 + i64::from(m <= 2);
    format!(
        "{y:04}-{m:02}-{d:02}T{:02}:{:02}:{:02}.{:03}Z",
        rest / 3_600_000,
        rest / 60_000 % 60,
        rest / 1000 % 60,
        rest % 1000
    )
}

/// A key for the claims of a good one with `changes` made: `None` removes a claim, a number for
/// iat or exp is written in RFC 3339. Signed by `by`.
pub fn issue_by(changes: &[(&str, Option<Value>)], by: &SigningKey) -> String {
    let mut all: Map<String, Value> = [
        ("v", json!(1)),
        ("kid", json!("test")),
        ("customer", json!("Acme Corp")),
        ("seats", json!(5)),
        ("features", json!(["scim", "code_mode"])),
        ("iat", json!(NOW - 365 * DAY)),
        ("exp", json!(NOW + 30 * DAY)),
        ("trial", json!(false)),
    ]
    .into_iter()
    .map(|(k, v)| (k.to_owned(), v))
    .collect();
    for (name, value) in changes {
        match value {
            Some(v) => all.insert((*name).to_owned(), v.clone()),
            None => all.shift_remove(*name),
        };
    }
    for name in ["iat", "exp"] {
        if let Some(t) = all.get(name).and_then(Value::as_i64) {
            all.insert(name.to_owned(), json!(iso(t)));
        }
    }
    let body = serde_json::to_vec(&Value::Object(all)).expect("claims");
    sign(&body, by)
}

/// A key for the claims `body` as they are, signed by `by`.
pub fn sign(body: &[u8], by: &SigningKey) -> String {
    let signed = format!("mrl1.{}", URL_SAFE_NO_PAD.encode(body));
    let sig = by.sign(signed.as_bytes());
    format!("{signed}.{}", URL_SAFE_NO_PAD.encode(sig.to_bytes()))
}

/// A key signed by the test pair.
pub fn issue(changes: &[(&str, Option<Value>)]) -> String {
    issue_by(changes, &test_pair())
}

#[test]
fn iso_writes_as_javascript_does() {
    assert_eq!(iso(NOW), "2027-06-01T00:00:00.000Z");
    assert_eq!(iso(NOW - 365 * DAY + 1), "2026-06-01T00:00:00.001Z");
    assert_eq!(iso(0), "1970-01-01T00:00:00.000Z");
    assert_eq!(iso(951_782_400_000 + 3_723_456), "2000-02-29T01:02:03.456Z");
}
