// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Landlock, best effort: a ruleset that handles every file system right of the ABI and has no
//! rule, so no file can be opened, read, written or run; from ABI 4 TCP bind and connect are
//! denied too, and from ABI 6 signals and abstract unix sockets are scoped to the sandbox.

use code_runner_protocol::line::Layer;
use landlock::{
    ABI, Access, AccessFs, AccessNet, CompatLevel, Compatible, Ruleset, RulesetAttr, RulesetStatus,
    Scope,
};

/// The newest ABI the sandbox is written and tested for. An older kernel enforces part of it (the
/// layer is partial); a kernel without Landlock none (off).
const ABI_TESTED: ABI = ABI::V6;

/// Restricts the calling thread and the threads it creates afterwards.
pub fn restrict() -> Layer {
    let status = Ruleset::default()
        .set_compatibility(CompatLevel::BestEffort)
        .handle_access(AccessFs::from_all(ABI_TESTED))
        .and_then(|r| r.handle_access(AccessNet::from_all(ABI_TESTED)))
        .and_then(|r| r.scope(Scope::from_all(ABI_TESTED)))
        .and_then(Ruleset::create)
        .and_then(|r| r.restrict_self());
    match status.map(|s| s.ruleset) {
        Ok(RulesetStatus::FullyEnforced) => Layer::On,
        Ok(RulesetStatus::PartiallyEnforced) => Layer::Partial,
        Ok(RulesetStatus::NotEnforced) => Layer::Off,
        Err(_) => Layer::Failed,
    }
}
