// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The checks of the two messages the gateway sends, with the TypeScript runner's 400 texts.
//!
//! A message is checked as `protocol.schema.json` says and as the TypeScript runner's generated
//! parsers did: an object's required properties in their declared order, each checked as it comes,
//! then its unknown properties (in JavaScript's key order); the first issue found is the answer,
//! `invalid message: <pointer>: <what>`, each pointer segment cut to 64 characters. A text never
//! holds a value of the message. Numbers are checked as JavaScript saw them, as doubles: `1.0` is
//! the integer 1, `2^53 + 1` is no safe integer, `1e400` is no JSON value.

use crate::{
    messages::{FailKind, Limits, Outcome, Resume, StartRun},
    tree::{Node, Tree, array_index},
};

/// The most functions a start may name.
pub const MAX_FUNCTIONS: usize = 1000;
/// The ceilings of a start's limits: the highest value a gateway may set, whatever it is configured
/// with (design 9 has the defaults, which are lower). They bound what one run may hold of a worker,
/// should the token leak or the gateway err. cpuMs matches the run process's RLIMIT_CPU of 60 s.
pub const CEILING_CPU_MS: u32 = 60_000;
/// The ceiling of idleMs.
pub const CEILING_IDLE_MS: u32 = 600_000;
/// The ceiling of memoryBytes: 256 MiB.
pub const CEILING_MEMORY_BYTES: u32 = 256 << 20;
/// The ceiling of resultBytes.
pub const CEILING_RESULT_BYTES: u32 = 100_000;
/// The highest seq of a call.
pub const MAX_SEQ: u32 = 1000;
/// The longest failure message, in characters.
pub const MAX_MESSAGE: usize = 2000;
/// A run id: a UUID in lowercase hex.
pub const RUN_ID_PATTERN: &str = "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$";
/// A function name: an identifier.
pub const FUNCTION_PATTERN: &str = "^[A-Za-z_][A-Za-z0-9_]*$";
/// The longest function name a start or a call step may name, in bytes (the name is ASCII).
pub const MAX_FUNCTION_NAME: usize = 128;

/// The largest integer a double holds exactly with its neighbours: `Number.MAX_SAFE_INTEGER`.
const MAX_SAFE_INTEGER: f64 = 9_007_199_254_740_991.0;
/// A pointer segment longer than this is cut, as names in it come from the request.
const MAX_SEGMENT: usize = 64;

/// Why a body is refused: the text of the 400 answer.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Invalid {
    pub text: String,
}

/// Where a message breaks the schema and what was expected there.
#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) struct Issue {
    at: String,
    what: String,
}

impl std::fmt::Display for Issue {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}: {}", self.at, self.what)
    }
}

impl Issue {
    fn expected(at: &str, what: impl Into<String>) -> Self {
        Self {
            at: if at.is_empty() {
                "(root)".to_owned()
            } else {
                at.to_owned()
            },
            what: format!("expected {}", what.into()),
        }
    }

    /// The text of the 400: the issue with each pointer segment cut to 64 characters.
    pub(crate) fn invalid(&self) -> Invalid {
        let cut: Vec<String> = self
            .at
            .split('/')
            .map(|s| {
                if s.chars().count() > MAX_SEGMENT {
                    let mut c: String = s.chars().take(MAX_SEGMENT).collect();
                    c.push('…');
                    c
                } else {
                    s.to_owned()
                }
            })
            .collect();
        Invalid {
            text: format!("invalid message: {}: {}", cut.join("/"), self.what),
        }
    }
}

/// A body as text: invalid UTF-8 becomes U+FFFD, as Node decoded it.
fn text(body: &[u8]) -> std::borrow::Cow<'_, str> {
    String::from_utf8_lossy(body)
}

fn not_json() -> Invalid {
    Invalid {
        text: "the body is not JSON".to_owned(),
    }
}

/// Reads and checks the body of `POST /v1/runs`.
pub fn parse_start(body: &[u8]) -> Result<StartRun, Invalid> {
    let text = text(body);
    let tree = Tree::parse(&text).ok_or_else(not_json)?;
    start_at(&tree, tree.root(), "").map_err(|i| i.invalid())
}

/// Reads and checks the body of `POST /v1/runs/{runId}/resume`. The answer of an ok outcome is
/// kept as its text, checked to be one JSON value with finite numbers.
pub fn parse_resume(body: &[u8]) -> Result<Resume, Invalid> {
    let text = text(body);
    let tree = Tree::parse(&text).ok_or_else(not_json)?;
    resume_at(&tree, tree.root(), "").map_err(|i| i.invalid())
}

/// What the runner needs to know of a step: whether it waits, and how a run ended.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum StepKind {
    Call { seq: u32 },
    Done,
    Failed(FailKind),
}

/// Checks a step against the schema (as the TypeScript runner checked what its run hosts sent);
/// the issue text when it breaks it.
pub fn parse_step(text: &str) -> Result<StepKind, String> {
    let tree = Tree::parse(text).ok_or_else(|| "the step is not JSON".to_owned())?;
    step_at(&tree, tree.root()).map_err(|i| i.to_string())
}

/// A JSON pointer one step further (RFC 6901).
fn pointer(at: &str, name: &str) -> String {
    format!("{at}/{}", name.replace('~', "~0").replace('/', "~1"))
}

