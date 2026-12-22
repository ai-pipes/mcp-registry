// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The messages of protocol §8: a start, a resume and the steps the runner answers with.
//!
//! Field names and their order are the TypeScript runner's, so the JSON is byte for byte the same.
//! Checking a message against the schema (and its 400 texts) is `check`'s job; serde here only
//! reads and writes the shapes.

use std::fmt;

use serde::{
    Deserialize, Deserializer, Serialize, Serializer,
    de::{self, MapAccess, Visitor},
    ser::SerializeStruct,
};
use serde_json::{Map, Value, value::RawValue};

/// `POST /v1/runs`: a script to start.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct StartRun {
    pub protocol: u8,
    pub run_id: String,
    pub script: String,
    pub stubs: String,
    pub functions: Vec<String>,
    pub limits: Limits,
}

/// The limits of one run (§9).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Limits {
    pub cpu_ms: u32,
    pub memory_bytes: u64,
    pub idle_ms: u32,
    pub result_bytes: u64,
}

/// `POST /v1/runs/{runId}/resume`: the answer to call `seq`.
#[derive(Debug, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Resume {
    pub seq: u32,
    pub outcome: Outcome,
}

/// The answer to a call: its value as JSON text (integers keep their digits), or the message of
/// its failure. On the wire `{"ok":true,"value":...}` or `{"ok":false,"message":"..."}`.
#[derive(Debug)]
pub enum Outcome {
    Ok(Box<RawValue>),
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
    /// The script ended with its result (JSON text).
    Done { result: Box<RawValue> },
    /// The script ended without a result.
    Failed {
        kind: FailKind,
        message: String,
        line: Option<u32>,
        limit: Option<LimitName>,
    },
}

/// How a failed run failed.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum FailKind {
    Syntax,
    Type,
    Runtime,
    Tool,
    Limit,
}

/// The limit a `limit` failure ran into.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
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

impl Serialize for Outcome {
    fn serialize<S: Serializer>(&self, s: S) -> Result<S::Ok, S::Error> {
        let mut st = s.serialize_struct("Outcome", 2)?;
        match self {
            Self::Ok(value) => {
                st.serialize_field("ok", &true)?;
                st.serialize_field("value", value)?;
            }
            Self::Err(message) => {
                st.serialize_field("ok", &false)?;
                st.serialize_field("message", message)?;
            }
        }
        st.end()
    }
}

impl<'de> Deserialize<'de> for Outcome {
    fn deserialize<D: Deserializer<'de>>(d: D) -> Result<Self, D::Error> {
        d.deserialize_map(OutcomeVisitor)
    }
}

struct OutcomeVisitor;

impl<'de> Visitor<'de> for OutcomeVisitor {
    type Value = Outcome;

    fn expecting(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("an outcome object")
    }

    fn visit_map<A: MapAccess<'de>>(self, mut map: A) -> Result<Outcome, A::Error> {
        let mut ok: Option<bool> = None;
        let mut value: Option<Box<RawValue>> = None;
        let mut message: Option<String> = None;
        while let Some(key) = map.next_key::<String>()? {
            match key.as_str() {
                "ok" => ok = Some(map.next_value()?),
                "value" => value = Some(map.next_value()?),
                "message" => message = Some(map.next_value()?),
                other => return Err(de::Error::unknown_field(other, &["ok", "value", "message"])),
            }
        }
        match (ok, value, message) {
            (Some(true), Some(value), None) => Ok(Outcome::Ok(value)),
            (Some(false), None, Some(message)) => Ok(Outcome::Err(message)),
            (None, ..) => Err(de::Error::missing_field("ok")),
            (Some(true), ..) => Err(de::Error::custom(
                "an ok outcome has a value and no message",
            )),
            (Some(false), ..) => Err(de::Error::custom(
                "a failed outcome has a message and no value",
            )),
        }
    }
}
