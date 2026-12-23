// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The runner as a command: its configuration errors, its commands and its health check.

mod common;

use std::{
    io::{BufRead, BufReader},
    process::{Command, Output, Stdio},
};

fn run(args: &[&str], env: &[(&str, &str)]) -> Output {
    Command::new(env!("CARGO_BIN_EXE_code-runner"))
        .args(args)
        .env_clear()
        .envs(env.iter().copied())
        .stdin(Stdio::null())
        .output()
        .expect("run")
}

#[test]
fn a_bad_configuration_is_one_line_on_stderr_and_exit_1() {
    let file = std::env::temp_dir().join(format!("code-runner-token-{}", std::process::id()));
    std::fs::write(&file, format!("{}\n", common::TOKEN)).expect("token file");
    let file = file.to_string_lossy().into_owned();
    let cases: [(&[(&str, &str)], &str); 6] = [
        (
            &[],
            "code-runner: set exactly one of CODE_RUNNER_TOKEN and CODE_RUNNER_TOKEN_FILE",
        ),
        (
            &[("CODE_RUNNER_TOKEN", "short")],
            "code-runner: the code runner token must be at least 32 bytes",
        ),
        (
            &[
                ("CODE_RUNNER_TOKEN", common::TOKEN),
                ("CODE_RUNNER_TOKEN_FILE", &file),
            ],
            "code-runner: set exactly one of CODE_RUNNER_TOKEN and CODE_RUNNER_TOKEN_FILE",
        ),
        (
            &[("CODE_RUNNER_TOKEN", common::TOKEN), ("PORT", "x")],
            "code-runner: PORT must be an integer from 1 to 65535",
        ),
        (
            &[
                ("CODE_RUNNER_TOKEN", common::TOKEN),
                ("CODE_RUNNER_WORKERS", "4097"),
            ],
            "code-runner: CODE_RUNNER_WORKERS must be an integer from 1 to 4096",
        ),
        (
            &[
                ("CODE_RUNNER_TOKEN", common::TOKEN),
                ("CODE_RUNNER_REQUIRE_LANDLOCK", "yes"),
            ],
            "code-runner: CODE_RUNNER_REQUIRE_LANDLOCK must be 0 or 1",
        ),
    ];
    for (env, want) in cases {
        let out = run(&[], env);
        assert_eq!(out.status.code(), Some(1), "{want}");
        assert_eq!(String::from_utf8_lossy(&out.stderr).trim_end(), want);
        assert!(out.stdout.is_empty());
    }
}

#[test]
fn an_unknown_command_is_exit_2() {
    let out = run(&["nothing"], &[]);
    assert_eq!(out.status.code(), Some(2));
}

#[test]
fn health_is_0_with_a_runner_on_port_and_1_without() {
    let port = std::net::TcpListener::bind("127.0.0.1:0")
        .and_then(|l| l.local_addr())
        .expect("port")
        .port()
        .to_string();
    assert_eq!(run(&["health"], &[("PORT", &port)]).status.code(), Some(1));
    let mut child = Command::new(env!("CARGO_BIN_EXE_code-runner"))
        .env_clear()
        .env("PORT", &port)
        .env("CODE_RUNNER_TOKEN_FILE", {
            let file =
                std::env::temp_dir().join(format!("code-runner-health-{}", std::process::id()));
            std::fs::write(&file, format!("\u{feff} {}\n", common::TOKEN)).expect("token file");
            file
        })
        .stdout(Stdio::piped())
        .spawn()
        .expect("spawn");
    let mut out = BufReader::new(child.stdout.take().expect("stdout"));
    let mut line = String::new();
    while !line.contains(r#""event":"listening""#) {
        line.clear();
        assert!(
            out.read_line(&mut line).expect("read") > 0,
            "the runner exited"
        );
    }
    assert_eq!(run(&["health"], &[("PORT", &port)]).status.code(), Some(0));
    common::signal(child.id(), "TERM");
    assert_eq!(child.wait().expect("wait").code(), Some(0));
}

/// The runner started by a shell that first sets the limit on open files, soft then hard.
fn with_open_files(soft: u32, hard: u32, workers: &str, port: &str) -> Command {
    let mut c = Command::new("/bin/sh");
    c.args([
        "-c",
        &format!("ulimit -S -n {soft} && ulimit -H -n {hard} && exec \"$0\""),
        env!("CARGO_BIN_EXE_code-runner"),
    ])
    .env_clear()
    .env("CODE_RUNNER_TOKEN", common::TOKEN)
    .env("CODE_RUNNER_WORKERS", workers)
    .env("PORT", port)
    .stdin(Stdio::null());
    c
}

fn free_port() -> String {
    std::net::TcpListener::bind("127.0.0.1:0")
        .and_then(|l| l.local_addr())
        .expect("port")
        .port()
        .to_string()
}

// Security review M2: the runner raises its soft limit on open files to the hard one, and refuses
// to start when even the hard one is short of what its workers need.
#[test]
fn the_limit_on_open_files_is_raised_or_the_runner_refuses_to_start() {
    // 64 workers need 2 × 66 pipes + 192 connections + 32.
    let out = with_open_files(100, 200, "64", &free_port())
        .output()
        .expect("run");
    assert_eq!(out.status.code(), Some(1), "{out:?}");
    assert_eq!(
        String::from_utf8_lossy(&out.stderr).trim_end(),
        "code-runner: the limit on open files is 200, and 64 workers need 356: raise it (docker run --ulimit nofile=356)"
    );
    // 2 workers need 108, more than the soft 100: the runner starts only by raising it.
    let mut child = with_open_files(100, 400, "2", &free_port())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .expect("spawn");
    let mut out = BufReader::new(child.stdout.take().expect("stdout"));
    let mut line = String::new();
    while !line.contains(r#""event":"listening""#) {
        line.clear();
        assert!(
            out.read_line(&mut line).expect("read") > 0,
            "the runner exited: {:?}",
            child.wait_with_output()
        );
    }
    common::signal(child.id(), "TERM");
    assert_eq!(child.wait().expect("wait").code(), Some(0));
}

// The cost of the sandbox (a build with feature `probes` only): N runs one after another, the time
// to ready and the CPU of each.
#[cfg(feature = "probes")]
#[test]
fn bench_run_measures_runs() {
    let out = run(&["bench-run", "3"], &[]);
    assert_eq!(out.status.code(), Some(0), "{out:?}");
    let report: serde_json::Value = serde_json::from_slice(&out.stdout).expect("one JSON object");
    assert_eq!(report["runs"], 3);
    for field in ["readyP50Ms", "readyP95Ms", "cpuMsPerRun"] {
        assert!(report[field].as_f64().is_some(), "{field}: {report}");
    }
}

#[cfg(not(feature = "probes"))]
#[test]
fn bench_run_is_not_in_a_build_without_probes() {
    assert_eq!(run(&["bench-run", "1"], &[]).status.code(), Some(2));
}
