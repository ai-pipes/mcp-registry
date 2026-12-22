// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Stopping: a drain that lets runs end, refuses new ones and reports itself full; runs cut at the
//! end of the drain; a late stop and a second signal that end it at once (the TypeScript runner's
//! service.test.ts, in process and as a process). The process tests that start runs need a key it
//! takes: they run in the build with the test keys (cargo test --features test-keys).

mod common;

use std::{
    io::{BufRead, BufReader},
    process::{Command, Stdio},
    time::{Duration, Instant},
};

use code_runner::drain::Stopping;
use common::{Req, runner, runner_with, start};
use serde_json::json;

fn stopping(drain: u64, late: u64) -> Stopping {
    Stopping {
        drain: Duration::from_millis(drain),
        late: Duration::from_millis(late),
    }
}

#[tokio::test]
async fn one_signal_with_nothing_running_stops_at_once() {
    let r = runner().await;
    let processes = r.service.processes();
    assert!(!processes.is_empty());
    let t0 = Instant::now();
    r.service.signal();
    let logs = r.logs.clone();
    assert_eq!(r.service.exited().await, 0);
    assert!(t0.elapsed() < Duration::from_secs(2));
    let logs = logs.lock().expect("logs").join("\n");
    assert!(logs.contains(r#""event":"stopping","busy":0"#), "{logs}");
    assert!(logs.contains(r#""event":"stopped"}"#), "{logs}");
    assert!(common::within(1000, || processes.iter().all(|p| !common::alive(*p))).await);
}

#[tokio::test]
async fn a_draining_runner_refuses_new_runs_reports_itself_full_and_lets_a_run_end() {
    let r = runner().await;
    let (m, id) = start("result = f()");
    r.post(&m).await;
    r.service.signal();
    assert!(common::within(1000, || r.logs().contains(r#""event":"stopping","busy":1"#)).await);
    let ready = r.request("GET", "/readyz", Req::new().no_auth()).await;
    assert_eq!(ready.status, 503);
    assert_eq!(ready.json(), json!({"error": "the runner is stopping"}));
    // A stopping runner reports itself full, so gateways that pick by load pass it by.
    assert_eq!(ready.load(), "2/2");
    let refused = r.post(&start("result = 1").0).await;
    assert_eq!(refused.status, 429);
    assert_eq!(refused.json(), json!({"error": "the runner is stopping"}));
    assert_eq!(refused.load(), "2/2");
    let metrics = r.request("GET", "/metrics", Req::new().no_auth()).await;
    assert_eq!(metrics.load(), "2/2");
    let done = r
        .resume(&id, r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#)
        .await;
    assert_eq!(done.json(), json!({"type": "done", "result": 1}));
    let logs = r.logs.clone();
    assert_eq!(r.service.exited().await, 0);
    assert!(
        logs.lock()
            .expect("logs")
            .join("\n")
            .contains(r#""event":"stopped"}"#)
    );
}

#[tokio::test]
async fn at_the_end_of_the_drain_paused_runs_and_runs_in_a_step_are_cancelled() {
    let r = runner_with(|o| o.stopping = stopping(500, 5000)).await;
    let (paused, _) = start("result = f()");
    r.post(&paused).await;
    // One power Monty computes for seconds without a look at its clock.
    let (stuck, _) = start("x = 7**30000000\nresult = 1");
    let in_step = tokio::spawn({
        let addr = r.addr();
        async move {
            common::request(
                addr,
                "POST",
                "/v1/runs",
                Req::new().body(stuck).licence(common::GOOD_KEY),
            )
            .await
        }
    });
    tokio::time::sleep(Duration::from_millis(200)).await;
    let t0 = Instant::now();
    r.service.signal();
    let logs = r.logs.clone();
    let processes = r.service.processes();
    assert_eq!(r.service.exited().await, 0);
    assert!(
        t0.elapsed() < Duration::from_millis(500 + 2500),
        "{:?}",
        t0.elapsed()
    );
    let step = in_step.await.expect("in step");
    if step.status == 200 {
        assert_eq!(
            step.json(),
            json!({"type": "failed", "kind": "runtime", "message": "The run was cancelled."})
        );
    }
    let logs = logs.lock().expect("logs").join("\n");
    assert_eq!(logs.matches(r#""kind":"cancelled""#).count(), 2, "{logs}");
    assert!(common::within(1000, || processes.iter().all(|p| !common::alive(*p))).await);
}

#[tokio::test]
async fn a_stop_past_drain_and_late_kills_everything_and_exits_1() {
    // A process that never closes: its cancel waits 2 s, past the stop's 300 ms.
    let stuck = common::fake(&format!(
        "{}\nread -r l\n{}\nexec /bin/sleep 1000",
        common::READY,
        common::CALL
    ));
    let r = runner_with(|o| {
        o.run_bin = stuck;
        o.stopping = stopping(200, 100);
    })
    .await;
    r.post(&start("result = f()").0).await;
    let processes = r.service.processes();
    let t0 = Instant::now();
    r.service.signal();
    let logs = r.logs.clone();
    assert_eq!(r.service.exited().await, 1);
    assert!(
        t0.elapsed() < Duration::from_millis(1000),
        "{:?}",
        t0.elapsed()
    );
    assert!(
        logs.lock()
            .expect("logs")
            .join("\n")
            .contains(r#""event":"stopped late"}"#)
    );
    assert!(common::within(1000, || processes.iter().all(|p| !common::alive(*p))).await);
}

#[tokio::test]
async fn a_second_signal_stops_at_once_and_exits_1() {
    let r = runner().await;
    let (stuck, _) = start("x = 7**30000000\nresult = 1");
    let _in_step = tokio::spawn({
        let addr = r.addr();
        async move {
            common::request(
                addr,
                "POST",
                "/v1/runs",
                Req::new().body(stuck).licence(common::GOOD_KEY),
            )
            .await
        }
    });
    tokio::time::sleep(Duration::from_millis(300)).await;
    r.service.signal();
    tokio::time::sleep(Duration::from_millis(100)).await;
    let processes = r.service.processes();
    let t0 = Instant::now();
    r.service.signal();
    let logs = r.logs.clone();
    assert_eq!(r.service.exited().await, 1);
    assert!(t0.elapsed() < Duration::from_millis(1000));
    assert!(
        logs.lock()
            .expect("logs")
            .join("\n")
            .contains(r#""event":"stopped at once"}"#)
    );
    assert!(common::within(1000, || processes.iter().all(|p| !common::alive(*p))).await);
}

/// The runner as a process on a free port, and its stdout once it listens.
fn spawn_runner() -> (
    std::process::Child,
    u16,
    BufReader<std::process::ChildStdout>,
) {
    let port = std::net::TcpListener::bind("127.0.0.1:0")
        .and_then(|l| l.local_addr())
        .expect("port")
        .port();
    let mut child = Command::new(env!("CARGO_BIN_EXE_code-runner"))
        .arg("serve")
        .env_clear()
        .env("PORT", port.to_string())
        .env("CODE_RUNNER_TOKEN", common::TOKEN)
        .env("CODE_RUNNER_WORKERS", "2")
        .stdout(Stdio::piped())
        .stderr(Stdio::inherit())
        .spawn()
        .expect("spawn");
    let mut out = BufReader::new(child.stdout.take().expect("stdout"));
    let mut line = String::new();
    loop {
        line.clear();
        assert!(
            out.read_line(&mut line).expect("read") > 0,
            "the runner exited"
        );
        if line.contains(r#""event":"listening""#) {
            assert!(line.starts_with(r#"{"time":""#));
            assert!(
                line.contains(&format!(r#""port":{port},"workers":2"#)),
                "{line}"
            );
            break;
        }
    }
    (child, port, out)
}

#[test]
fn as_a_process_one_sigterm_with_nothing_running_exits_0() {
    let (mut child, _, out) = spawn_runner();
    let t0 = Instant::now();
    common::signal(child.id(), "TERM");
    let status = child.wait().expect("wait");
    assert_eq!(status.code(), Some(0));
    assert!(t0.elapsed() < Duration::from_secs(2));
    let rest: Vec<String> = out.lines().map_while(Result::ok).collect();
    assert!(
        rest.iter()
            .any(|l| l.contains(r#""event":"stopping","busy":0"#)),
        "{rest:?}"
    );
    assert!(
        rest.iter().any(|l| l.contains(r#""event":"stopped"}"#)),
        "{rest:?}"
    );
}

/// A start as the process answers it, with the licence header `key` when there is one.
fn start_as_a_process(port: u16, key: Option<&str>) -> common::Answer {
    let addr = std::net::SocketAddr::from(([127, 0, 0, 1], port));
    let (m, _) = start("result = 1");
    let mut req = Req::new().body(m);
    if let Some(key) = key {
        req = req.licence(key);
    }
    let rt = tokio::runtime::Runtime::new().expect("runtime");
    rt.block_on(common::request(addr, "POST", "/v1/runs", req))
}

// Built with the issuer's keys, the process refuses a key the test pair signed.
#[cfg(not(feature = "test-keys"))]
#[test]
fn as_a_process_it_takes_only_the_issuers_keys() {
    let (mut child, port, _out) = spawn_runner();
    let test_signed = common::licences::issue(&[]);
    for (key, reason) in [
        (None, "missing"),
        (Some(""), "missing"),
        (Some(test_signed.as_str()), "invalid"),
    ] {
        let a = start_as_a_process(port, key);
        assert_eq!(a.status, 403);
        assert_eq!(a.json(), json!({ "error": format!("licence: {reason}") }));
    }
    common::signal(child.id(), "TERM");
    assert_eq!(child.wait().expect("wait").code(), Some(0));
}

// Built with the test keys (the feature test-keys), the process takes a key the test pair signed
// while it is good, and refuses it past its grace.
#[cfg(feature = "test-keys")]
#[test]
fn as_a_process_built_with_test_keys_it_takes_a_test_licence() {
    use common::licences::{DAY, issue};
    let (mut child, port, _out) = spawn_runner();
    let a = start_as_a_process(
        port,
        Some(&issue(&[("exp", Some(json!("2099-01-01T00:00:00Z")))])),
    );
    assert_eq!(a.status, 200, "{}", a.text);
    assert_eq!(a.json(), json!({"type": "done", "result": 1}));
    let old = issue(&[
        ("iat", Some(json!("2000-01-01T00:00:00Z"))),
        ("exp", Some(json!(946_684_800_000_i64 + 365 * DAY))),
    ]);
    let a = start_as_a_process(port, Some(&old));
    assert_eq!(a.status, 403);
    assert_eq!(a.json(), json!({"error": "licence: expired"}));
    common::signal(child.id(), "TERM");
    assert_eq!(child.wait().expect("wait").code(), Some(0));
}

// A run stuck in a loop holds the drain the first SIGTERM starts; the second one ends the process
// at once, with status 1.
#[cfg(feature = "test-keys")]
#[test]
fn as_a_process_a_second_sigterm_stops_a_stuck_run_and_exits_1() {
    use std::io::Write;
    let (mut child, port, mut out) = spawn_runner();
    let key = common::licences::issue(&[("exp", Some(json!("2099-01-01T00:00:00Z")))]);
    let (m, _) = start("while True:\n    pass\n");
    let r = Req::new().body(m).licence(&key);
    // Sent, never read: the run holds its worker until the process ends.
    let mut stream = std::net::TcpStream::connect(("127.0.0.1", port)).expect("connect");
    stream
        .write_all(common::head("POST", "/v1/runs", &r).as_bytes())
        .expect("head");
    stream.write_all(&r.body).expect("body");
    std::thread::sleep(Duration::from_millis(300));
    common::signal(child.id(), "TERM");
    let mut line = String::new();
    loop {
        line.clear();
        assert!(
            out.read_line(&mut line).expect("read") > 0,
            "the runner exited"
        );
        if line.contains(r#""event":"stopping""#) {
            assert!(line.contains(r#""busy":1"#), "{line}");
            break;
        }
    }
    let t0 = Instant::now();
    common::signal(child.id(), "TERM");
    let status = child.wait().expect("wait");
    assert_eq!(status.code(), Some(1));
    assert!(t0.elapsed() < Duration::from_secs(1), "{:?}", t0.elapsed());
    let rest: Vec<String> = out.lines().map_while(Result::ok).collect();
    assert!(
        rest.iter()
            .any(|l| l.contains(r#""event":"stopped at once"}"#)),
        "{rest:?}"
    );
    drop(stream);
}

// `code-runner licence-keys` prints the keys it builds in, as licence-keys.json holds them.
#[test]
fn as_a_process_it_prints_its_licence_keys() {
    let out = Command::new(env!("CARGO_BIN_EXE_code-runner"))
        .arg("licence-keys")
        .env_clear()
        .output()
        .expect("run");
    assert!(out.status.success());
    #[cfg(not(feature = "test-keys"))]
    let want = include_str!("../../../licence-keys.json");
    #[cfg(feature = "test-keys")]
    let want = include_str!("../../../licence-keys.test.json");
    assert_eq!(String::from_utf8_lossy(&out.stdout), want);
}

#[test]
fn as_a_process_sigint_stops_as_sigterm_does() {
    let (mut child, _, _out) = spawn_runner();
    common::signal(child.id(), "INT");
    assert_eq!(child.wait().expect("wait").code(), Some(0));
}
