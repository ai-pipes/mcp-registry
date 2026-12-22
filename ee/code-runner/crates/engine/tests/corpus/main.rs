// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The engine's test corpus, in one test binary.
//!
//! The run process runs the same corpus again under its sandbox (`crates/run/tests/sandbox_corpus.rs`),
//! where `code_runner_engine` is a stand-in that drives `code-runner-run`: so the modules here name
//! each other through `super`, never `crate`, and reach the engine only as `code_runner_engine`.

mod common;
mod engine;
mod stubs;
mod values;