/// The members of object node `i`, checked in the declared order of `props` (a missing required one
/// is the issue), then its unknown members in JavaScript's key order. `check` sees each member
/// present, with its pointer.
fn object(
    tree: &Tree<'_>,
    i: usize,
    at: &str,
    props: &[(&str, bool)],
    mut check: impl FnMut(&str, usize, &str) -> Result<(), Issue>,
) -> Result<(), Issue> {
    let Node::Object(entries) = tree.node(i) else {
        return Err(Issue::expected(at, "an object"));
    };
    for &(name, required) in props {
        let here = pointer(at, name);
        match tree.get(i, name) {
            Some(v) => check(name, v, &here)?,
            None if required => {
                return Err(Issue {
                    at: here,
                    what: "missing".to_owned(),
                });
            }
            None => {}
        }
    }
    let mut unknown: Vec<(Option<u32>, usize, &str)> = entries
        .iter()
        .enumerate()
        .filter(|(_, (k, _))| !props.iter().any(|(name, _)| name == k))
        .map(|(n, (k, _))| (array_index(k), n, k.as_str()))
        .collect();
    unknown.sort_by_key(|&(index, n, _)| (index.is_none(), index, n));
    match unknown.first() {
        Some((_, _, k)) => Err(Issue {
            at: pointer(at, k),
            what: "not allowed".to_owned(),
        }),
        None => Ok(()),
    }
}

/// A safe integer within `[min, max]`; `what` names the range.
fn integer(
    tree: &Tree<'_>,
    i: usize,
    at: &str,
    min: f64,
    max: f64,
    what: &str,
) -> Result<f64, Issue> {
    match tree.node(i) {
        Node::Number(x)
            if x.is_finite()
                && x.trunc() == *x
                && x.abs() <= MAX_SAFE_INTEGER
                && *x >= min
                && *x <= max =>
        {
            Ok(*x)
        }
        _ => Err(Issue::expected(at, what)),
    }
}

/// A limit: an integer from 1 to its ceiling.
fn limit(tree: &Tree<'_>, i: usize, at: &str, ceiling: u32) -> Result<u32, Issue> {
    let what = format!("an integer from 1 to {ceiling}");
    // Within 1..=ceiling, so the cast is exact.
    integer(tree, i, at, 1.0, f64::from(ceiling), &what).map(|x| x as u32)
}

fn string(
    tree: &Tree<'_>,
    i: usize,
    at: &str,
    what: &str,
    ok: impl Fn(&str) -> bool,
) -> Result<String, Issue> {
    match tree.node(i) {
        Node::String(s) if ok(s) => Ok(s.clone()),
        _ => Err(Issue::expected(at, what)),
    }
}

/// `literal(...)` of the TypeScript runner: one of the values, written as JSON.
fn literal(at: &str, values: &[&str]) -> Issue {
    let all: Vec<String> = values.iter().map(|v| format!("\"{v}\"")).collect();
    Issue::expected(at, format!("one of {}", all.join(", ")))
}

fn is_run_id(s: &str) -> bool {
    s.len() == 36
        && s.bytes().enumerate().all(|(n, b)| {
            if matches!(n, 8 | 13 | 18 | 23) {
                b == b'-'
            } else {
                b.is_ascii_digit() || (b'a'..=b'f').contains(&b)
            }
        })
}

/// An identifier of at most `MAX_FUNCTION_NAME` bytes.
fn is_bounded_function_name(s: &str) -> bool {
    let mut bytes = s.bytes();
    s.len() <= MAX_FUNCTION_NAME
        && bytes
            .next()
            .is_some_and(|b| b.is_ascii_alphabetic() || b == b'_')
        && bytes.all(|b| b.is_ascii_alphanumeric() || b == b'_')
}

pub(crate) fn start_at(tree: &Tree<'_>, i: usize, at: &str) -> Result<StartRun, Issue> {
    let mut run_id = String::new();
    let mut script = String::new();
    let mut stubs = String::new();
    let mut functions = Vec::new();
    let mut limits = Limits {
        cpu_ms: 0,
        memory_bytes: 0,
        idle_ms: 0,
        result_bytes: 0,
    };
    let props = [
        ("protocol", true),
        ("runId", true),
        ("script", true),
        ("stubs", true),
        ("functions", true),
        ("limits", true),
    ];
    object(tree, i, at, &props, |name, v, here| {
        match name {
            "protocol" => match tree.node(v) {
                Node::Number(x) if *x == 1.0 => {}
                _ => return Err(Issue::expected(here, "1")),
            },
            "runId" => {
                let what = format!("a string matching {RUN_ID_PATTERN}");
                run_id = string(tree, v, here, &what, is_run_id)?;
            }
            "script" => script = string(tree, v, here, "a string", |_| true)?,
            "stubs" => stubs = string(tree, v, here, "a string", |_| true)?,
            "functions" => functions = function_names(tree, v, here)?,
            _ => limits = limits_at(tree, v, here)?,
        }
        Ok(())
    })?;
    Ok(StartRun {
        protocol: 1,
        run_id,
        script,
        stubs,
        functions,
        limits,
    })
}

fn function_names(tree: &Tree<'_>, i: usize, at: &str) -> Result<Vec<String>, Issue> {
    match tree.node(i) {
        Node::Array(items) if items.len() <= MAX_FUNCTIONS => {
            let what = format!(
                "a string of at most {MAX_FUNCTION_NAME} characters matching {FUNCTION_PATTERN}"
            );
            items
                .iter()
                .enumerate()
                .map(|(n, &v)| {
                    string(
                        tree,
                        v,
                        &pointer(at, &n.to_string()),
                        &what,
                        is_bounded_function_name,
                    )
                })
                .collect()
        }
        _ => Err(Issue::expected(
            at,
            format!("an array of at most {MAX_FUNCTIONS} items"),
        )),
    }
}

