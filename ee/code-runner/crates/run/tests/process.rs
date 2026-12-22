// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The run process seen from outside: its lines, its exits, its memory ceiling.
//!
//! Building this test also builds the `code-runner-run` binary, which the service's tests run.

use std::{
    io::{BufRead, BufReader, Write},
    process::{Child, ChildStdin, ChildStdout, Command, Stdio},
};

use code_runner_protocol::line::{FromRun, Layer, Layers};

/// The layers a ready process reports: on Linux the required ones on (Landlock as the kernel has
/// it, `sandbox.rs`), elsewhere none.
fn ready(line: Option<&str>) {
    let line = line.expect("a ready line");
    let Ok(FromRun::Ready(layers)) = FromRun::read(line) else {
        panic!("not ready: {line}");
    };
    if cfg!(target_os = "linux") {
        assert_eq!(
            (layers.no_new_privs, layers.seccomp, layers.rlimits),
            (Layer::On, Layer::On, Layer::On),
            "{line}"
        );
    } else {
        assert_eq!(layers, Layers::OFF, "{line}");
    }
}

struct Run {
    child: Child,
    stdin: ChildStdin,
    stdout: BufReader<ChildStdout>,
}

impl Run {
    fn spawn() -> Self {
        let mut child = Command::new(env!("CARGO_BIN_EXE_code-runner-run"))
            .env_clear()
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()
            .expect("the run process starts");
        let stdin = child.stdin.take().expect("stdin");
        let stdout = BufReader::new(child.stdout.take().expect("stdout"));
        let mut run = Self {
            child,
            stdin,
            stdout,
        };
        ready(run.line().as_deref());
        run
    }

    fn send(&mut self, line: &str) {
        // The process may have gone already: what it did is in its exit.
        let _ = writeln!(self.stdin, "{line}");
        let _ = self.stdin.flush();
    }

    fn line(&mut self) -> Option<String> {
        let mut s = String::new();
        match self.stdout.read_line(&mut s) {
            Ok(0) | Err(_) => None,
            Ok(_) => Some(s.trim_end_matches('\n').to_owned()),
        }
    }

    fn exit(mut self) -> Option<i32> {
        drop(self.stdin);
        self.child.wait().expect("waits").code()
    }
}

fn start(script: &str, memory_bytes: u64) -> String {
    let m = serde_json::json!({
        "protocol": 1,
        "runId": "00000000-0000-4000-8000-000000000001",
        "script": script,
        "stubs": "from typing import Any\ndef f(**kwargs: Any) -> Any: ...\n",
        "functions": ["f"],
        "limits": {"cpuMs": 10000, "memoryBytes": memory_bytes, "idleMs": 130000, "resultBytes": 24000},
    });
    format!(r#"{{"start":{m}}}"#)
}

#[test]
fn a_run_goes_through_a_call_to_its_result_and_exits_0() {
    let mut run = Run::spawn();
    run.send(&start("result = f(x=1) + 1", 64 << 20));
    assert_eq!(
        run.line().as_deref(),
        Some(r#"{"type":"call","seq":1,"function":"f","arguments":{"x":1},"line":1}"#)
    );
    run.send(r#"{"resume":{"seq":1,"outcome":{"ok":true,"value":9007199254740993}}}"#);
    assert_eq!(
        run.line().as_deref(),
        Some(r#"{"type":"done","result":9007199254740994}"#)
    );
    assert_eq!(run.line(), None);
    assert_eq!(run.exit(), Some(0));
}

#[test]
fn close_ends_a_paused_run_with_0() {
    let mut run = Run::spawn();
    run.send(&start("result = f()", 64 << 20));
    assert!(run.line().is_some_and(|l| l.contains(r#""type":"call""#)));
    run.send(r#"{"close":true}"#);
    assert_eq!(run.line(), None);
    assert_eq!(run.exit(), Some(0));
}

#[test]
fn the_end_of_its_input_ends_it_with_0() {
    let run = Run::spawn();
    assert_eq!(run.exit(), Some(0));
}

#[test]
fn a_second_start_or_a_stray_message_ends_it_with_2() {
    for second in [
        start("result = 1", 64 << 20),
        r#"{"resume":{"seq":2,"outcome":{"ok":true,"value":1}}}"#.to_owned(),
        "not a message".to_owned(),
    ] {
        let mut run = Run::spawn();
        run.send(&start("result = f()", 64 << 20));
        assert!(run.line().is_some());
        run.send(&second);
        assert_eq!(run.line(), None, "{second}");
        assert_eq!(run.exit(), Some(2), "{second}");
    }
    let mut run = Run::spawn();
    run.send(r#"{"resume":{"seq":1,"outcome":{"ok":true,"value":1}}}"#);
    assert_eq!(run.line(), None);
    assert_eq!(run.exit(), Some(2));
}

// The allocator's hard ceiling (memoryBytes plus the type checker's headroom) is armed once the
// start is read, before the type check: past it the process exits with 65.
#[test]
fn past_its_memory_ceiling_it_exits_with_65() {
    let mut run = Run::spawn();
    let script = format!("{}result = 1\n", "x = [1, 2, 3]\n".repeat(400_000));
    run.send(&start(&script, 1));
    assert_eq!(run.line(), None);
    assert_eq!(run.exit(), Some(65));
}
