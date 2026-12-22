// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The licence check refuses what ee/platform/license refuses, and its cache never outlives a key
//! (the TypeScript runner's licence.test.ts).

mod common;

use base64::{Engine, engine::general_purpose::STANDARD};
use code_runner::{
    auth::Verdict,
    licence::{BUILT_IN_KEYS, Check, Keys, LicenceCache, judge},
};
use common::licences::{
    DAY, NOW, at, foreign_pair, issue, issue_by, production_keys, sign, test_keys, test_pair,
};
use serde_json::{Value, json};

/// The verdict on `key` at NOW with the test keys, without the time a good one lasts.
fn check(key: Option<&str>) -> &'static str {
    judge(key, &test_keys(), at(NOW)).verdict().as_str()
}

fn exp(e: Value) -> String {
    issue(&[("exp", Some(e))])
}

#[test]
fn takes_a_good_key_which_the_production_keys_do_not_know() {
    assert_eq!(check(Some(&issue(&[]))), "ok");
    assert_eq!(
        judge(Some(&issue(&[])), &production_keys(), at(NOW)).verdict(),
        Verdict::Invalid
    );
}

#[test]
fn a_good_key_is_good_until_the_end_of_its_grace() {
    let Check::Ok { until } = judge(Some(&issue(&[])), &test_keys(), at(NOW)) else {
        panic!("not ok");
    };
    assert_eq!(until, at(NOW + 30 * DAY + 14 * DAY));
    let trial = issue(&[
        ("exp", Some(json!(NOW + 1000))),
        ("trial", Some(json!(true))),
    ]);
    let Check::Ok { until } = judge(Some(&trial), &test_keys(), at(NOW)) else {
        panic!("not ok");
    };
    assert_eq!(until, at(NOW + 1000));
}

#[test]
fn the_verdicts_of_ee_platform_license() {
    let foreign = issue_by(&[], &foreign_pair());
    let cases: Vec<(&str, Option<String>, &str)> = vec![
        ("no key", None, "missing"),
        ("an empty key", Some(String::new()), "missing"),
        ("not a key", Some("mrl1.e30.AAAA".to_owned()), "invalid"),
        ("a foreign signature", Some(foreign), "invalid"),
        (
            "an unknown kid",
            Some(issue(&[("kid", Some(json!("other")))])),
            "invalid",
        ),
        (
            "version 2",
            Some(issue(&[("v", Some(json!(2)))])),
            "invalid",
        ),
        ("no version", Some(issue(&[("v", None)])), "invalid"),
        (
            "exp equal to iat",
            Some(issue(&[
                ("iat", Some(json!(NOW - DAY))),
                ("exp", Some(json!(NOW - DAY))),
            ])),
            "invalid",
        ),
        (
            "exp before iat",
            Some(issue(&[
                ("iat", Some(json!(NOW - DAY))),
                ("exp", Some(json!(NOW - 2 * DAY))),
            ])),
            "invalid",
        ),
        (
            "a blank customer",
            Some(issue(&[("customer", Some(json!("  ")))])),
            "invalid",
        ),
        ("no customer", Some(issue(&[("customer", None)])), "invalid"),
        (
            "zero seats",
            Some(issue(&[("seats", Some(json!(0)))])),
            "invalid",
        ),
        (
            "a fraction of a seat",
            Some(issue(&[("seats", Some(json!(1.5)))])),
            "invalid",
        ),
        (
            "a blank feature",
            Some(issue(&[("features", Some(json!(["code_mode", " "])))])),
            "invalid",
        ),
        (
            "a date that is not RFC 3339",
            Some(exp(json!("2027-07-01"))),
            "invalid",
        ),
        (
            "a time with no zone",
            Some(exp(json!("2027-07-01T00:00:00"))),
            "invalid",
        ),
        (
            "a month 13",
            Some(exp(json!("2027-13-01T00:00:00Z"))),
            "invalid",
        ),
        (
            "no code_mode",
            Some(issue(&[("features", Some(json!(["scim"])))])),
            "no_feature",
        ),
        (
            "no features",
            Some(issue(&[("features", Some(Value::Null))])),
            "no_feature",
        ),
        (
            "expired 15 days ago",
            Some(exp(json!(NOW - 15 * DAY))),
            "expired",
        ),
        (
            "a trial past exp",
            Some(issue(&[
                ("exp", Some(json!(NOW - 1000))),
                ("trial", Some(json!(true))),
            ])),
            "expired",
        ),
    ];
    for (name, key, want) in cases {
        assert_eq!(check(key.as_deref()), want, "{name}");
    }
}