fn limits_at(tree: &Tree<'_>, i: usize, at: &str) -> Result<Limits, Issue> {
    let mut limits = Limits {
        cpu_ms: 0,
        memory_bytes: 0,
        idle_ms: 0,
        result_bytes: 0,
    };
    let props = [
        ("cpuMs", true),
        ("memoryBytes", true),
        ("idleMs", true),
        ("resultBytes", true),
    ];
    object(tree, i, at, &props, |name, v, here| {
        match name {
            "cpuMs" => limits.cpu_ms = limit(tree, v, here, CEILING_CPU_MS)?,
            "memoryBytes" => {
                limits.memory_bytes = u64::from(limit(tree, v, here, CEILING_MEMORY_BYTES)?);
            }
            "idleMs" => limits.idle_ms = limit(tree, v, here, CEILING_IDLE_MS)?,
            _ => limits.result_bytes = u64::from(limit(tree, v, here, CEILING_RESULT_BYTES)?),
        }
        Ok(())
    })?;
    Ok(limits)
}

/// The value of a union's tag, as the TypeScript runner picked a variant: a string, or a boolean
/// as `true` or `false`.
fn tag<'t>(tree: &'t Tree<'_>, i: usize, name: &str) -> Option<&'t str> {
    match tree.node(tree.get(i, name)?) {
        Node::String(s) => Some(s),
        Node::Bool(true) => Some("true"),
        Node::Bool(false) => Some("false"),
        _ => None,
    }
}

fn seq(tree: &Tree<'_>, i: usize, at: &str) -> Result<u32, Issue> {
    let what = format!("an integer from 1 to {MAX_SEQ}");
    // Within 1..=1000, so the cast is exact.
    integer(tree, i, at, 1.0, f64::from(MAX_SEQ), &what).map(|x| x as u32)
}

fn message(tree: &Tree<'_>, i: usize, at: &str) -> Result<String, Issue> {
    let what = format!("a string of at most {MAX_MESSAGE} characters");
    string(tree, i, at, &what, |s| s.chars().count() <= MAX_MESSAGE)
}

/// The most digits of an integer the engine writes (Python's limit of `int` to `str`).
const MAX_DIGITS: usize = 4300;

/// Any JSON value with finite numbers (an answer: `1e400` and its 401 digits are refused).
fn json_value(tree: &Tree<'_>, i: usize, at: &str) -> Result<(), Issue> {
    finite_value(tree, i, at, 0)
}

/// A value the engine wrote: finite numbers, or integers of up to `MAX_DIGITS` digits, which the
/// engine writes exactly however far past a double's range they are.
fn engine_value(tree: &Tree<'_>, i: usize, at: &str) -> Result<(), Issue> {
    finite_value(tree, i, at, MAX_DIGITS)
}

fn finite_value(tree: &Tree<'_>, i: usize, at: &str, integers: usize) -> Result<(), Issue> {
    if tree.finite(i, integers) {
        Ok(())
    } else {
        Err(Issue::expected(at, "a JSON value"))
    }
}

pub(crate) fn resume_at(tree: &Tree<'_>, i: usize, at: &str) -> Result<Resume, Issue> {
    let mut number = 0;
    let mut outcome = Outcome::Err(String::new());
    object(
        tree,
        i,
        at,
        &[("seq", true), ("outcome", true)],
        |name, v, here| {
            match name {
                "seq" => number = seq(tree, v, here)?,
                _ => outcome = outcome_at(tree, v, here)?,
            }
            Ok(())
        },
    )?;
    Ok(Resume {
        seq: number,
        outcome,
    })
}

fn outcome_at(tree: &Tree<'_>, i: usize, at: &str) -> Result<Outcome, Issue> {
    if !matches!(tree.node(i), Node::Object(_)) {
        return Err(Issue::expected(at, "an object"));
    }
    match tag(tree, i, "ok") {
        Some("true") => {
            let mut value = String::new();
            object(
                tree,
                i,
                at,
                &[("ok", true), ("value", true)],
                |name, v, here| {
                    match name {
                        "ok" if matches!(tree.node(v), Node::Bool(true)) => {}
                        "ok" => return Err(Issue::expected(here, "true")),
                        _ => {
                            json_value(tree, v, here)?;
                            // Line breaks lie only between tokens (a string holds them escaped):
                            // spaces keep the value, on one line.
                            value = tree.source(v).replace(['\n', '\r'], " ");
                        }
                    }
                    Ok(())
                },
            )?;
            Ok(Outcome::Ok(value))
        }
        Some("false") => {
            let mut text = String::new();
            object(
                tree,
                i,
                at,
                &[("ok", true), ("message", true)],
                |name, v, here| {
                    match name {
                        "ok" if matches!(tree.node(v), Node::Bool(false)) => {}
                        "ok" => return Err(Issue::expected(here, "false")),
                        _ => text = message(tree, v, here)?,
                    }
                    Ok(())
                },
            )?;
            Ok(Outcome::Err(text))
        }
        _ => Err(Issue::expected(&pointer(at, "ok"), "one of true, false")),
    }
}

const FAIL_KINDS: [(&str, FailKind); 5] = [
    ("syntax", FailKind::Syntax),
    ("type", FailKind::Type),
    ("runtime", FailKind::Runtime),
    ("tool", FailKind::Tool),
    ("limit", FailKind::Limit),
];

const LIMIT_NAMES: [&str; 7] = [
    "run_time",
    "cpu_time",
    "memory",
    "calls",
    "answer_size",
    "result_size",
    "runs_in_progress",
];

