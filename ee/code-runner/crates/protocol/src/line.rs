// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The messages between the service and a run process: one JSON object per line, each way.
//!
//! To the run process: `{"start": StartRun}`, `{"resume": {"seq": n, "outcome": ...}}` or
//! `{"close": true}`. From it: `{"ready": {"layers": {...}}}` once, then a step per message, or
//! `{"error": "<class>"}` when it fails. Lines are read with the protocol's own checks, never through
//! `serde_json::Value`: the answer of a resume is untrusted text, kept as it came.

use crate::{
    check::{StepKind, resume_at, start_at, step_at},
    messages::{Outcome, Resume, StartRun},
    tree::{Node, Tree},
};

/// A message to a run process.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum ToRun {
    Start(StartRun),
    Resume(Resume),
    Close,
}

impl ToRun {
    /// The message as one line, without its line break.
    #[must_use]
    pub fn line(&self) -> String {
        match self {
            Self::Start(m) => {
                let m = serde_json::to_string(m).expect("a start serializes");
                format!(r#"{{"start":{m}}}"#)
            }
            Self::Resume(Resume { seq, outcome }) => match outcome {
                // The answer's text is one line already (`check`).
                Outcome::Ok(value) => {
                    format!(
                        r#"{{"resume":{{"seq":{seq},"outcome":{{"ok":true,"value":{value}}}}}}}"#
                    )
                }
                Outcome::Err(message) => {
                    let message = serde_json::to_string(message).expect("a string serializes");
                    format!(
                        r#"{{"resume":{{"seq":{seq},"outcome":{{"ok":false,"message":{message}}}}}}}"#
                    )
                }
            },
            Self::Close => r#"{"close":true}"#.to_owned(),
        }
    }

    /// Reads a line; `None` when it is not a message of this protocol.
    #[must_use]
    pub fn read(line: &str) -> Option<Self> {
        let tree = Tree::parse(line)?;
        let (name, v) = only_member(&tree)?;
        match name {
            "start" => start_at(&tree, v, "/start").ok().map(Self::Start),
            "resume" => resume_at(&tree, v, "/resume").ok().map(Self::Resume),
            "close" if matches!(tree.node(v), Node::Bool(true)) => Some(Self::Close),
            _ => None,
        }
    }
}

/// How far a sandbox layer of a run process got (Task 6 fills them in).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Layer {
    On,
    Partial,
    Off,
    Failed,
}

impl Layer {
    #[must_use]
    pub fn as_str(self) -> &'static str {
        match self {
            Self::On => "on",
            Self::Partial => "partial",
            Self::Off => "off",
            Self::Failed => "failed",
        }
    }

    fn parse(s: &str) -> Option<Self> {
        [Self::On, Self::Partial, Self::Off, Self::Failed]
            .into_iter()
            .find(|l| l.as_str() == s)
    }
}

/// The sandbox layers a run process reports when it is ready.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Layers {
    pub no_new_privs: Layer,
    pub seccomp: Layer,
    pub landlock: Layer,
    pub rlimits: Layer,
}

impl Layers {
    /// Every layer off.
    pub const OFF: Self = Self {
        no_new_privs: Layer::Off,
        seccomp: Layer::Off,
        landlock: Layer::Off,
        rlimits: Layer::Off,
    };

    /// The layers by name, in the order they are written.
    #[must_use]
    pub fn named(&self) -> [(&'static str, Layer); 4] {
        [
            ("no_new_privs", self.no_new_privs),
            ("seccomp", self.seccomp),
            ("landlock", self.landlock),
            ("rlimits", self.rlimits),
        ]
    }
}

/// A message from a run process.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum FromRun {
    Ready(Layers),
    /// A step; the line itself is its JSON, as the gateway gets it.
    Step(StepKind),
    /// The process failed: the class of its error.
    Error(String),
}

