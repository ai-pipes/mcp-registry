// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The script engine: the only crate that links Monty.
//!
//! [`start`] type-checks a script and runs it on Monty up to its first step; a paused run is a
//! [`Session`], which [`Session::resume`] takes on with the host's answer. Steps are the protocol's
//! (§8) and behave as the TypeScript runner's did. Monty's soft memory limit (`max_memory`) needs
//! `monty-alloc` as the process's global allocator, armed by the process (`set_hard_limit`).

mod answer;
mod classify;
mod convert;
mod lines;
mod session;

pub use code_runner_protocol::{
    ENGINE_VERSION, FailKind, LimitName, Limits, Outcome, StartRun, Step, json_number,
};
pub use session::{NotWaiting, Session, Started, start};
