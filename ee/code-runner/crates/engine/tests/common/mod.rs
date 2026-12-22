// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! What the engine's tests share: run messages, the stubs, and one run at a time.
//!
//! Monty's memory limit counts the live bytes of the whole process (`monty-alloc`), so runs in
//! parallel would charge each other: the tests run one script at a time, as the run process does.

use std::sync::{Mutex, MutexGuard};

use code_runner_engine::{Limits, Outcome, Session, StartRun, Started, Step};
use serde_json::{Value, value::RawValue};

/// The allocator that lets Monty measure the memory of a run, as in the run process.
#[global_allocator]
static ALLOC: monty_alloc::LimitedAllocator = monty_alloc::LimitedAllocator;

static ONE_AT_A_TIME: Mutex<()> = Mutex::new(());

/// Holds the engine for one test and sets the baseline Monty's memory limit counts from.
pub fn engine() -> MutexGuard<'static, ()> {
    let guard = ONE_AT_A_TIME
        .lock()
        .unwrap_or_else(std::sync::PoisonError::into_inner);
    monty_alloc::set_hard_limit(None).expect("the limited allocator is installed");
    guard
}

pub fn testdata(name: &str) -> String {
    let path = format!(
        "{}/../../../modules/codemode/domain/typegen/testdata/{name}.golden.pyi",
        env!("CARGO_MANIFEST_DIR")
    );
    std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"))
}

pub fn paging() -> String {
    testdata("paging")
}

pub const PAGING_NAMES: [&str; 2] = ["gitea_list_pull_requests", "gitea_list_pull_requests_all"];

/// Stubs that let a script do what the generated ones forbid, to reach the engine's own checks.
#[allow(dead_code, reason = "not every test crate uses it")]
pub const LOOSE: &str =
    "from typing import Any\ndef anything(*args: Any, **kwargs: Any) -> Any: ...\n";

#[allow(dead_code, reason = "not every test crate uses it")]
pub const LIST: &str = "gitea_list_pull_requests(owner=\"a\", repo=\"b\")";

pub const DEFAULTS: Limits = Limits {
    cpu_ms: 10000,
    memory_bytes: 64 << 20,
    idle_ms: 130_000,
    result_bytes: 24000,
};

pub struct Opts {
    pub stubs: String,
    pub functions: Vec<String>,
    pub limits: Limits,
}

impl Default for Opts {
    fn default() -> Self {
        Self {
            stubs: paging(),
            functions: PAGING_NAMES.iter().map(|s| (*s).to_owned()).collect(),
            limits: DEFAULTS,
        }
    }
}

impl Opts {
    #[allow(dead_code, reason = "not every test crate uses it")]
    pub fn loose() -> Self {
        Self {
            stubs: LOOSE.to_owned(),
            functions: vec!["anything".to_owned()],
            limits: DEFAULTS,
        }
    }

    #[allow(dead_code, reason = "not every test crate uses it")]
    pub fn limits(mut self, f: impl FnOnce(&mut Limits)) -> Self {
        f(&mut self.limits);
        self
    }

    #[allow(dead_code, reason = "not every test crate uses it")]
    pub fn functions(mut self, names: &[&str]) -> Self {
        self.functions = names.iter().map(|s| (*s).to_owned()).collect();
        self
    }
}

pub fn message(script: &str, o: Opts) -> StartRun {
    StartRun {
        protocol: 1,
        run_id: "00000000-0000-4000-8000-000000000000".to_owned(),
        script: script.to_owned(),
        stubs: o.stubs,
        functions: o.functions,
        limits: o.limits,
    }
}

/// The step as the protocol writes it.
pub fn text(step: &Step) -> String {
    serde_json::to_string(step).expect("a step serializes")
}

/// The step as a JSON value, to compare with `json!`.
pub fn value(step: &Step) -> Value {
    serde_json::from_str(&text(step)).expect("a step is JSON")
}

/// Splits a start into the session (when paused) and its step as JSON.
pub fn split(started: Started) -> (Option<Session>, Value) {
    match started {
        Started::Paused(session, step) => (Some(session), value(&step)),
        Started::Ended(step) => (None, value(&step)),
    }
}

/// Starts a script and returns its first step, ending the run if it paused.
#[allow(dead_code, reason = "not every test crate uses it")]
pub fn run(script: &str, o: Opts) -> Value {
    split(code_runner_engine::start(message(script, o))).1
}

/// Starts a script that must pause and returns the session and its call step.
#[allow(dead_code, reason = "not every test crate uses it")]
pub fn start_paused(script: &str, o: Opts) -> (Session, Value) {
    match split(code_runner_engine::start(message(script, o))) {
        (Some(session), step) => (session, step),
        (None, step) => panic!("expected a call, got {step}"),
    }
}

pub fn ok(json: &str) -> Outcome {
    Outcome::Ok(RawValue::from_string(json.to_owned()).expect("valid JSON"))
}

#[allow(dead_code, reason = "not every test crate uses it")]
pub fn err(message: &str) -> Outcome {
    Outcome::Err(message.to_owned())
}

/// Answers the waiting call and returns the next step, with the session if it paused again.
pub fn resume(session: Session, seq: u32, outcome: Outcome) -> (Option<Session>, Value) {
    match session.resume(seq, outcome) {
        Ok(started) => split(started),
        Err((_, e)) => panic!("{e}"),
    }
}

/// The message of a failed step.
#[allow(dead_code, reason = "not every test crate uses it")]
pub fn message_of(step: &Value) -> String {
    assert_eq!(step["type"], "failed", "expected a failure, got {step}");
    step["message"].as_str().expect("a message").to_owned()
}

/// Asserts every field of `want` is in `got` with the same value, as `toMatchObject` does.
#[allow(dead_code, reason = "not every test crate uses it")]
pub fn assert_matches(got: &Value, want: &Value) {
    let (Some(g), Some(w)) = (got.as_object(), want.as_object()) else {
        panic!("expected objects, got {got} and {want}");
    };
    for (k, v) in w {
        assert_eq!(g.get(k), Some(v), "field {k} of {got}, want {want}");
    }
}

/// Measures how far the process's resident memory peaks above where it was while `f` runs.
///
/// Linux only: it resets the peak (`/proc/self/clear_refs`, 5) and reads `VmHWM` against `VmRSS`
/// from `/proc/self/status`. macOS has no peak reset, and its peak is reachable only through
/// `getrusage`, which needs `unsafe` (forbidden here) or a new dependency; there this returns `None`.
#[allow(dead_code, reason = "not every test crate uses it")]
pub fn peak_growth<T>(f: impl FnOnce() -> T) -> (T, Option<u64>) {
    #[cfg(target_os = "linux")]
    {
        fn kib(field: &str) -> Option<u64> {
            let status = std::fs::read_to_string("/proc/self/status").ok()?;
            let line = status.lines().find(|l| l.starts_with(field))?;
            line[field.len()..]
                .trim()
                .trim_end_matches("kB")
                .trim()
                .parse()
                .ok()
        }
        let reset = std::fs::write("/proc/self/clear_refs", "5").is_ok();
        let before = kib("VmRSS:");
        let out = f();
        let peak = kib("VmHWM:");
        let growth = match (reset, before, peak) {
            (true, Some(b), Some(p)) => Some(p.saturating_sub(b) * 1024),
            _ => None,
        };
        (out, growth)
    }
    #[cfg(not(target_os = "linux"))]
    {
        (f(), None)
    }
}