// As Go's time.Parse(time.RFC3339): the TypeScript runner's cases, checked against Go's output.
#[test]
fn rfc_3339_as_go_reads_it() {
    for (e, good) in [
        ("2027-02-31T00:00:00Z", false),
        ("2027-02-29T00:00:00Z", false),
        ("2028-02-29T00:00:00Z", true),
        ("2027-07-01T24:00:00Z", false),
        ("2027-07-01T00:60:00Z", false),
        ("2027-07-01T00:00:60Z", false),
        ("2027-00-01T00:00:00Z", false),
        ("2027-07-00T00:00:00Z", false),
        ("2027-07-01T00:00:00+24:00", true),
        ("2027-07-01T00:00:00+25:00", false),
        ("2027-07-01T00:00:00+02:60", true),
        ("2027-07-01T00:00:00+02:61", false),
        ("2027-07-01T00:00:00-00:00", true),
        ("2027-07-01T00:00:00,5Z", true),
        ("2027-07-01T00:00:00.Z", false),
        ("2027-07-01t00:00:00Z", false),
        ("2027-07-01T00:00:00z", false),
        ("2027-07-01T1:00:00Z", true),
    ] {
        let want = if good { "ok" } else { "invalid" };
        assert_eq!(check(Some(&exp(json!(e)))), want, "exp {e}");
    }
}

#[test]
fn an_offset_counts_plus_24_00_ends_a_day_earlier() {
    let key = exp(json!("2027-06-01T12:00:00+24:00"));
    let verdict = |ms| judge(Some(&key), &test_keys(), at(ms)).verdict();
    assert_eq!(verdict(NOW), Verdict::Ok);
    // 2027-06-01T12:00+24:00 is 2027-05-31T12:00Z: its grace ends 14 days later.
    let grace_end = NOW - 12 * 3_600_000 + 14 * DAY;
    assert_eq!(verdict(grace_end), Verdict::Expired);
    assert_eq!(verdict(grace_end - 1), Verdict::Ok);
}

#[test]
fn good_keys() {
    for (name, key) in [
        ("expired 3 days ago", exp(json!(NOW - 3 * DAY))),
        ("an offset time", exp(json!("2027-07-01T00:00:00+02:00"))),
        ("fractional seconds", exp(json!("2027-07-01T00:00:00.5Z"))),
        (
            "a trial before exp",
            issue(&[
                ("exp", Some(json!(NOW + 1000))),
                ("trial", Some(json!(true))),
            ]),
        ),
    ] {
        assert_eq!(check(Some(&key)), "ok", "{name}");
    }
}

// What the TypeScript runner reads as JavaScript does: its trim, its numbers, its base64url.
#[test]
fn javascript_reads_of_the_key() {
    let good = issue(&[]);
    // trim() takes JavaScript's white space: U+00A0 and U+FEFF, not U+0085.
    assert_eq!(check(Some(&format!(" \t{good}\u{a0}"))), "ok");
    assert_eq!(check(Some(&format!("\u{feff}{good}"))), "ok");
    assert_eq!(check(Some(&format!("{good}\u{85}"))), "invalid");
    // A line break is refused even inside, where trim() leaves it.
    assert_eq!(check(Some(&format!("{good}\n"))), "ok");
    let (head, sig) = good.rsplit_once('.').expect("a key");
    assert_eq!(check(Some(&format!("{head}.\r{sig}"))), "invalid");
    // Padding and a fourth part are not a key.
    assert_eq!(check(Some(&format!("{good}="))), "invalid");
    assert_eq!(check(Some(&format!("{good}.x"))), "invalid");
    assert_eq!(check(Some(&good.replacen("mrl1", "mrl2", 1))), "invalid");
    // Numbers are JavaScript's: 1.0 is the version 1, 5.0 seats are whole.
    assert_eq!(check(Some(&issue(&[("v", Some(json!(1.0)))]))), "ok");
    assert_eq!(check(Some(&issue(&[("seats", Some(json!(5.0)))]))), "ok");
    assert_eq!(
        check(Some(&issue(&[("seats", Some(json!("5")))]))),
        "invalid"
    );
    assert_eq!(check(Some(&issue(&[("v", Some(json!("1")))]))), "invalid");
    // trial must be a boolean when given; a null is not.
    assert_eq!(check(Some(&issue(&[("trial", None)]))), "ok");
    assert_eq!(
        check(Some(&issue(&[("trial", Some(Value::Null))]))),
        "invalid"
    );
    // A feature that is white space to JavaScript (U+3000) is blank; U+0085 is not.
    let blank = issue(&[("features", Some(json!(["code_mode", "\u{3000}"])))]);
    assert_eq!(check(Some(&blank)), "invalid");
    let odd = issue(&[("features", Some(json!(["code_mode", "\u{85}"])))]);
    assert_eq!(check(Some(&odd)), "ok");
    // Unknown claims are ignored.
    assert_eq!(
        check(Some(&issue(&[("extra", Some(json!({"a": [1]})))]))),
        "ok"
    );
}