pub(crate) fn step_at(tree: &Tree<'_>, i: usize) -> Result<StepKind, Issue> {
    let at = "";
    if !matches!(tree.node(i), Node::Object(_)) {
        return Err(Issue::expected(at, "an object"));
    }
    let literal_type = |v: usize, here: &str, want: &str| match tree.node(v) {
        Node::String(s) if s == want => Ok(()),
        _ => Err(Issue::expected(here, format!("\"{want}\""))),
    };
    match tag(tree, i, "type") {
        Some("call") => {
            let mut kind = StepKind::Done;
            let props = [
                ("type", true),
                ("seq", true),
                ("function", true),
                ("arguments", true),
                ("line", true),
            ];
            object(tree, i, at, &props, |name, v, here| match name {
                "type" => literal_type(v, here, "call"),
                "seq" => {
                    kind = StepKind::Call {
                        seq: seq(tree, v, here)?,
                    };
                    Ok(())
                }
                "function" => {
                    let what = format!(
                        "a string of at most {MAX_FUNCTION_NAME} characters matching {FUNCTION_PATTERN}"
                    );
                    string(tree, v, here, &what, is_bounded_function_name).map(drop)
                }
                "arguments" => match tree.node(v) {
                    Node::Object(entries) => entries
                        .iter()
                        .try_for_each(|(k, a)| engine_value(tree, *a, &pointer(here, k))),
                    _ => Err(Issue::expected(here, "an object")),
                },
                _ => integer(tree, v, here, 1.0, MAX_SAFE_INTEGER, "an integer >= 1").map(drop),
            })?;
            Ok(kind)
        }
        Some("done") => {
            object(
                tree,
                i,
                at,
                &[("type", true), ("result", true)],
                |name, v, here| match name {
                    "type" => literal_type(v, here, "done"),
                    _ => engine_value(tree, v, here),
                },
            )?;
            Ok(StepKind::Done)
        }
        Some("failed") => {
            let mut kind = FailKind::Runtime;
            let props = [
                ("type", true),
                ("kind", true),
                ("message", true),
                ("line", false),
                ("limit", false),
            ];
            object(tree, i, at, &props, |name, v, here| match name {
                "type" => literal_type(v, here, "failed"),
                "kind" => {
                    let found = match tree.node(v) {
                        Node::String(s) => FAIL_KINDS.iter().find(|(n, _)| n == s),
                        _ => None,
                    };
                    let names: Vec<&str> = FAIL_KINDS.iter().map(|(n, _)| *n).collect();
                    kind = found.ok_or_else(|| literal(here, &names))?.1;
                    Ok(())
                }
                "message" => message(tree, v, here).map(drop),
                "line" => {
                    integer(tree, v, here, 1.0, MAX_SAFE_INTEGER, "an integer >= 1").map(drop)
                }
                _ => match tree.node(v) {
                    Node::String(s) if LIMIT_NAMES.contains(&s.as_str()) => Ok(()),
                    _ => Err(literal(here, &LIMIT_NAMES)),
                },
            })?;
            Ok(StepKind::Failed(kind))
        }
        _ => Err(Issue::expected(
            &pointer(at, "type"),
            "one of call, done, failed",
        )),
    }
}

#[cfg(test)]
mod tests {
    use super::{
        CEILING_CPU_MS, CEILING_IDLE_MS, CEILING_MEMORY_BYTES, CEILING_RESULT_BYTES,
        FUNCTION_PATTERN, MAX_FUNCTION_NAME, MAX_FUNCTIONS, MAX_MESSAGE, MAX_SEQ, RUN_ID_PATTERN,
        StepKind, parse_resume, parse_start, parse_step,
    };
    use crate::{FailKind, Outcome};

    // The example of design section 8, with the limits of section 9.
    const START: &str = r#"{"protocol":1,"runId":"0b7e8f3a-4c2d-4e6f-9a1b-2c3d4e5f6a7b","script":"result = gitea_get_me()[\"login\"]","stubs":"def gitea_get_me() -> dict[str, str]: ...","functions":["gitea_get_me"],"limits":{"cpuMs":10000,"memoryBytes":67108864,"idleMs":130000,"resultBytes":24000}}"#;

    /// The example with `field` set to `value` (raw JSON) or, with `None`, removed.
    fn with(path: &[&str], value: Option<&str>) -> String {
        let mut v: serde_json::Value = serde_json::from_str(START).expect("JSON");
        let (last, parents) = path.split_last().expect("a path");
        let mut at = &mut v;
        for p in parents {
            at = &mut at[*p];
        }
        let obj = at.as_object_mut().expect("an object");
        match value {
            Some(raw) => {
                obj.insert((*last).to_owned(), serde_json::from_str(raw).expect("JSON"));
            }
            None => {
                obj.remove(*last);
            }
        }
        serde_json::to_string(&v).expect("serializes")
    }

    fn start_issue(body: &str) -> String {
        match parse_start(body.as_bytes()) {
            Ok(m) => panic!("accepted: {m:?}"),
            Err(e) => e.text,
        }
    }

    fn resume_issue(body: &str) -> String {
        match parse_resume(body.as_bytes()) {
            Ok(r) => panic!("accepted: {r:?}"),
            Err(e) => e.text,
        }
    }

    #[test]
    fn accepts_the_example_of_the_design() {
        let m = parse_start(START.as_bytes()).expect("accepted");
        assert_eq!(m.protocol, 1);
        assert_eq!(m.run_id, "0b7e8f3a-4c2d-4e6f-9a1b-2c3d4e5f6a7b");
        assert_eq!(m.script, "result = gitea_get_me()[\"login\"]");
        assert_eq!(m.functions, ["gitea_get_me"]);
        assert_eq!(m.limits.cpu_ms, 10000);
        assert_eq!(m.limits.memory_bytes, 64 << 20);
        assert_eq!(m.limits.idle_ms, 130_000);
        assert_eq!(m.limits.result_bytes, 24000);
        assert_eq!(serde_json::to_string(&m).expect("serializes"), START);
    }

