// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The engine on the real Monty: steps, host answers, errors and results as the protocol has them.
//! A port of the TypeScript runner's `src/engine.test.ts`, with its expectations unchanged.

use std::time::{Duration, Instant};

use super::common::{
    self, LIST, Opts, assert_matches, engine, err, message, message_of, ok, resume, run,
    start_paused,
};
use serde_json::json;

// steps

#[test]
fn ends_with_the_result() {
    let _e = engine();
    assert_eq!(
        run("result = 1+1", Opts::default()),
        json!({"type": "done", "result": 2})
    );
}

#[test]
fn pauses_at_a_host_call_and_goes_on_with_its_value() {
    let _e = engine();
    let (x, first) = start_paused(&format!("result = {LIST}"), Opts::default());
    assert_eq!(
        first,
        json!({
            "type": "call",
            "seq": 1,
            "function": "gitea_list_pull_requests",
            "arguments": {"owner": "a", "repo": "b"},
            "line": 1,
        })
    );
    assert_eq!(
        resume(x, 1, ok("[]")).1,
        json!({"type": "done", "result": []})
    );
}

#[test]
fn numbers_the_calls_and_finds_their_lines_by_utf8_offset() {
    let _e = engine();
    let code = format!(
        "s = \"é€😀\"\nn = len({LIST})\nresult = n + len(gitea_list_pull_requests_all(owner=\"c\", repo=\"d\"))"
    );
    let (x, first) = start_paused(&code, Opts::default());
    assert_matches(&first, &json!({"type": "call", "seq": 1, "line": 2}));
    let (x, second) = resume(x, 1, ok(r#"[{"number": 1, "title": "t"}]"#));
    assert_matches(
        &second,
        &json!({
            "type": "call",
            "seq": 2,
            "function": "gitea_list_pull_requests_all",
            "arguments": {"owner": "c", "repo": "d"},
            "line": 3,
        }),
    );
    let x = x.expect("the run waits for call 2");
    assert_eq!(
        resume(x, 2, ok("[]")).1,
        json!({"type": "done", "result": 1})
    );
}

// The TypeScript test also resumes after a cancel; here a cancelled run is a dropped Session, so
// the compiler refuses that resume. A resume for another call leaves the run waiting.
#[test]
fn refuses_a_resume_for_a_call_that_is_not_waiting() {
    let _e = engine();
    let (x, _) = start_paused(&format!("result = {LIST}"), Opts::default());
    assert_eq!(x.seq(), 1);
    let Err((x, e)) = x.resume(2, ok("[]")) else {
        panic!("call 2 is not waiting");
    };
    assert_eq!(e.to_string(), "call 2 is not waiting for an answer");
    assert_eq!(
        resume(x, 1, ok("[]")).1,
        json!({"type": "done", "result": []})
    );
}

#[test]
fn answers_a_name_the_script_may_not_call_with_name_error() {
    let _e = engine();
    let step = run(
        &format!("result = {LIST}"),
        Opts::default().functions(&["gitea_list_pull_requests_all"]),
    );
    assert_matches(
        &step,
        &json!({"type": "failed", "kind": "runtime", "line": 1}),
    );
    assert!(message_of(&step).starts_with("NameError: "), "{step}");
}

// host failures

/// The failure of a run whose tool call failed with 'upstream said no'.
fn failed_case(kind: &str, line: u32) -> serde_json::Value {
    if kind == "tool" {
        json!({"type": "failed", "kind": kind, "message": "upstream said no", "line": line})
    } else {
        json!({"type": "failed", "kind": kind, "message": "RuntimeError: upstream said no", "line": line})
    }
}

#[test]
fn an_error_reaches_the_script_as_runtime_error_and_a_type_error_as_type_error() {
    let _e = engine();
    let code = format!(
        "try:\n    {LIST}\n    result = \"none\"\nexcept RuntimeError as e:\n    result = \"RuntimeError: \" + str(e)"
    );
    let (x, _) = start_paused(&code, Opts::default());
    assert_eq!(
        resume(x, 1, err("boom")).1,
        json!({"type": "done", "result": "RuntimeError: boom"})
    );
    let step = run(
        "try:\n    anything(1)\n    result = \"none\"\nexcept TypeError as e:\n    result = \"TypeError\"",
        Opts::loose(),
    );
    assert_eq!(step, json!({"type": "done", "result": "TypeError"}));
}

#[test]
fn an_error_the_script_does_not_catch_ends_the_run_as_a_tool_failure() {
    let _e = engine();
    let (x, _) = start_paused(&format!("a = 1\nresult = {LIST}"), Opts::default());
    assert_eq!(
        resume(x, 1, err("upstream said no")).1,
        json!({"type": "failed", "kind": "tool", "message": "upstream said no", "line": 2})
    );
}

#[test]
fn an_error_the_script_catches_lets_it_finish() {
    let _e = engine();
    let code = format!("try:\n    result = {LIST}\nexcept RuntimeError as e:\n    result = str(e)");
    let (x, _) = start_paused(&code, Opts::default());
    assert_eq!(
        resume(x, 1, err("upstream said no")).1,
        json!({"type": "done", "result": "upstream said no"})
    );
}

/// Runs code whose tool calls all fail with 'upstream said no' and returns how it ends.
fn after_failures(code: &str) -> serde_json::Value {
    let (x, _) = start_paused(code, Opts::default());
    match resume(x, 1, err("upstream said no")) {
        (Some(x), _) => resume(x, 2, err("upstream said no")).1,
        (None, step) => step,
    }
}

// Only the error a failed answer raised is a tool failure (design 8: the uncaught error is the one
// the last resume carried). One the script raises itself after catching it is its own, whatever
// its class or message.
#[test]
fn a_raise_after_a_tool_failure_is_a_runtime_failure() {
    let _e = engine();
    for (raise, text) in [
        ("raise ValueError(str(e))", "ValueError: upstream said no"),
        (
            "raise ValueError(\"upstream said no\")",
            "ValueError: upstream said no",
        ),
        (
            "raise RuntimeError(str(e))",
            "RuntimeError: upstream said no",
        ),
        (
            "raise RuntimeError(\"upstream said no\") from e",
            "RuntimeError: upstream said no",
        ),
        (
            "raise RuntimeError(str(e)) from None",
            "RuntimeError: upstream said no",
        ),
        (
            "x = 1; raise RuntimeError(str(e))",
            "RuntimeError: upstream said no",
        ),
        (
            "x = \"é😀\"; raise RuntimeError(str(e))",
            "RuntimeError: upstream said no",
        ),
    ] {
        let code = format!("try:\n    {LIST}\nexcept RuntimeError as e:\n    {raise}\nresult = 1");
        assert_eq!(
            after_failures(&code),
            json!({"type": "failed", "kind": "runtime", "message": text, "line": 4}),
            "{raise}"
        );
    }
}

// Monty reports a bare raise at its except clause.
#[test]
fn a_tool_failure_ended_by_a_raise_of_it_is_a_tool_failure() {
    let _e = engine();
    for (raise, line) in [("raise", 5), ("raise e", 6), ("g()", 6)] {
        let code = format!(
            "def g():\n    return {LIST}\ntry:\n    {LIST}\nexcept RuntimeError as e:\n    {raise}\nresult = 1"
        );
        assert_eq!(after_failures(&code), failed_case("tool", line), "{raise}");
    }
}

// The class goes by the source of the innermost frame (Monty keeps no chain of causes).
#[test]
fn the_class_goes_by_the_source_of_the_innermost_frame() {
    let _e = engine();
    let cases = [
        // The failed call is inside the raise's argument: its error never reached the raise.
        (
            "a tool call in the argument of a raise",
            format!("def f():\n    return {LIST}\nraise ValueError(f())\nresult = 1"),
            failed_case("tool", 2),
        ),
        (
            "a tool call in the argument of a raise, directly",
            format!("raise ValueError({LIST})\nresult = 1"),
            failed_case("tool", 1),
        ),
        (
            "a string with \" raise \" before the call",
            format!("result = [\" raise \", {LIST}]"),
            failed_case("tool", 1),
        ),
        (
            "a comment ending in raise above the call",
            format!("# then raise\nresult = {LIST}"),
            failed_case("tool", 2),
        ),
        (
            "a raise over two lines",
            format!(
                "try:\n    {LIST}\nexcept RuntimeError as e:\n    raise RuntimeError(\n        str(e))\nresult = 1"
            ),
            failed_case("runtime", 4),
        ),
        (
            "a raise continued on the next line",
            format!(
                "try:\n    {LIST}\nexcept RuntimeError as e:\n    raise (\n        RuntimeError(str(e)))\nresult = 1"
            ),
            failed_case("runtime", 5),
        ),
        (
            "the caught error raised again with from None",
            format!(
                "try:\n    {LIST}\nexcept RuntimeError as e:\n    raise e from None\nresult = 1"
            ),
            failed_case("tool", 4),
        ),
        // Known misclassification: an error made earlier and raised by name reads as the caught
        // one raised again.
        (
            "a new error raised by name",
            format!(
                "try:\n    {LIST}\nexcept RuntimeError as e:\n    err = RuntimeError(str(e)); raise err\nresult = 1"
            ),
            failed_case("tool", 4),
        ),
    ];
    for (name, code, want) in cases {
        assert_eq!(after_failures(&code), want, "{name}");
    }
}

#[test]
fn a_runtime_error_the_script_raises_itself_is_a_runtime_failure() {
    let _e = engine();
    assert_eq!(
        run("raise RuntimeError(\"mine\")", Opts::default()),
        json!({"type": "failed", "kind": "runtime", "message": "RuntimeError: mine", "line": 1})
    );
}

// arguments that do not reach the host

#[test]
fn positional_arguments_raise_type_error_in_the_script() {
    let _e = engine();
    let step = run("result = anything(1)", Opts::loose());
    assert_matches(
        &step,
        &json!({"type": "failed", "kind": "runtime", "line": 1}),
    );
    let m = message_of(&step);
    assert!(m.starts_with("TypeError: ") && m.contains("keyword"), "{m}");
}

#[test]
fn a_value_that_is_not_json_raises_type_error_in_the_script() {
    let _e = engine();
    let step = run("result = anything(x={1, 2})", Opts::loose());
    assert_matches(&step, &json!({"type": "failed", "kind": "runtime"}));
    assert_eq!(
        message_of(&step),
        "TypeError: anything() argument x is not JSON: set"
    );
}

#[test]
fn a_tuple_and_a_big_integer_go_as_json() {
    let _e = engine();
    let started = code_runner_engine::start(message(
        "result = anything(t=(1, 2), n=9007199254740993)",
        Opts::loose(),
    ));
    let code_runner_engine::Started::Paused(_, step) = started else {
        panic!("expected a call");
    };
    assert_eq!(
        common::text(&step),
        r#"{"type":"call","seq":1,"function":"anything","arguments":{"t":[1,2],"n":9007199254740993},"line":1}"#
    );
}

// scripts refused before they run

#[test]
fn a_syntax_error() {
    let _e = engine();
    let step = run("a = 1\nif a\n    result = 2", Opts::default());
    assert_matches(
        &step,
        &json!({"type": "failed", "kind": "syntax", "line": 2}),
    );
    let m = message_of(&step);
    let rest = m
        .strip_prefix("main.py:2:")
        .unwrap_or_else(|| panic!("{m}"));
    let digits = rest.chars().take_while(char::is_ascii_digit).count();
    assert!(digits > 0 && rest[digits..].starts_with(": "), "{m}");
}

#[test]
fn a_syntax_error_at_the_end_points_into_the_script() {
    let _e = engine();
    assert_matches(
        &run(&format!("x = {LIST}\nresult = (1 +"), Opts::default()),
        &json!({"type": "failed", "kind": "syntax", "line": 2}),
    );
}

#[test]
fn a_type_error() {
    let _e = engine();
    let step = run(
        &format!("prs = {LIST}\nresult = [p[\"merged_by_login\"] for p in prs]"),
        Opts::default(),
    );
    assert_matches(&step, &json!({"type": "failed", "kind": "type", "line": 2}));
    let m = message_of(&step);
    assert!(
        m.starts_with("main.py:2:") && m.contains("merged_by_login"),
        "{m}"
    );
}

#[test]
fn no_result() {
    let _e = engine();
    assert_eq!(
        run("x = 1", Opts::default()),
        json!({"type": "failed", "kind": "runtime", "message": "The script must assign its answer to result, as in: result = {...}"})
    );
}

#[test]
fn no_result_on_a_path_the_checker_cannot_see() {
    let _e = engine();
    assert_eq!(
        run("x = 1\nif x > 1:\n    result = 2", Opts::default()),
        json!({"type": "failed", "kind": "runtime", "message": "The script must assign its answer to result, as in: result = {...}"})
    );
}

// limits

#[test]
fn cpu_time() {
    let _e = engine();
    let t0 = Instant::now();
    let step = run(
        "while True:\n    pass",
        Opts::default().limits(|l| l.cpu_ms = 300),
    );
    assert!(
        t0.elapsed() < Duration::from_millis(2000),
        "{:?}",
        t0.elapsed()
    );
    assert_matches(
        &step,
        &json!({"type": "failed", "kind": "limit", "limit": "cpu_time"}),
    );
}

#[test]
fn cpu_time_is_not_spent_while_the_host_answers() {
    let _e = engine();
    let (x, _) = start_paused(
        &format!("result = {LIST}"),
        Opts::default().limits(|l| l.cpu_ms = 300),
    );
    std::thread::sleep(Duration::from_millis(500));
    assert_eq!(
        resume(x, 1, ok("[]")).1,
        json!({"type": "done", "result": []})
    );
}

#[test]
fn memory() {
    let _e = engine();
    let step = run(
        "x = []\nwhile True:\n    x.append(\"a\" * 1000000)",
        Opts::default().limits(|l| l.memory_bytes = 16 << 20),
    );
    assert_matches(
        &step,
        &json!({"type": "failed", "kind": "limit", "limit": "memory"}),
    );
}

#[test]
fn deep_recursion_is_a_runtime_error() {
    let _e = engine();
    let step = run(
        "def f(n):\n    return 0 if n == 0 else f(n - 1)\nresult = f(10000)",
        Opts::default(),
    );
    assert_matches(
        &step,
        &json!({"type": "failed", "kind": "runtime", "line": 2}),
    );
    assert!(message_of(&step).starts_with("RecursionError: "), "{step}");
}

#[test]
fn result_size() {
    let _e = engine();
    assert_matches(
        &run("result = \"x\" * 30000", Opts::default()),
        &json!({"type": "failed", "kind": "limit", "limit": "result_size"}),
    );
}

#[test]
fn a_long_message_is_cut_to_2000_characters() {
    let _e = engine();
    let step = run("raise ValueError(\"é\" * 5000)", Opts::default());
    assert_eq!(message_of(&step).chars().count(), 2000);
}

// results as JSON

#[test]
fn a_tuple_is_an_array() {
    let _e = engine();
    assert_eq!(
        run("result = (1, 2)", Opts::default()),
        json!({"type": "done", "result": [1, 2]})
    );
}

#[test]
fn a_dict_with_string_keys_is_an_object() {
    let _e = engine();
    assert_eq!(
        run(
            "result = {\"a\": (1, None), \"__proto__\": True}",
            Opts::default()
        ),
        json!({"type": "done", "result": {"a": [1, null], "__proto__": true}})
    );
}

#[test]
fn a_big_integer_keeps_its_digits() {
    let _e = engine();
    let step = code_runner_engine::start(message("result = 9007199254740993", Opts::default()));
    let code_runner_engine::Started::Ended(step) = step else {
        panic!("expected the end");
    };
    assert_eq!(
        common::text(&step),
        r#"{"type":"done","result":9007199254740993}"#
    );
}

#[test]
fn values_that_are_not_json() {
    let _e = engine();
    for (value, type_name) in [
        ("{1, 2}", "set"),
        ("b\"ab\"", "bytes"),
        ("float(\"nan\")", "float"),
        ("float(\"inf\")", "float"),
        ("{1: 2}", "dict with int keys"),
        ("1j", "complex"),
    ] {
        assert_eq!(
            run(&format!("result = {value}"), Opts::default()),
            json!({"type": "failed", "kind": "runtime", "message": format!("result is not JSON: {type_name}")}),
            "{value}"
        );
    }
}

// tool answers

/// Objects shaped as Monty's markers of Python values.
const MARKERS: [(&str, &str); 3] = [
    ("Exception", r#""excType": "ValueError", "message": "m""#),
    ("BuiltinFunction", r#""name": "len""#),
    ("NoSuchMarker", ""),
];

fn marker(name: &str, fields: &str) -> String {
    let sep = if fields.is_empty() { "" } else { ", " };
    format!(r#"{{"__monty_type__": "{name}"{sep}{fields}"#)
}

#[test]
fn an_object_marked_as_a_monty_value_stays_a_dict() {
    let _e = engine();
    for (name, fields) in MARKERS {
        let m = marker(name, fields);
        let code = [
            "x = anything()",
            "y = x[0][\"inner\"]",
            "result = [type(x[0]) is dict, x[0][\"__monty_type__\"], type(y) is dict, y[\"__monty_type__\"]]",
        ]
        .join("\n");
        let (x, _) = start_paused(&code, Opts::loose());
        let answer = format!(r#"[{m}, "inner": {m}}}}}]"#);
        assert_eq!(
            resume(x, 1, ok(&answer)).1,
            json!({"type": "done", "result": [true, name, true, name]}),
            "{name}"
        );
    }
}

#[test]
fn a_top_level_object_marked_as_a_monty_value_stays_a_dict() {
    let _e = engine();
    for (name, fields) in MARKERS {
        let code = "x = anything()\nresult = [type(x) is dict, x[\"__monty_type__\"]]";
        let (x, _) = start_paused(code, Opts::loose());
        let answer = format!("{}}}", marker(name, fields));
        assert_eq!(
            resume(x, 1, ok(&answer)).1,
            json!({"type": "done", "result": [true, name]}),
            "{name}"
        );
    }
}
