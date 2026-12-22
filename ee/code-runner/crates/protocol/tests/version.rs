// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The engine version the runner reports must be the Monty version Cargo.lock pins.

use code_runner_protocol::ENGINE_VERSION;

#[test]
fn engine_version_matches_lock() {
    let lock = std::fs::read_to_string(concat!(env!("CARGO_MANIFEST_DIR"), "/../../Cargo.lock"))
        .expect("Cargo.lock is readable");
    let mut version = None;
    let mut lines = lock.lines();
    while let Some(line) = lines.next() {
        if line == "name = \"monty\"" {
            let v = lines.next().expect("a version line follows the name");
            version = v
                .strip_prefix("version = \"")
                .and_then(|v| v.strip_suffix('"'))
                .map(str::to_owned);
            break;
        }
    }
    assert_eq!(version.as_deref(), Some(ENGINE_VERSION));
}
