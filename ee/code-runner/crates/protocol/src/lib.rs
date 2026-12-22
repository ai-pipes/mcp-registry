// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Wire protocol of the code runner: messages, checks and limits shared by the service and the engine.

/// The version of Monty the runner is built on, reported by `/healthz`. A test compares it with the
/// `monty` package in `Cargo.lock`.
pub const ENGINE_VERSION: &str = "1.7.0";