// JSON as JSON.parse reads it: any depth, numbers past a double, the last of repeated claims,
// bytes that are not UTF-8 as U+FFFD; claims that are not an object are not a key.
#[test]
fn json_parse_reads_of_the_claims() {
    let claims = |rest: &str| {
        let text = format!(
            r#"{{"v":1,"kid":"test","customer":"Acme","seats":5,"features":["code_mode"],"iat":"2026-06-01T00:00:00Z","exp":"2027-07-01T00:00:00Z"{rest}}}"#
        );
        check(Some(&sign(text.as_bytes(), &test_pair())))
    };
    assert_eq!(claims(""), "ok");
    let deep = format!(r#","x":{}1{}"#, "[".repeat(10_000), "]".repeat(10_000));
    assert_eq!(claims(&deep), "ok");
    assert_eq!(claims(r#","x":1e400"#), "ok");
    assert_eq!(claims(r#","seats":0"#), "invalid");
    assert_eq!(claims(r#","seats":0,"seats":2"#), "ok");
    assert_eq!(claims(r#","seats":1e400"#), "invalid");
    assert_eq!(claims(r#","v":1.0000000000000000001"#), "ok");
    assert_eq!(claims(r#","x":[1,]"#), "invalid");
    let mut odd = br#"{"v":1,"kid":"test","customer":"Acme"#.to_vec();
    odd.push(0xff);
    odd.extend_from_slice(br#"","seats":5,"features":["code_mode"],"iat":"2026-06-01T00:00:00Z","exp":"2027-07-01T00:00:00Z"}"#);
    assert_eq!(check(Some(&sign(&odd, &test_pair()))), "ok");
    for not_an_object in ["[]", "1", "null", r#""a""#, ""] {
        let key = sign(not_an_object.as_bytes(), &test_pair());
        assert_eq!(check(Some(&key)), "invalid", "{not_an_object}");
    }
}

#[test]
fn the_built_in_keys_are_the_committed_file() {
    #[cfg(not(feature = "test-keys"))]
    assert_eq!(BUILT_IN_KEYS, include_str!("../../../licence-keys.json"));
    #[cfg(feature = "test-keys")]
    assert_eq!(
        BUILT_IN_KEYS,
        include_str!("../../../licence-keys.test.json")
    );
    assert!(Keys::from_json(BUILT_IN_KEYS).is_ok());
}

#[test]
fn the_test_keys_hold_the_test_pair() {
    let file: Value =
        serde_json::from_str(include_str!("../../../licence-keys.test.json")).expect("JSON");
    let public = STANDARD.encode(test_pair().verifying_key().to_bytes());
    assert_eq!(
        file,
        json!({"keys": {"test": public}, "gracePeriodMs": 1_209_600_000})
    );
}

#[test]
fn keys_that_are_not_keys_are_refused() {
    assert!(Keys::from_json("").is_err());
    assert!(Keys::from_json(r#"{"keys":{"a":"AAAA"},"gracePeriodMs":1}"#).is_err());
    assert!(Keys::from_json(r#"{"keys":{},"gracePeriodMs":1209600000}"#).is_err());
    let public = STANDARD.encode(test_pair().verifying_key().to_bytes());
    assert!(Keys::from_json(&format!(r#"{{"keys":{{"a":"{public}"}}}}"#)).is_err());
    assert!(
        Keys::from_json(&format!(
            r#"{{"keys":{{"a":"{public}"}},"gracePeriodMs":-1}}"#
        ))
        .is_err()
    );
}

#[test]
fn the_cache_remembers_a_good_key_for_60_s() {
    let cache = LicenceCache::new(test_keys());
    let key = exp(json!(NOW + 30 * DAY));
    assert_eq!(cache.check(Some(&key), at(NOW)).verdict(), Verdict::Ok);
    assert_eq!(
        cache.check(Some(&key), at(NOW + 59_999)).verdict(),
        Verdict::Ok
    );
}

#[test]
fn the_cache_never_keeps_a_key_past_the_end_of_its_grace() {
    let cache = LicenceCache::new(test_keys());
    // Its grace ends 10 s from now.
    let key = exp(json!(NOW - 14 * DAY + 10_000));
    assert_eq!(cache.check(Some(&key), at(NOW)).verdict(), Verdict::Ok);
    assert_eq!(
        cache.check(Some(&key), at(NOW + 10_000)).verdict(),
        Verdict::Expired
    );
}

#[test]
fn the_cache_never_keeps_a_trial_past_exp() {
    let cache = LicenceCache::new(test_keys());
    let key = issue(&[
        ("exp", Some(json!(NOW + 5_000))),
        ("trial", Some(json!(true))),
    ]);
    assert_eq!(cache.check(Some(&key), at(NOW)).verdict(), Verdict::Ok);
    assert_eq!(
        cache.check(Some(&key), at(NOW + 5_000)).verdict(),
        Verdict::Expired
    );
}

#[test]
fn the_cache_keeps_no_refusal_and_no_missing_key() {
    let cache = LicenceCache::new(test_keys());
    assert_eq!(cache.check(None, at(NOW)).verdict(), Verdict::Missing);
    assert_eq!(cache.check(Some(""), at(NOW)).verdict(), Verdict::Missing);
    // An expired key stays expired, and is judged again each time.
    let key = exp(json!(NOW - 15 * DAY));
    assert_eq!(cache.check(Some(&key), at(NOW)).verdict(), Verdict::Expired);
    assert_eq!(
        cache.check(Some(&key), at(NOW + 1)).verdict(),
        Verdict::Expired
    );
    // A refusal is judged again: the same key turns good when judged at an earlier time.
    assert_eq!(
        cache.check(Some(&key), at(NOW - 2 * DAY)).verdict(),
        Verdict::Ok
    );
}

#[test]
fn the_cache_tells_keys_apart_by_the_raw_header() {
    let cache = LicenceCache::new(test_keys());
    let key = issue(&[]);
    assert_eq!(cache.check(Some(&key), at(NOW)).verdict(), Verdict::Ok);
    // The same key with white space around is another header: judged on its own, and good.
    let spaced = format!(" {key} ");
    assert_eq!(
        cache.check(Some(&spaced), at(NOW + 1)).verdict(),
        Verdict::Ok
    );
    assert_eq!(
        cache.check(Some("mrl1.e30.AAAA"), at(NOW + 2)).verdict(),
        Verdict::Invalid
    );
}

#[test]
fn the_seam_judges_now_with_the_cache() {
    let licence = LicenceCache::new(test_keys()).into_licence();
    assert_eq!(licence(None), Verdict::Missing);
    assert_eq!(licence(Some("mrl1.e30.AAAA")), Verdict::Invalid);
    // The seam reads the clock: a key that ends in 9999 is good, one that ended in 2001 is not.
    let far = issue(&[("exp", Some(json!("9999-12-31T23:59:59Z")))]);
    assert_eq!(licence(Some(&far)), Verdict::Ok);
    let old = issue(&[
        ("iat", Some(json!("2000-01-01T00:00:00Z"))),
        ("exp", Some(json!("2001-01-01T00:00:00Z"))),
    ]);
    assert_eq!(licence(Some(&old)), Verdict::Expired);
}