    #[test]
    fn names_where_a_start_breaks_the_schema_and_never_the_value() {
        let cases = [
            (
                with(&["extra"], Some(r#""secret-value""#)),
                "/extra: not allowed".to_owned(),
            ),
            (
                with(&["protocol"], Some("2")),
                "/protocol: expected 1".to_owned(),
            ),
            (
                with(&["runId"], Some(r#""secret-value""#)),
                format!("/runId: expected a string matching {RUN_ID_PATTERN}"),
            ),
            (
                with(
                    &["runId"],
                    Some(r#""0B7E8F3A-4C2D-4E6F-9A1B-2C3D4E5F6A7B""#),
                ),
                format!("/runId: expected a string matching {RUN_ID_PATTERN}"),
            ),
            (
                with(
                    &["runId"],
                    Some(r#""0b7e8f3a-4c2d-4e6f-9a1b-2c3d4e5f6a7b\n""#),
                ),
                format!("/runId: expected a string matching {RUN_ID_PATTERN}"),
            ),
            (
                with(&["functions"], Some(r#"["ok", "a-b"]"#)),
                format!(
                    "/functions/1: expected a string of at most 128 characters matching {FUNCTION_PATTERN}"
                ),
            ),
            (
                with(&["functions"], Some(r#""f""#)),
                "/functions: expected an array of at most 1000 items".to_owned(),
            ),
            (
                with(&["limits", "cpuMs"], Some("0")),
                "/limits/cpuMs: expected an integer from 1 to 60000".to_owned(),
            ),
            (
                with(&["limits", "cpuMs"], Some(r#""many""#)),
                "/limits/cpuMs: expected an integer from 1 to 60000".to_owned(),
            ),
            (
                with(&["limits", "cpuMs"], Some("60001")),
                "/limits/cpuMs: expected an integer from 1 to 60000".to_owned(),
            ),
            (
                with(&["limits", "idleMs"], Some("600001")),
                "/limits/idleMs: expected an integer from 1 to 600000".to_owned(),
            ),
            (
                with(&["limits", "idleMs"], Some("1.5")),
                "/limits/idleMs: expected an integer from 1 to 600000".to_owned(),
            ),
            (
                with(&["limits", "memoryBytes"], Some("268435457")),
                "/limits/memoryBytes: expected an integer from 1 to 268435456".to_owned(),
            ),
            (
                with(&["limits", "resultBytes"], Some("0")),
                "/limits/resultBytes: expected an integer from 1 to 100000".to_owned(),
            ),
            (
                with(&["limits", "resultBytes"], Some("100001")),
                "/limits/resultBytes: expected an integer from 1 to 100000".to_owned(),
            ),
            (
                with(&["limits"], Some("[]")),
                "/limits: expected an object".to_owned(),
            ),
            (
                with(&["limits", "cpuMs"], None),
                "/limits/cpuMs: missing".to_owned(),
            ),
            (with(&["script"], None), "/script: missing".to_owned()),
            (
                with(&["script"], Some("1")),
                "/script: expected a string".to_owned(),
            ),
            (
                with(&["stubs"], Some("null")),
                "/stubs: expected a string".to_owned(),
            ),
            (
                format!("[{START}]"),
                "(root): expected an object".to_owned(),
            ),
            ("1".to_owned(), "(root): expected an object".to_owned()),
        ];
        for (body, want) in cases {
            let text = start_issue(&body);
            assert_eq!(text, format!("invalid message: {want}"), "{body}");
            assert!(!text.contains("secret-value"));
            assert!(!text.contains("a-b"));
        }
    }

    // The field was called code before 2026-12-18: a gateway that still sends it is refused.
    #[test]
    fn a_start_with_code_instead_of_script_is_refused() {
        let script = r#""result = 1""#;
        let renamed = with(&["script"], None).replacen('{', &format!("{{\"code\":{script},"), 1);
        assert_eq!(start_issue(&renamed), "invalid message: /script: missing");
        let both = with(&["code"], Some(script));
        assert_eq!(start_issue(&both), "invalid message: /code: not allowed");
    }

    #[test]
    fn checks_go_in_the_declared_order_then_unknown_fields_in_javascript_order() {
        assert_eq!(start_issue("{}"), "invalid message: /protocol: missing");
        assert_eq!(
            start_issue(r#"{"zzz":1,"protocol":2}"#),
            "invalid message: /protocol: expected 1"
        );
        // The protocol is checked before runId is found missing.
        assert_eq!(
            start_issue(r#"{"protocol":"1"}"#),
            "invalid message: /protocol: expected 1"
        );
        assert_eq!(
            start_issue(r#"{"protocol":1.0}"#),
            "invalid message: /runId: missing"
        );
        // Unknown fields: array-index names first, ascending, then the rest as they came.
        let extra = START.replacen('{', r#"{"b":1,"7":1,"a":1,"2":1,"#, 1);
        assert_eq!(start_issue(&extra), "invalid message: /2: not allowed");
        let extra = START.replacen('{', r#"{"b":1,"a":1,"#, 1);
        assert_eq!(start_issue(&extra), "invalid message: /b: not allowed");
        // The last of equal keys wins.
        let twice = START.replacen('{', r#"{"protocol":2,"#, 1);
        assert!(parse_start(twice.as_bytes()).is_ok());
        let twice = START.replacen('}', r#"},"protocol":2"#, 1);
        assert_eq!(
            start_issue(&twice),
            "invalid message: /protocol: expected 1"
        );
    }

    #[test]
    fn pointer_segments_are_escaped_and_cut_to_64_characters() {
        let long = "x".repeat(500);
        let body = with(&[&long], Some("1"));
        assert_eq!(
            start_issue(&body),
            format!("invalid message: /{}…: not allowed", "x".repeat(64))
        );
        let emoji = "😀".repeat(65);
        let body = with(&[&emoji], Some("1"));
        assert_eq!(
            start_issue(&body),
            format!("invalid message: /{}…: not allowed", "😀".repeat(64))
        );
        let body = with(&["a/b~c"], Some("1"));
        assert_eq!(start_issue(&body), "invalid message: /a~1b~0c: not allowed");
        // A name that looks like an issue is a name.
        let body = with(&["k: expected y"], Some("1"));
        assert_eq!(
            start_issue(&body),
            "invalid message: /k: expected y: not allowed"
        );
    }

    #[test]
    fn integers_are_javascript_safe_integers() {
        assert!(parse_start(with(&["limits", "cpuMs"], Some("1.0")).as_bytes()).is_ok());
        assert!(parse_start(with(&["limits", "cpuMs"], Some("1e3")).as_bytes()).is_ok());
        assert_eq!(
            start_issue(&with(&["limits", "memoryBytes"], Some("9007199254740993"))),
            "invalid message: /limits/memoryBytes: expected an integer from 1 to 268435456"
        );
        assert_eq!(
            start_issue(&with(&["limits", "memoryBytes"], Some("-0"))),
            "invalid message: /limits/memoryBytes: expected an integer from 1 to 268435456"
        );
    }

    // A start may ask for at most the ceilings (security review L6), and for each of them.
    #[test]
    fn limits_up_to_their_ceilings() {
        let at = START
            .replace(r#""cpuMs":10000"#, r#""cpuMs":60000"#)
            .replace(r#""memoryBytes":67108864"#, r#""memoryBytes":268435456"#)
            .replace(r#""idleMs":130000"#, r#""idleMs":600000"#)
            .replace(r#""resultBytes":24000"#, r#""resultBytes":100000"#);
        let m = parse_start(at.as_bytes()).expect("accepted");
        assert_eq!(m.limits.cpu_ms, CEILING_CPU_MS);
        assert_eq!(m.limits.memory_bytes, u64::from(CEILING_MEMORY_BYTES));
        assert_eq!(m.limits.idle_ms, CEILING_IDLE_MS);
        assert_eq!(m.limits.result_bytes, u64::from(CEILING_RESULT_BYTES));
        for (name, over) in [
            ("cpuMs", "60001"),
            ("memoryBytes", "268435457"),
            ("idleMs", "600001"),
            ("resultBytes", "100001"),
        ] {
            assert!(
                start_issue(&with(&["limits", name], Some(over))).starts_with(&format!(
                    "invalid message: /limits/{name}: expected an integer from 1 to "
                )),
                "{name}"
            );
        }
    }

    #[test]
    fn a_start_names_functions_of_at_most_128_bytes() {
        let names = |name: &str| format!(r#"["ok", "{name}"]"#);
        let longest = "f".repeat(MAX_FUNCTION_NAME);
        let m = parse_start(with(&["functions"], Some(&names(&longest))).as_bytes())
            .expect("a start naming a 128-byte function");
        assert_eq!(m.functions, ["ok", longest.as_str()]);
        assert_eq!(
            start_issue(&with(
                &["functions"],
                Some(&names(&"f".repeat(MAX_FUNCTION_NAME + 1)))
            )),
            format!(
                "invalid message: /functions/1: expected a string of at most 128 characters matching {FUNCTION_PATTERN}"
            )
        );
    }

    #[test]
    fn more_than_1000_functions_are_refused() {
        let list = |n: usize| {
            let names: Vec<String> = (0..n).map(|i| format!("\"f{i}\"")).collect();
            format!("[{}]", names.join(","))
        };
        assert!(parse_start(with(&["functions"], Some(&list(1000))).as_bytes()).is_ok());
        assert_eq!(
            start_issue(&with(&["functions"], Some(&list(1001)))),
            "invalid message: /functions: expected an array of at most 1000 items"
        );
    }

    #[test]
    fn a_body_that_is_not_json_is_refused() {
        for body in ["{", "", "{\"a\":1}}", "\u{feff}{}"] {
            assert_eq!(start_issue(body), "the body is not JSON");
            assert_eq!(resume_issue(body), "the body is not JSON");
        }
    }

    #[test]
    fn invalid_utf8_reads_as_replacement_characters() {
        let mut body = START.as_bytes().to_vec();
        let at = body
            .windows(2)
            .position(|w| w == b"= ")
            .expect("the script");
        body.splice(at..at, [0xff, 0xfe]);
        let m = parse_start(&body).expect("accepted");
        assert!(
            m.script.starts_with("result \u{fffd}\u{fffd}= "),
            "{}",
            m.script
        );
    }

    #[test]
    fn accepts_both_outcomes() {
        let r = parse_resume(
            br#"{"seq":1,"outcome":{"ok":true,"value":{"items":[1,"a",null,false]}}}"#,
        )
        .expect("accepted");
        assert_eq!(r.seq, 1);
        assert!(matches!(r.outcome, Outcome::Ok(ref v) if v == r#"{"items":[1,"a",null,false]}"#));
        let r = parse_resume(br#"{"seq":1000,"outcome":{"ok":false,"message":"not found"}}"#)
            .expect("accepted");
        assert_eq!(r.seq, 1000);
        assert!(matches!(r.outcome, Outcome::Err(ref m) if m == "not found"));
        let r =
            parse_resume(br#"{"outcome":{"value":null,"ok":true},"seq":1.0}"#).expect("accepted");
        assert!(matches!(r.outcome, Outcome::Ok(ref v) if v == "null"));
    }

    #[test]
    fn names_where_a_resume_breaks_the_schema() {
        let cases = [
            (
                r#"{"seq":0,"outcome":{"ok":false,"message":"x"}}"#,
                "/seq: expected an integer from 1 to 1000",
            ),
            (
                r#"{"seq":1001,"outcome":{"ok":false,"message":"x"}}"#,
                "/seq: expected an integer from 1 to 1000",
            ),
            (
                r#"{"seq":1.5,"outcome":{"ok":false,"message":"x"}}"#,
                "/seq: expected an integer from 1 to 1000",
            ),
            (
                r#"{"seq":"1","outcome":{"ok":false,"message":"x"}}"#,
                "/seq: expected an integer from 1 to 1000",
            ),
            (r#"{"outcome":{"ok":false,"message":"x"}}"#, "/seq: missing"),
            (r#"{"seq":1}"#, "/outcome: missing"),
            (r#"{"seq":1,"outcome":[]}"#, "/outcome: expected an object"),
            (
                r#"{"seq":1,"outcome":{"ok":false,"value":1}}"#,
                "/outcome/message: missing",
            ),
            (
                r#"{"seq":1,"outcome":{"value":1}}"#,
                "/outcome/ok: expected one of true, false",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":1,"value":1}}"#,
                "/outcome/ok: expected one of true, false",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":"true","value":1}}"#,
                "/outcome/ok: expected true",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":"false","message":"x"}}"#,
                "/outcome/ok: expected false",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":true}}"#,
                "/outcome/value: missing",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":true,"value":1,"x":2}}"#,
                "/outcome/x: not allowed",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":true,"value":1},"x":2}"#,
                "/x: not allowed",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":false,"message":1}}"#,
                "/outcome/message: expected a string of at most 2000 characters",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":true,"value":1e400}}"#,
                "/outcome/value: expected a JSON value",
            ),
            (
                r#"{"seq":1,"outcome":{"ok":true,"value":[{"a":[-1e999]}]}}"#,
                "/outcome/value: expected a JSON value",
            ),
            (r#"[]"#, "(root): expected an object"),
        ];
        for (body, want) in cases {
            assert_eq!(
                resume_issue(body),
                format!("invalid message: {want}"),
                "{body}"
            );
        }
        // An answer keeps the rule of numbers JavaScript reads: an integer past a double is refused
        // (the engine's own steps may hold one, see steps_are_checked_as_the_schema_says).
        let big = format!(
            r#"{{"seq":1,"outcome":{{"ok":true,"value":1{}}}}}"#,
            "0".repeat(400)
        );
        assert_eq!(
            resume_issue(&big),
            "invalid message: /outcome/value: expected a JSON value"
        );
    }

    #[test]
    fn a_message_is_counted_in_characters() {
        let message =
            |s: String| format!(r#"{{"seq":1,"outcome":{{"ok":false,"message":"{s}"}}}}"#);
        assert!(parse_resume(message("😀".repeat(MAX_MESSAGE)).as_bytes()).is_ok());
        assert_eq!(
            resume_issue(&message("é".repeat(MAX_MESSAGE + 1))),
            "invalid message: /outcome/message: expected a string of at most 2000 characters"
        );
        // A lone surrogate is one character, as it was in JavaScript.
        assert!(parse_resume(message("\\ud800".repeat(MAX_MESSAGE)).as_bytes()).is_ok());
    }

    // serde_json's marker keys are data here: they reach the engine as the answer's text.
    #[test]
    fn an_answer_is_handed_over_as_its_text() {
        for value in [
            r#"{"$serde_json::private::Number":"1"}"#,
            r#"{"$serde_json::private::RawValue":"1"}"#,
            r#"[{"a":{"$serde_json::private::RawValue":[1]}}]"#,
            r#"{"id":9007199254740993,"n":-123456789012345678901234567890,"f":1.0}"#,
            r#"" ""#,
        ] {
            let body = format!(r#"{{"seq":2,"outcome":{{"ok":true,"value":{value}}}}}"#);
            match parse_resume(body.as_bytes()).expect("accepted").outcome {
                Outcome::Ok(text) => assert_eq!(text, value),
                Outcome::Err(_) => panic!("expected an answer"),
            }
        }
        // Line breaks between tokens become spaces: a message to a run process is one line.
        let body = "{\"seq\":1,\"outcome\":{\"ok\":true,\"value\":[1,\r\n2]}}";
        match parse_resume(body.as_bytes()).expect("accepted").outcome {
            Outcome::Ok(text) => assert_eq!(text, "[1,  2]"),
            Outcome::Err(_) => panic!("expected an answer"),
        }
        // The last of equal keys wins.
        let body = r#"{"seq":1,"outcome":{"ok":true,"value":1,"value":[2]}}"#;
        match parse_resume(body.as_bytes()).expect("accepted").outcome {
            Outcome::Ok(text) => assert_eq!(text, "[2]"),
            Outcome::Err(_) => panic!("expected an answer"),
        }
    }

    // The engine refuses depth itself: the check reads any depth without recursion.
    #[test]
    fn an_answer_nested_10000_levels_passes_the_check() {
        let value = format!("{}{}", "[".repeat(10_000), "]".repeat(10_000));
        let body = format!(r#"{{"seq":1,"outcome":{{"ok":true,"value":{value}}}}}"#);
        match parse_resume(body.as_bytes()).expect("accepted").outcome {
            Outcome::Ok(text) => assert_eq!(text, value),
            Outcome::Err(_) => panic!("expected an answer"),
        }
    }

    #[test]
    fn steps_are_checked_as_the_schema_says() {
        for (step, kind) in [
            (
                r#"{"type":"call","seq":1,"function":"gitea_get_me","arguments":{},"line":1}"#,
                StepKind::Call { seq: 1 },
            ),
            (
                r#"{"type":"call","seq":2,"function":"f","arguments":{"a":{"b":[1]}},"line":3}"#,
                StepKind::Call { seq: 2 },
            ),
            (r#"{"type":"done","result":null}"#, StepKind::Done),
            (
                r#"{"type":"failed","kind":"syntax","message":"invalid syntax","line":2}"#,
                StepKind::Failed(FailKind::Syntax),
            ),
            (
                r#"{"type":"failed","kind":"limit","message":"too long","limit":"cpu_time"}"#,
                StepKind::Failed(FailKind::Limit),
            ),
        ] {
            assert_eq!(parse_step(step), Ok(kind), "{step}");
        }
        // The engine writes integers of up to 4300 digits exactly, past a double's range too.
        let big = format!("-{}", "9".repeat(4300));
        for step in [
            format!(r#"{{"type":"done","result":{big}}}"#),
            format!(
                r#"{{"type":"done","result":[1,{{"a":1{}}}]}}"#,
                "0".repeat(4299)
            ),
            format!(
                r#"{{"type":"call","seq":1,"function":"f","arguments":{{"a":{big}}},"line":1}}"#
            ),
        ] {
            assert!(parse_step(&step).is_ok(), "{step:.60}");
        }
        assert_eq!(
            parse_step(&format!(
                r#"{{"type":"done","result":1{}}}"#,
                "0".repeat(4300)
            )),
            Err("/result: expected a JSON value".to_owned())
        );
        // A called name is bounded: 128 bytes pass, 129 do not.
        let call = |name: &str| {
            format!(r#"{{"type":"call","seq":1,"function":"{name}","arguments":{{}},"line":1}}"#)
        };
        assert_eq!(
            parse_step(&call(&"f".repeat(MAX_FUNCTION_NAME))),
            Ok(StepKind::Call { seq: 1 })
        );
        for bad in [
            "f".repeat(MAX_FUNCTION_NAME + 1),
            "1f".to_owned(),
            "f-g".to_owned(),
        ] {
            assert_eq!(
                parse_step(&call(&bad)),
                Err(format!(
                    "/function: expected a string of at most 128 characters matching {FUNCTION_PATTERN}"
                )),
                "{bad}"
            );
        }
        for (step, want) in [
            (r#"{"type":"call"}"#, "/seq: missing"),
            (
                r#"{"type":"paused"}"#,
                "/type: expected one of call, done, failed",
            ),
            (
                r#"{"type":"failed","kind":"contract","message":"x"}"#,
                r#"/kind: expected one of "syntax", "type", "runtime", "tool", "limit""#,
            ),
            (
                r#"{"type":"failed","kind":"limit","message":"x","limit":"x"}"#,
                r#"/limit: expected one of "run_time", "cpu_time", "memory", "calls", "answer_size", "result_size", "runs_in_progress""#,
            ),
            (r#"{"type":"done"}"#, "/result: missing"),
            (
                r#"{"type":"done","result":1e999}"#,
                "/result: expected a JSON value",
            ),
            (
                r#"{"type":"done","result":1.5e400}"#,
                "/result: expected a JSON value",
            ),
            (
                r#"{"type":"call","seq":1,"function":"f","arguments":{"a":1e999},"line":1}"#,
                "/arguments/a: expected a JSON value",
            ),
            (
                r#"{"type":"call","seq":1,"function":"f","arguments":{},"line":0}"#,
                "/line: expected an integer >= 1",
            ),
            ("{", "the step is not JSON"),
        ] {
            assert_eq!(parse_step(step), Err(want.to_owned()), "{step}");
        }
    }

    // The checks' limits are the schema's.
    #[test]
    fn schema_and_checks_agree() {
        let path = concat!(env!("CARGO_MANIFEST_DIR"), "/../../protocol.schema.json");
        let schema: serde_json::Value =
            serde_json::from_str(&std::fs::read_to_string(path).expect("the schema"))
                .expect("JSON");
        let defs = &schema["$defs"];
        let start = &defs["StartRun"]["properties"];
        assert_eq!(start["runId"]["pattern"], RUN_ID_PATTERN);
        assert_eq!(start["functions"]["maxItems"], MAX_FUNCTIONS);
        assert_eq!(start["functions"]["items"]["pattern"], FUNCTION_PATTERN);
        assert_eq!(start["functions"]["items"]["maxLength"], MAX_FUNCTION_NAME);
        let limits = &defs["Limits"]["properties"];
        assert_eq!(limits["cpuMs"]["maximum"], CEILING_CPU_MS);
        assert_eq!(limits["idleMs"]["maximum"], CEILING_IDLE_MS);
        assert_eq!(limits["memoryBytes"]["maximum"], CEILING_MEMORY_BYTES);
        assert_eq!(limits["resultBytes"]["maximum"], CEILING_RESULT_BYTES);
        let call = &defs["Step"]["oneOf"][0]["properties"]["function"];
        assert_eq!(call["maxLength"], MAX_FUNCTION_NAME);
        assert_eq!(call["pattern"], FUNCTION_PATTERN);
        let resume = &defs["Resume"]["properties"];
        assert_eq!(resume["seq"]["maximum"], MAX_SEQ);
        assert_eq!(
            resume["outcome"]["oneOf"][1]["properties"]["message"]["maxLength"],
            MAX_MESSAGE
        );
        let step = &defs["Step"]["oneOf"];
        assert_eq!(step[0]["properties"]["seq"]["maximum"], MAX_SEQ);
        assert_eq!(
            step[0]["properties"]["function"]["pattern"],
            FUNCTION_PATTERN
        );
        assert_eq!(step[2]["properties"]["message"]["maxLength"], MAX_MESSAGE);
        // Every required list is the order the checks go in.
        assert_eq!(
            defs["StartRun"]["required"],
            serde_json::json!([
                "protocol",
                "runId",
                "script",
                "stubs",
                "functions",
                "limits"
            ])
        );
        assert_eq!(
            defs["Limits"]["required"],
            serde_json::json!(["cpuMs", "memoryBytes", "idleMs", "resultBytes"])
        );
        assert_eq!(
            defs["Resume"]["required"],
            serde_json::json!(["seq", "outcome"])
        );
    }
}