impl FromRun {
    /// The line a ready run process sends.
    #[must_use]
    pub fn ready_line(layers: &Layers) -> String {
        let named: Vec<String> = layers
            .named()
            .iter()
            .map(|(name, layer)| format!(r#""{name}":"{}""#, layer.as_str()))
            .collect();
        format!(r#"{{"ready":{{"layers":{{{}}}}}}}"#, named.join(","))
    }

    /// The line a failing run process sends.
    #[must_use]
    pub fn error_line(class: &str) -> String {
        let class = serde_json::to_string(class).expect("a string serializes");
        format!(r#"{{"error":{class}}}"#)
    }

    /// Reads a line; the issue when it is none of the messages (a step is checked against the
    /// schema, as the TypeScript runner checked its run hosts' steps).
    pub fn read(line: &str) -> Result<Self, String> {
        let tree = Tree::parse(line).ok_or_else(|| "the line is not JSON".to_owned())?;
        match only_member(&tree) {
            Some(("ready", v)) => ready(&tree, v)
                .map(Self::Ready)
                .ok_or_else(|| "a ready message without its layers".to_owned()),
            Some(("error", v)) => match tree.node(v) {
                Node::String(class) => Ok(Self::Error(class.clone())),
                _ => Err("an error message without its class".to_owned()),
            },
            _ => step_at(&tree, tree.root())
                .map(Self::Step)
                .map_err(|i| i.to_string()),
        }
    }
}

/// The name and value of the root object's only member.
fn only_member<'t>(tree: &'t Tree<'_>) -> Option<(&'t str, usize)> {
    match tree.node(tree.root()) {
        Node::Object(entries) if entries.len() == 1 => {
            entries.first().map(|(k, v)| (k.as_str(), *v))
        }
        _ => None,
    }
}

/// The layers of `{"layers": {...}}`, every one named.
fn ready(tree: &Tree<'_>, i: usize) -> Option<Layers> {
    let layers = tree.get(i, "layers")?;
    let Node::Object(entries) = tree.node(layers) else {
        return None;
    };
    if entries.len() != 4 {
        return None;
    }
    let layer = |name: &str| match tree.node(tree.get(layers, name)?) {
        Node::String(s) => Layer::parse(s),
        _ => None,
    };
    Some(Layers {
        no_new_privs: layer("no_new_privs")?,
        seccomp: layer("seccomp")?,
        landlock: layer("landlock")?,
        rlimits: layer("rlimits")?,
    })
}

#[cfg(test)]
mod tests {
    use super::{FromRun, Layer, Layers, ToRun};
    use crate::{FailKind, Limits, Outcome, Resume, StartRun, check::StepKind};

    fn start() -> StartRun {
        StartRun {
            protocol: 1,
            run_id: "00000000-0000-4000-8000-000000000001".to_owned(),
            script: "x = 1\nresult = \"é\\u2028\"".to_owned(),
            stubs: String::new(),
            functions: vec!["f".to_owned()],
            limits: Limits {
                cpu_ms: 10000,
                memory_bytes: 64 << 20,
                idle_ms: 130_000,
                result_bytes: 24000,
            },
        }
    }

    #[test]
    fn messages_to_a_run_process_are_one_line_each_and_read_back() {
        let messages = [
            ToRun::Start(start()),
            ToRun::Resume(Resume {
                seq: 3,
                outcome: Outcome::Ok(
                    r#"{"$serde_json::private::RawValue":[9007199254740993]}"#.to_owned(),
                ),
            }),
            ToRun::Resume(Resume {
                seq: 1000,
                outcome: Outcome::Err("upstream said \"no\"\n".to_owned()),
            }),
            ToRun::Close,
        ];
        for m in messages {
            let line = m.line();
            assert!(!line.contains('\n') && !line.contains('\r'), "{line}");
            assert_eq!(ToRun::read(&line), Some(m), "{line}");
        }
        assert_eq!(
            ToRun::Resume(Resume {
                seq: 2,
                outcome: Outcome::Ok("[1, 2]".to_owned())
            })
            .line(),
            r#"{"resume":{"seq":2,"outcome":{"ok":true,"value":[1, 2]}}}"#
        );
        assert_eq!(ToRun::Close.line(), r#"{"close":true}"#);
    }

    #[test]
    fn anything_else_is_no_message() {
        for line in [
            "",
            "{",
            "{}",
            r#"{"close":false}"#,
            r#"{"close":true,"start":1}"#,
            r#"{"start":{}}"#,
            r#"{"resume":{"seq":1}}"#,
            r#"{"resume":{"seq":1,"outcome":{"ok":true,"value":1e400}}}"#,
            r#"{"other":1}"#,
        ] {
            assert_eq!(ToRun::read(line), None, "{line}");
        }
    }

    #[test]
    fn messages_from_a_run_process() {
        let layers = Layers {
            seccomp: Layer::On,
            landlock: Layer::Partial,
            rlimits: Layer::Failed,
            ..Layers::OFF
        };
        let ready = FromRun::ready_line(&layers);
        assert_eq!(
            ready,
            r#"{"ready":{"layers":{"no_new_privs":"off","seccomp":"on","landlock":"partial","rlimits":"failed"}}}"#
        );
        assert_eq!(FromRun::read(&ready), Ok(FromRun::Ready(layers)));
        assert_eq!(FromRun::error_line("panic"), r#"{"error":"panic"}"#);
        assert_eq!(
            FromRun::read(r#"{"error":"panic"}"#),
            Ok(FromRun::Error("panic".to_owned()))
        );
        assert_eq!(
            FromRun::read(r#"{"type":"call","seq":4,"function":"f","arguments":{},"line":1}"#),
            Ok(FromRun::Step(StepKind::Call { seq: 4 }))
        );
        assert_eq!(
            FromRun::read(r#"{"type":"failed","kind":"tool","message":"x","line":2}"#),
            Ok(FromRun::Step(StepKind::Failed(FailKind::Tool)))
        );
        for line in [
            r#"{"ready":{"layers":{}}}"#,
            r#"{"ready":{"layers":{"no_new_privs":"maybe","seccomp":"on","landlock":"on","rlimits":"on"}}}"#,
            r#"{"error":1}"#,
            r#"{"type":"done"}"#,
            "not json",
        ] {
            assert!(FromRun::read(line).is_err(), "{line}");
        }
    }
}
