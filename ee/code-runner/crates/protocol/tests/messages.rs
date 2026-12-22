// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Steps and messages as JSON: the TypeScript runner's field names, order and omissions.

use code_runner_protocol::{FailKind, LimitName, Outcome, Resume, StartRun, Step};
use serde_json::{Map, json, value::RawValue};

fn text(step: &Step) -> String {
    serde_json::to_string(step).expect("a step serializes")
}

#[test]
fn steps_are_written_as_the_typescript_runner_wrote_them() {
    let mut arguments = Map::new();
    arguments.insert("t".to_owned(), json!([1, 2]));
    arguments.insert(
        "n".to_owned(),
        serde_json::from_str("9007199254740993").expect("a number"),
    );
    let call = Step::Call {
        seq: 1,
        function: "anything".to_owned(),
        arguments,
        line: 1,
    };
    assert_eq!(
        text(&call),
        r#"{"type":"call","seq":1,"function":"anything","arguments":{"t":[1,2],"n":9007199254740993},"line":1}"#
    );
    let done = Step::Done {
        result: RawValue::from_string("1e+300".to_owned()).expect("JSON"),
    };
    assert_eq!(text(&done), r#"{"type":"done","result":1e+300}"#);
    let failed = |kind, line, limit| Step::Failed {
        kind,
        message: "m".to_owned(),
        line,
        limit,
    };
    assert_eq!(
        text(&failed(FailKind::Runtime, None, None)),
        r#"{"type":"failed","kind":"runtime","message":"m"}"#
    );
    assert_eq!(
        text(&failed(FailKind::Tool, Some(2), None)),
        r#"{"type":"failed","kind":"tool","message":"m","line":2}"#
    );
    assert_eq!(
        text(&failed(FailKind::Limit, None, Some(LimitName::ResultSize))),
        r#"{"type":"failed","kind":"limit","message":"m","limit":"result_size"}"#
    );
    assert_eq!(
        text(&failed(
            FailKind::Limit,
            Some(3),
            Some(LimitName::RunsInProgress)
        )),
        r#"{"type":"failed","kind":"limit","message":"m","line":3,"limit":"runs_in_progress"}"#
    );
}

#[test]
fn messages_read_and_write_the_wire_names() {
    let start = r#"{"protocol":1,"runId":"00000000-0000-4000-8000-000000000000","script":"result = 1","stubs":"","functions":["f"],"limits":{"cpuMs":10000,"memoryBytes":67108864,"idleMs":130000,"resultBytes":24000}}"#;
    let m: StartRun = serde_json::from_str(start).expect("a start");
    assert_eq!(m.limits.memory_bytes, 64 << 20);
    assert_eq!(serde_json::to_string(&m).expect("serializes"), start);

    let ok = r#"{"seq":2,"outcome":{"ok":true,"value":{"id":9007199254740993,"n":null}}}"#;
    let r: Resume = serde_json::from_str(ok).expect("a resume");
    assert!(
        matches!(&r.outcome, Outcome::Ok(v) if v.get() == r#"{"id":9007199254740993,"n":null}"#)
    );
    assert_eq!(serde_json::to_string(&r).expect("serializes"), ok);

    let failed = r#"{"seq":1,"outcome":{"ok":false,"message":"no"}}"#;
    let r: Resume = serde_json::from_str(failed).expect("a resume");
    assert!(matches!(&r.outcome, Outcome::Err(m) if m == "no"));
    assert_eq!(serde_json::to_string(&r).expect("serializes"), failed);

    let null = r#"{"seq":1,"outcome":{"ok":true,"value":null}}"#;
    let r: Resume = serde_json::from_str(null).expect("a null value is a value");
    assert!(matches!(&r.outcome, Outcome::Ok(v) if v.get() == "null"));

    for bad in [
        r#"{"seq":1,"outcome":{"ok":true}}"#,
        r#"{"seq":1,"outcome":{"ok":false,"value":1}}"#,
        r#"{"seq":1,"outcome":{"value":1}}"#,
        r#"{"seq":1,"outcome":{"ok":true,"value":1,"x":2}}"#,
    ] {
        assert!(serde_json::from_str::<Resume>(bad).is_err(), "{bad}");
    }
}

// An answer is kept as its text: serde_json's number marker name is data there, plain or escaped.
// Its raw-value marker name cannot be: serde_json refuses that key (plain or escaped) anywhere in a
// value it keeps as text, so such a resume is refused whole. The TypeScript runner passed the key to
// the script; the protocol check (Task 4) owns this gap.
#[test]
fn an_answer_with_marker_keys_is_kept_as_text_or_refused_whole() {
    let resume = |value: &str| {
        serde_json::from_str::<Resume>(&format!(
            r#"{{"seq":1,"outcome":{{"ok":true,"value":{value}}}}}"#
        ))
    };
    for value in [
        r#"{"$serde_json::private::Number":"1"}"#,
        r#"[{"a":{"\u0024serde_json\u003a:private\u003a:Number":[1]}}]"#,
    ] {
        match resume(value).expect("a resume").outcome {
            Outcome::Ok(raw) => assert_eq!(raw.get(), value),
            Outcome::Err(_) => panic!("expected an answer"),
        }
    }
    for value in [
        r#"{"$serde_json::private::RawValue":"1"}"#,
        r#"[{"a":{"\u0024serde_json\u003a:private\u003a:RawValue":[1]}}]"#,
    ] {
        assert!(resume(value).is_err(), "{value}");
    }
}
