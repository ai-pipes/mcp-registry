// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Steps and messages as JSON: the TypeScript runner's field names, order and omissions.

use code_runner_protocol::{FailKind, LimitName, StartRun, Step, check};
use serde_json::{Map, json};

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
        result: serde_json::from_str("1e+300").expect("JSON"),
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
fn a_start_writes_the_wire_names() {
    let start = r#"{"protocol":1,"runId":"00000000-0000-4000-8000-000000000000","script":"result = 1","stubs":"","functions":["f"],"limits":{"cpuMs":10000,"memoryBytes":67108864,"idleMs":130000,"resultBytes":24000}}"#;
    let m: StartRun = check::parse_start(start.as_bytes()).expect("a start");
    assert_eq!(m.limits.memory_bytes, 64 << 20);
    assert_eq!(serde_json::to_string(&m).expect("serializes"), start);
}
