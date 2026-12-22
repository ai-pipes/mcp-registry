// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The messages of protocol §8: a start, a resume and the steps the runner answers with.
//!
//! Field names and their order are the TypeScript runner's, so the JSON is byte for byte the same.
//! Messages from outside are read and checked by `check` (never by serde: untrusted text does not go
//! through `serde_json::Value`); serde here only writes them.

use serde::{Serialize, Serializer, ser::SerializeStruct};
use serde_json::{Map, Value};

/// `POST /v1/runs`: a script to start.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct StartRun {
    pub protocol: u8,
    pub run_id: String,
    pub script: String,
    pub stubs: String,
    pub functions: Vec<String>,
    pub limits: Limits,
}

/// The limits of one run (§9).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Limits {
    pub cpu_ms: u32,
    pub memory_bytes: u64,
    pub idle_ms: u32,
    pub result_bytes: u64,
}

/// `POST /v1/runs/{runId}/resume`: the answer to call `seq`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Resume {
    pub seq: u32,
    pub outcome: Outcome,
}

/// The answer to a call: its value as the JSON text it came as (one value, finite numbers, on one
/// line; integers keep their digits and every key is data), or the message of its failure. On the
/// wire `{"ok":true,"value":...}` or `{"ok":false,"message":"..."}`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Outcome {
    Ok(String),
    Err(String),
}

/// What the runner answers a start or a resume with.
#[derive(Debug)]
pub enum Step {
    /// The script waits for the host to answer a call.
    Call {
        seq: u32,
        function: String,
        arguments: Map<String, Value>,
        line: u32,
    },
    /// The script ended with its result.
    Done { result: Value },
    /// The script ended without a result.
    Failed {
        kind: FailKind,
        message: String,
        line: Option<u32>,
        limit: Option<LimitName>,
    },
}

/// How a failed run failed.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum FailKind {
    Syntax,
    Type,
    Runtime,
    Tool,
    Limit,
}

/// The limit a `limit` failure ran into.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum LimitName {
    RunTime,
    CpuTime,
    Memory,
    Calls,
    AnswerSize,
    ResultSize,
    RunsInProgress,
}

impl Serialize for Step {
    fn serialize<S: Serializer>(&self, s: S) -> Result<S::Ok, S::Error> {
        match self {
            Self::Call {
                seq,
                function,
                arguments,
                line,
            } => {
                let mut st = s.serialize_struct("Step", 5)?;
                st.serialize_field("type", "call")?;
                st.serialize_field("seq", seq)?;
                st.serialize_field("function", function)?;
                st.serialize_field("arguments", arguments)?;
                st.serialize_field("line", line)?;
                st.end()
            }
            Self::Done { result } => {
                let mut st = s.serialize_struct("Step", 2)?;
                st.serialize_field("type", "done")?;
                st.serialize_field("result", result)?;
                st.end()
            }
            Self::Failed {
                kind,
                message,
                line,
                limit,
            } => {
                let n = 3 + usize::from(line.is_some()) + usize::from(limit.is_some());
                let mut st = s.serialize_struct("Step", n)?;
                st.serialize_field("type", "failed")?;
                st.serialize_field("kind", kind)?;
                st.serialize_field("message", message)?;
                if let Some(line) = line {
                    st.serialize_field("line", line)?;
                }
                if let Some(limit) = limit {
                    st.serialize_field("limit", limit)?;
                }
                st.end()
            }
        }
    }
}
