// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Values between Monty and JSON: sizes and integers too large to convert, numbers written as the
//! TypeScript runner writes them, and tool answers nested too deep.

use std::time::{Duration, Instant};

use super::common::{self, Opts, engine, message, ok, resume, run, start_paused, text};
use code_runner_engine::json_number;
use serde_json::json;

/// A list of one 1 MB string n times: 1 MB in the sandbox, n MB as JSON.
fn big(n: u32) -> String {
    format!("a = [\"a\" * 1000000] * {n}\n")
}

const DOUBLED: &str = "a = [1]\nfor _ in range(60):\n    a = [a, a]\n";

/// Runs a script that must end at once, without building its whole value in the runner.
fn bounded(code: &str, o: Opts) -> serde_json::Value {
    let t0 = Instant::now();
    let (step, growth) = common::peak_growth(|| run(code, o));
    assert!(
        t0.elapsed() < Duration::from_millis(2000),
        "{:?}",
        t0.elapsed()
    );
    // Unbounded, the 1 MB string 200 times took 719 MB in the TypeScript runner. Measured on Linux
    // only (see `peak_growth`).
    if let Some(growth) = growth {
        assert!(
            growth < 256 << 20,
            "the resident memory grew by {growth} bytes"
        );
    }
    step
}

fn large() -> [(&'static str, String); 3] {
    [
        ("a shared list doubled 60 times", DOUBLED.to_owned()),
        ("one 1 MB string 200 times", big(200)),
        ("one 1 MB string 600 times", big(600)),
    ]
}

#[test]
fn a_large_value_as_the_result() {
    let _e = engine();
    for (name, code) in large() {
        let step = bounded(&format!("{code}result = a"), Opts::default());
        common::assert_matches(
            &step,
            &json!({"type": "failed", "kind": "limit", "limit": "result_size"}),
        );
        assert_eq!(
            step["message"], "result is more than 24000 bytes of JSON",
            "{name}"
        );
    }
}

#[test]
fn a_large_value_as_an_argument() {
    let _e = engine();
    for (name, code) in large() {
        let script = format!(
            "{code}try:\n    anything(x=a)\n    result = \"sent\"\nexcept TypeError as e:\n    result = str(e)"
        );
        assert_eq!(
            bounded(&script, Opts::loose()),
            json!({"type": "done", "result": "arguments of anything are larger than 2 MiB"}),
            "{name}"
        );
    }
}

const TOO_MANY_DIGITS: [&str; 5] = [
    "2**20000",
    "-(2**20000)",
    "10**4300",
    "-(10**4300)",
    "2**20000000",
];

// Writing a huge integer in decimal takes time that grows faster than its size: no integer of more
// than 4300 digits is written, and its bit length refuses a larger one before it is.
#[test]
fn an_integer_of_more_than_4300_digits_as_the_result_is_a_runtime_failure() {
    let _e = engine();
    for value in TOO_MANY_DIGITS {
        let t0 = Instant::now();
        assert_eq!(
            run(&format!("result = {value}"), Opts::default()),
            json!({"type": "failed", "kind": "runtime", "message": "integer has more than 4300 digits"}),
            "{value}"
        );
        assert!(
            t0.elapsed() < Duration::from_millis(100),
            "{value}: {:?}",
            t0.elapsed()
        );
    }
}

#[test]
fn an_integer_of_more_than_4300_digits_as_an_argument_raises_type_error() {
    let _e = engine();
    for value in TOO_MANY_DIGITS {
        let script = format!(
            "try:\n    anything(x={value})\n    result = \"sent\"\nexcept TypeError as e:\n    result = str(e)"
        );
        let t0 = Instant::now();
        assert_eq!(
            run(&script, Opts::loose()),
            json!({"type": "done", "result": "arguments of anything contain an integer with more than 4300 digits"}),
            "{value}"
        );
        assert!(
            t0.elapsed() < Duration::from_millis(100),
            "{value}: {:?}",
            t0.elapsed()
        );
    }
}

#[test]
fn an_integer_of_4300_digits_keeps_its_digits() {
    let _e = engine();
    for (value, digits) in [
        ("10**4299", format!("1{}", "0".repeat(4299))),
        ("-(10**4300 - 1)", format!("-{}", "9".repeat(4300))),
    ] {
        let code_runner_engine::Started::Ended(step) =
            code_runner_engine::start(message(&format!("result = {value}"), Opts::default()))
        else {
            panic!("expected the end");
        };
        assert_eq!(
            text(&step),
            format!(r#"{{"type":"done","result":{digits}}}"#),
            "{value}"
        );
    }
}

#[test]
fn an_argument_refused_500_times_does_not_hold_the_runner_up() {
    let _e = engine();
    let script = "n = 0\nfor _ in range(500):\n    try:\n        anything(x=[2**20000])\n    except TypeError as e:\n        m = str(e)\n        n += 1\nresult = [n, m]";
    let t0 = Instant::now();
    assert_eq!(
        run(script, Opts::loose()),
        json!({"type": "done", "result": [500, "arguments of anything contain an integer with more than 4300 digits"]})
    );
    assert!(
        t0.elapsed() < Duration::from_millis(2000),
        "{:?}",
        t0.elapsed()
    );
}

#[test]
fn arguments_up_to_2_mib_go_to_the_host() {
    let _e = engine();
    let (x, step) = start_paused("result = anything(x=\"a\" * 2000000)", Opts::loose());
    common::assert_matches(&step, &json!({"type": "call", "seq": 1}));
    drop(x);
}

// Numbers leave the runner as JavaScript writes them (Number::toString), as the gateway expects.
#[test]
fn numbers_like_ts() {
    for (v, want) in [
        (2.0, "2"),
        (-0.0, "0"),
        (1e300, "1e+300"),
        (1e21, "1e+21"),
        (1e-7, "1e-7"),
        (123_456_789_012_345_680_000.0, "123456789012345680000"),
        (0.1, "0.1"),
        (5e-324, "5e-324"),
        (1e16, "10000000000000000"),
        (1.5, "1.5"),
        (-2.5e-7, "-2.5e-7"),
        (0.000_001, "0.000001"),
    ] {
        assert_eq!(json_number(v), want, "{v:e}");
    }
}

#[test]
fn floats_in_a_result_are_written_as_javascript_writes_them() {
    let _e = engine();
    let code_runner_engine::Started::Ended(step) = code_runner_engine::start(message(
        "result = [2.0, -0.0, 1e300, 1e16, 1.5, [1.0, 2], 2**53, 2**53 + 1, -(2**63), 2**60]",
        Opts::default(),
    )) else {
        panic!("expected the end");
    };
    assert_eq!(
        text(&step),
        r#"{"type":"done","result":[2,0,1e+300,10000000000000000,1.5,[1,2],9007199254740992,9007199254740993,-9223372036854775808,1152921504606846976]}"#
    );
}

// A tool answer reaches the script as JavaScript read it: integral numbers become int, integers
// past 2^53 stay exact.
#[test]
fn numbers_of_a_tool_answer_reach_the_script_like_ts() {
    let _e = engine();
    let code = "x = anything()\nresult = [[type(v).__name__, v] for v in x]";
    let (x, _) = start_paused(code, Opts::loose());
    let answer =
        "[1.0, -0, -0.0, 1e2, 1.5, 9007199254740993, -123456789012345678901234567890, 1e300, 1e19]";
    assert_eq!(
        common::text(&match x.resume(1, ok(answer)) {
            Ok(code_runner_engine::Started::Ended(step)) => step,
            _ => panic!("expected the end"),
        }),
        r#"{"type":"done","result":[["int",1],["int",0],["int",0],["int",100],["float",1.5],["int",9007199254740993],["int",-123456789012345678901234567890],["float",1e+300],["float",10000000000000000000]]}"#
    );
}

fn nested(levels: usize) -> String {
    format!("{}{}", "[".repeat(levels), "]".repeat(levels))
}

// JavaScript reads the answer whole and the runner refuses an array or object at depth 512 (the
// outermost at depth 0): 512 levels reach the script, 513 raise RuntimeError there.
#[test]
fn deep_answer_is_runtime_error() {
    let _e = engine();
    let code = "try:\n    x = anything()\n    n = 0\n    while x:\n        x = x[0]\n        n += 1\n    result = n\nexcept RuntimeError as e:\n    result = str(e)";
    let (x, _) = start_paused(code, Opts::loose());
    assert_eq!(
        resume(x, 1, ok(&nested(513))).1,
        json!({"type": "done", "result": "the answer is nested deeper than 512 levels"})
    );
    let (x, _) = start_paused(code, Opts::loose());
    assert_eq!(
        resume(x, 1, ok(&nested(512))).1,
        json!({"type": "done", "result": 511})
    );
    let (x, _) = start_paused(code, Opts::loose());
    let deep = format!("{}{}", "{\"a\": [".repeat(5000), "]}".repeat(5000));
    assert_eq!(
        resume(x, 1, ok(&deep)).1,
        json!({"type": "done", "result": "the answer is nested deeper than 512 levels"})
    );
}

/// Answers the first call of `code` (loose stubs) with `answer` and returns the next step.
fn answered(code: &str, answer: &str) -> serde_json::Value {
    let (x, _) = start_paused(code, Opts::loose());
    resume(x, 1, ok(answer)).1
}

const CAUGHT: &str = "try:\n    x = anything()\n    result = [type(x).__name__, len(str(x))]\nexcept RuntimeError as e:\n    result = str(e)";

// Converting decimal digits takes time that grows faster than their number, outside Monty's clock:
// an integer literal of more than 4300 digits in an answer is refused before it is converted, as
// RuntimeError in the script (a ruling: the TypeScript runner converted it, 3 million digits in 19 s).
#[test]
fn an_answer_integer_of_more_than_4300_digits_raises_runtime_error() {
    let _e = engine();
    for answer in [
        "1".repeat(3_000_000),
        format!("[1, {{\"a\": -{}}}]", "9".repeat(3_000_000)),
        "1".repeat(4301),
    ] {
        let (x, _) = start_paused(CAUGHT, Opts::loose());
        let t0 = Instant::now();
        let step = resume(x, 1, ok(&answer)).1;
        assert!(
            t0.elapsed() < Duration::from_millis(100),
            "{:?}",
            t0.elapsed()
        );
        assert_eq!(
            step,
            json!({"type": "done", "result": "the answer has an integer with more than 4300 digits"})
        );
    }
    assert_eq!(
        answered(CAUGHT, &"9".repeat(4300)),
        json!({"type": "done", "result": ["int", 4300]})
    );
    assert_eq!(
        answered(CAUGHT, &format!("-{}", "9".repeat(4300))),
        json!({"type": "done", "result": ["int", 4301]})
    );
}

// The answer reader treats every key as data, also the names serde_json gives its number and
// raw-value markers, which `serde_json::Value` would read as markers. The TypeScript runner handed
// such keys to the script, and so does this. Steps are compared as text: read back into a `Value`
// with `arbitrary_precision` on, the key would turn into a number again.
#[test]
fn marker_keys_in_an_answer_are_plain_keys() {
    let _e = engine();
    let code = "x = anything()\nresult = [type(x).__name__, x]";
    let answered_text = |answer: &str| {
        let (x, _) = start_paused(code, Opts::loose());
        match x.resume(1, ok(answer)) {
            Ok(code_runner_engine::Started::Ended(step)) => text(&step),
            _ => panic!("expected the end"),
        }
    };
    for key in [
        "$serde_json::private::Number",
        "$serde_json::private::RawValue",
    ] {
        let escaped = key.replace('$', "\\u0024").replace("::", "\\u003a:");
        for k in [key.to_owned(), escaped] {
            let top = format!("{{\"{k}\": \"1\"}}");
            assert_eq!(
                answered_text(&top),
                format!(r#"{{"type":"done","result":["dict",{{"{key}":"1"}}]}}"#),
                "{top}"
            );
            let inner = format!("[{{\"a\": {{\"{k}\": [1]}}}}]");
            assert_eq!(
                answered_text(&inner),
                format!(r#"{{"type":"done","result":["list",[{{"a":{{"{key}":[1]}}}}]]}}"#),
                "{inner}"
            );
        }
        // A result with the key leaves as it is.
        let code_runner_engine::Started::Ended(step) = code_runner_engine::start(message(
            &format!("result = {{\"{key}\": \"1\"}}"),
            Opts::default(),
        )) else {
            panic!("expected the end");
        };
        assert_eq!(
            text(&step),
            format!(r#"{{"type":"done","result":{{"{key}":"1"}}}}"#)
        );
    }
}

// Integer literals arrive exact; other numbers as int when integral and within the 64-bit range,
// else as float (checked against the TypeScript runner).
#[test]
fn answer_numbers_as_ts_read_them() {
    let _e = engine();
    let code = "x = anything()\nresult = [[type(v).__name__, repr(v)] for v in x]";
    let step = answered(
        code,
        "[1e16, 1e18, 1e19, 1.5, 9007199254740994, 99999999999999999999, -0, 1E2, 2.0e0, -9.223372036854775808e18, 1e400]",
    );
    assert_eq!(
        step,
        json!({"type": "done", "result": [
            ["int", "10000000000000000"],
            ["int", "1000000000000000000"],
            ["float", "1e+19"],
            ["float", "1.5"],
            ["int", "9007199254740994"],
            ["int", "99999999999999999999"],
            ["int", "0"],
            ["int", "100"],
            ["int", "2"],
            ["int", "-9223372036854775808"],
            ["float", "inf"],
        ]})
    );
}

// JavaScript keeps a lone surrogate in a string; it reaches Python as U+FFFD.
#[test]
fn a_lone_surrogate_in_an_answer_is_a_replacement_character() {
    let _e = engine();
    let code = "x = anything()\nresult = x";
    assert_eq!(
        answered(
            code,
            r#"["\ud800", "a\udc00b", "\ud83d\ude00", {"\udbff": 1}]"#
        ),
        json!({"type": "done", "result": ["\u{fffd}", "a\u{fffd}b", "😀", {"\u{fffd}": 1}]})
    );
}
