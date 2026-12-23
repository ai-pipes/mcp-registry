// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The HTTP service on the real run process, on a free port: tokens, licences, bodies, the
//! protocol, the load header, metrics and timeouts (the TypeScript runner's server.test.ts).

mod common;

use std::time::{Duration, Instant};

use common::{GOOD_KEY, Req, runner, runner_with, start, start_with};
use serde_json::json;
use tokio::{
    io::{AsyncReadExt, AsyncWriteExt},
    net::TcpStream,
};

#[tokio::test]
async fn a_refused_licence_is_403_holds_no_worker_and_is_never_logged() {
    let r = runner().await;
    let (m, _) = start("result = 1");
    let cases = [
        (None, "missing"),
        (Some(""), "missing"),
        (Some("mrl1.c2VjcmV0LXBheWxvYWQ.c2VjcmV0LXNpZw"), "invalid"),
        (Some("no-feature"), "no_feature"),
        (Some("expired"), "expired"),
    ];
    for (n, (key, reason)) in cases.into_iter().enumerate() {
        let mut req = Req::new().body(&m);
        if let Some(key) = key {
            req = req.licence(key);
        }
        let a = r.request("POST", "/v1/runs", req).await;
        assert_eq!(a.status, 403, "{reason}");
        assert_eq!(a.json(), json!({"error": format!("licence: {reason}")}));
        assert_eq!(a.load(), "0/2");
        let metrics = r.metrics().await;
        let refused = format!(
            r#"code_runner_runs_refused_total{{reason="licence"}} {}"#,
            n + 1
        );
        assert!(metrics.contains(&refused), "{metrics}");
    }
    assert!(!r.logs().contains("c2VjcmV0"));
    assert!(
        r.logs()
            .contains(r#""event":"start refused","status":403,"reason":"licence missing""#)
    );
    r.stop().await;
}

#[tokio::test]
async fn the_licence_is_checked_before_busy_and_before_the_body() {
    let r = runner_with(|o| o.workers = 1).await;
    let (m, _) = start("result = f()");
    assert_eq!(r.post(&m).await.status, 200);
    let a = r.request("POST", "/v1/runs", Req::new().body("{")).await;
    assert_eq!(a.status, 403);
    let a = r
        .request("POST", "/v1/runs", Req::new().body("{").licence(GOOD_KEY))
        .await;
    assert_eq!(a.status, 429);
    assert_eq!(a.json(), json!({"error": "no free worker"}));
    r.stop().await;
}

#[tokio::test]
async fn no_token_or_a_wrong_one_is_401() {
    let r = runner().await;
    let a = r
        .request("POST", "/v1/runs", Req::new().no_auth().body("{}"))
        .await;
    assert_eq!(a.status, 401);
    assert_eq!(a.json(), json!({"error": "unauthorized"}));
    assert_eq!(a.load(), "0/2");
    let wrong = format!("Bearer {}x", common::TOKEN);
    let a = r
        .request("DELETE", "/v1/runs/x", Req::new().auth(&wrong))
        .await;
    assert_eq!(a.status, 401);
    let lower = format!("bearer {}", common::TOKEN);
    assert_eq!(
        r.request("DELETE", "/v1/runs/x", Req::new().auth(&lower))
            .await
            .status,
        401
    );
    r.stop().await;
}

#[tokio::test]
async fn an_invalid_body_is_400_with_the_pointer_its_segments_cut_to_64_characters() {
    let r = runner().await;
    let (m, _) = start("result = 1");
    let long = format!(r#"{{"{}":1,{}"#, "x".repeat(500), &m[1..]);
    let a = r.post(&long).await;
    assert_eq!(a.status, 400);
    let want = format!("invalid message: /{}…: not allowed", "x".repeat(64));
    assert_eq!(a.json(), json!({ "error": want }));

    let bad = m.replace(r#""cpuMs":10000"#, r#""cpuMs":"many""#);
    let a = r.post(&bad).await;
    assert_eq!(
        a.json(),
        json!({"error": "invalid message: /limits/cpuMs: expected an integer from 1 to 60000"})
    );
    for (name, ceiling) in [("cpuMs", 60000), ("idleMs", 600000)] {
        let (m, _) = start_with("result = 1", 10000, 130000);
        let m = m
            .replace(r#""cpuMs":10000"#, r#""cpuMs":CPU"#)
            .replace(r#""idleMs":130000"#, r#""idleMs":IDLE"#);
        let m = if name == "cpuMs" {
            m.replace("CPU", "60001").replace("IDLE", "130000")
        } else {
            m.replace("CPU", "10000").replace("IDLE", "600001")
        };
        let a = r.post(&m).await;
        assert_eq!(a.status, 400);
        let want =
            format!("invalid message: /limits/{name}: expected an integer from 1 to {ceiling}");
        assert_eq!(a.json(), json!({ "error": want }));
    }
    assert_eq!(r.service.busy(), 0);
    r.stop().await;
}

// The field was called script from 2026-12-18 to 2026-12-24: a gateway that still sends it is
// refused.
#[tokio::test]
async fn a_start_with_script_instead_of_code_is_400() {
    let r = runner().await;
    let (m, _) = start("result = 1");
    let a = r.post(&m.replace(r#""code":"#, r#""script":"#)).await;
    assert_eq!(
        a.json(),
        json!({"error": "invalid message: /code: missing"})
    );
    let a = r
        .post(&m.replace(r#""code":"#, r#""script":"x","code":"#))
        .await;
    assert_eq!(
        a.json(),
        json!({"error": "invalid message: /script: not allowed"})
    );
    let a = r.post("{").await;
    assert_eq!(a.status, 400);
    assert_eq!(a.json(), json!({"error": "the body is not JSON"}));
    r.stop().await;
}

#[tokio::test]
async fn bodies_past_their_limits_are_413() {
    let r = runner().await;
    let a = r.post(&" ".repeat(9 << 20)).await;
    assert_eq!(a.status, 413);
    assert_eq!(
        a.json(),
        json!({"error": "the body is larger than 8388608 bytes"})
    );
    assert_eq!(r.service.busy(), 0);
    let (m, id) = start("result = f()");
    r.post(&m).await;
    let big = format!(
        r#"{{"seq":1,"outcome":{{"ok":true,"value":"{}"}}}}"#,
        "a".repeat(7 << 20)
    );
    let a = r.resume(&id, &big).await;
    assert_eq!(a.status, 413);
    assert_eq!(
        a.json(),
        json!({"error": "the body is larger than 7340032 bytes"})
    );
    // The run is free again for the next resume.
    let a = r
        .resume(&id, r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#)
        .await;
    assert_eq!(a.json(), json!({"type": "done", "result": 1}));
    r.stop().await;
}

// The gateway's worst case: a tool answer of 2 MiB (its limit) of U+2028, three bytes each, which
// encoding/json escapes to six.
#[tokio::test]
async fn a_resume_of_2_mib_of_escaped_line_separators_is_taken() {
    let r = runner().await;
    let (m, id) = start("result = len(f())");
    r.post(&m).await;
    let count = (2 << 20) / 3;
    let body = format!(
        r#"{{"seq":1,"outcome":{{"ok":true,"value":"{}"}}}}"#,
        "\\u2028".repeat(count)
    );
    assert!(body.len() > 4 << 20);
    let a = r.resume(&id, &body).await;
    assert_eq!(a.status, 200);
    assert_eq!(a.json(), json!({"type": "done", "result": count}));
    r.stop().await;
}

/// A resume whose body never ends: only its headers and a first byte go out. Its status, if one
/// comes within 2 s, and the connection.
async fn stalled_resume(r: &common::Runner, id: &str) -> (Option<u16>, TcpStream) {
    let mut s = TcpStream::connect(r.addr()).await.expect("connect");
    let req = Req {
        length: Some(7 << 20),
        ..Req::new()
    };
    let head = common::head("POST", &format!("/v1/runs/{id}/resume"), &req);
    s.write_all(head.as_bytes()).await.expect("head");
    s.write_all(b"{").await.expect("byte");
    let mut buf = [0u8; 12];
    let status = match tokio::time::timeout(Duration::from_secs(2), s.read_exact(&mut buf)).await {
        Ok(Ok(_)) => std::str::from_utf8(&buf[9..12])
            .ok()
            .and_then(|s| s.parse().ok()),
        _ => None,
    };
    (status, s)
}

// The run is looked up before the body is read: a body for nobody is never held.
#[tokio::test]
async fn a_resume_of_an_unknown_run_is_404_before_its_body_arrives() {
    let r = runner().await;
    let (status, _s) = stalled_resume(&r, "00000000-0000-4000-8000-999999999999").await;
    assert_eq!(status, Some(404));
    r.stop().await;
}

// At most one resume body per paused run is read at once, so bodies in flight are bounded by the
// workers.
#[tokio::test]
async fn a_second_resume_while_one_is_arriving_is_409_before_its_body_arrives() {
    let r = runner().await;
    let (m, id) = start("result = f()");
    r.post(&m).await;
    let first = tokio::spawn({
        let addr = r.addr();
        let id = id.clone();
        async move {
            let mut s = TcpStream::connect(addr).await.expect("connect");
            let req = Req {
                length: Some(7 << 20),
                ..Req::new()
            };
            let head = common::head("POST", &format!("/v1/runs/{id}/resume"), &req);
            s.write_all(head.as_bytes()).await.expect("head");
            s.write_all(b"{").await.expect("byte");
            s
        }
    });
    let first = first.await.expect("first");
    tokio::time::sleep(Duration::from_millis(100)).await;
    let (second, _s) = stalled_resume(&r, &id).await;
    assert_eq!(second, Some(409));
    // A body that never came frees the run for the next resume.
    drop(first);
    tokio::time::sleep(Duration::from_millis(100)).await;
    let a = r
        .resume(&id, r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#)
        .await;
    assert_eq!(a.status, 200);
    assert_eq!(a.json(), json!({"type": "done", "result": 1}));
    r.stop().await;
}

#[tokio::test]
async fn start_call_resume_done() {
    let r = runner().await;
    let (m, id) = start("result = f(x=1) + 1");
    let first = r.post(&m).await;
    assert_eq!(first.status, 200);
    assert_eq!(
        first.json(),
        json!({"type": "call", "seq": 1, "function": "f", "arguments": {"x": 1}, "line": 1})
    );
    assert_eq!(first.header("content-type"), Some("application/json"));
    assert_eq!(first.load(), "1/2");
    let other = r
        .resume(&id, r#"{"seq":2,"outcome":{"ok":true,"value":1}}"#)
        .await;
    assert_eq!(other.status, 409);
    assert_eq!(
        other.json(),
        json!({"error": "the run waits for another seq"})
    );
    let last = r
        .resume(&id, r#"{"seq":1,"outcome":{"ok":true,"value":41}}"#)
        .await;
    assert_eq!(last.json(), json!({"type": "done", "result": 42}));
    assert_eq!(last.load(), "0/2");
    assert_eq!(r.post(&m).await.status, 200);
    assert!(!r.logs().contains("f(x=1)"));
    r.stop().await;
}

#[tokio::test]
async fn a_tool_error_reaches_the_script() {
    let r = runner().await;
    let script = "try:\n    f()\n    result = 0\nexcept RuntimeError as e:\n    result = str(e)";
    let (m, id) = start(script);
    r.post(&m).await;
    let a = r
        .resume(
            &id,
            r#"{"seq":1,"outcome":{"ok":false,"message":"no such thing"}}"#,
        )
        .await;
    assert_eq!(a.json(), json!({"type": "done", "result": "no such thing"}));
    r.stop().await;
}

#[tokio::test]
async fn a_repeated_run_id_is_409() {
    let r = runner().await;
    let (m, _) = start("result = f()");
    r.post(&m).await;
    let a = r.post(&m).await;
    assert_eq!(a.status, 409);
    assert_eq!(a.json(), json!({"error": "the run id is in use"}));
    r.stop().await;
}

#[tokio::test]
async fn integers_past_2_53_keep_their_digits_both_ways() {
    let r = runner().await;
    let (m, _) = start("result = [2**60, -(2**70)]");
    let a = r.post(&m).await;
    assert_eq!(
        a.text,
        r#"{"type":"done","result":[1152921504606846976,-1180591620717411303424]}"#
    );
    let (m, id) = start("x = f()\nresult = [x[\"id\"], x[\"id\"] + 1, x[\"n\"]]");
    r.post(&m).await;
    let body = r#"{"seq":1,"outcome":{"ok":true,"value":{"id":9007199254740993,"n":-123456789012345678901234567890}}}"#;
    let a = r.resume(&id, body).await;
    assert_eq!(
        a.text,
        r#"{"type":"done","result":[9007199254740993,9007199254740994,-123456789012345678901234567890]}"#
    );
    r.stop().await;
}

// The engine writes integers of up to 4300 digits exactly, past a double's range too: as a result
// and as a call's argument they pass the runner's check of the step.
#[tokio::test]
async fn integers_past_doubles_from_the_engine_keep_their_digits() {
    let r = runner().await;
    let (m, _) = start("result = [10**4299, -(10**4300 - 1)]");
    let a = r.post(&m).await;
    assert_eq!(a.status, 200, "{}", a.text);
    assert_eq!(
        a.text,
        format!(
            r#"{{"type":"done","result":[1{},-{}]}}"#,
            "0".repeat(4299),
            "9".repeat(4300)
        )
    );
    let (m, _) = start("result = f(n=10**400)");
    let a = r.post(&m).await;
    assert_eq!(a.status, 200, "{}", a.text);
    assert_eq!(
        a.text,
        format!(
            r#"{{"type":"call","seq":1,"function":"f","arguments":{{"n":1{}}},"line":1}}"#,
            "0".repeat(400)
        )
    );
    r.stop().await;
}

// serde_json's own marker keys are ordinary keys of a tool answer and of a result.
#[tokio::test]
async fn serde_marker_keys_are_ordinary_keys() {
    let r = runner().await;
    for key in [
        "$serde_json::private::Number",
        "$serde_json::private::RawValue",
    ] {
        let (m, id) = start("result = f()");
        r.post(&m).await;
        let body = format!(r#"{{"seq":1,"outcome":{{"ok":true,"value":{{"{key}":"1"}}}}}}"#);
        let a = r.resume(&id, &body).await;
        assert_eq!(a.status, 200, "{}", a.text);
        // Compared as text: the test's own serde_json would read the marker.
        assert_eq!(
            a.text,
            format!(r#"{{"type":"done","result":{{"{key}":"1"}}}}"#)
        );
    }
    r.stop().await;
}

#[tokio::test]
async fn a_tool_answer_past_doubles_is_400_and_a_deep_one_reaches_the_engine() {
    let r = runner().await;
    let (m, id) = start("result = f()");
    r.post(&m).await;
    let a = r
        .resume(&id, r#"{"seq":1,"outcome":{"ok":true,"value":1e400}}"#)
        .await;
    assert_eq!(a.status, 400);
    assert_eq!(
        a.json(),
        json!({"error": "invalid message: /outcome/value: expected a JSON value"})
    );
    let deep = format!(
        r#"{{"seq":1,"outcome":{{"ok":true,"value":{}{}}}}}"#,
        "[".repeat(10_000),
        "]".repeat(10_000)
    );
    let a = r.resume(&id, &deep).await;
    assert_eq!(a.status, 200, "{}", a.text);
    assert_eq!(
        a.json(),
        json!({"type": "failed", "kind": "runtime", "message": "RuntimeError: the answer is nested deeper than 512 levels", "line": 1})
    );
    // The runner goes on.
    assert_eq!(
        r.post(&start("result = 1").0).await.json(),
        json!({"type": "done", "result": 1})
    );
    r.stop().await;
}

// A script that calls a function again and again with an argument the engine refuses (it holds a
// set) and is nearly 2 MiB: each refusal costs the engine work it does not count as the script's.
// The step still ends at its deadline, and other runs go on meanwhile.
#[tokio::test]
async fn delete_of_an_unknown_run_is_204_and_of_a_paused_one_frees_its_worker() {
    let r = runner().await;
    let a = r.request("DELETE", "/v1/runs/nothing", Req::new()).await;
    assert_eq!(a.status, 204);
    assert_eq!(a.text, "");
    let (m, id) = start("result = f()");
    r.post(&m).await;
    assert_eq!(r.service.busy(), 1);
    assert_eq!(
        r.request("DELETE", &format!("/v1/runs/{id}"), Req::new())
            .await
            .status,
        204
    );
    assert!(common::within(3000, || r.service.busy() == 0).await);
    let a = r
        .resume(&id, r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#)
        .await;
    assert_eq!(a.status, 404);
    assert_eq!(a.json(), json!({"error": "unknown run"}));
    assert!(
        r.metrics()
            .await
            .contains(r#"code_runner_run_duration_seconds_count{kind="cancelled"} 1"#)
    );
    r.stop().await;
}

#[tokio::test]
async fn a_run_left_idle_is_gone_404() {
    let r = runner().await;
    let (m, id) = start_with("result = f()", 10000, 50);
    r.post(&m).await;
    tokio::time::sleep(Duration::from_millis(150)).await;
    assert!(common::within(2000, || r.service.busy() == 0).await);
    let a = r
        .resume(&id, r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#)
        .await;
    assert_eq!(a.status, 404);
    assert_eq!(a.load(), "0/2");
    assert!(
        r.metrics()
            .await
            .contains(r#"code_runner_run_duration_seconds_count{kind="expired"} 1"#)
    );
    assert!(r.logs().contains(&format!(
        r#""event":"run ended","runId":"{id}","kind":"expired","ms":"#
    )));
    r.stop().await;
}

#[tokio::test]
async fn no_free_worker_is_429_with_the_load() {
    let r = runner().await;
    r.post(&start("result = f()").0).await;
    r.post(&start("result = f()").0).await;
    let a = r.post(&start("result = 1").0).await;
    assert_eq!(a.status, 429);
    assert_eq!(a.json(), json!({"error": "no free worker"}));
    assert_eq!(a.load(), "2/2");
    let metrics = r.metrics().await;
    assert!(metrics.contains(r#"code_runner_runs_refused_total{reason="busy"} 1"#));
    assert!(metrics.contains("code_runner_workers_busy 2"));
    assert!(metrics.contains("code_runner_runs_started_total 2"));
    r.stop().await;
}

#[tokio::test]
async fn an_unknown_path_is_404_with_the_load() {
    let r = runner().await;
    for (method, path) in [
        ("GET", "/nothing"),
        ("GET", "/v1/runs"),
        ("PUT", "/v1/runs/x"),
        ("GET", "/healthz/"),
    ] {
        let a = r.request(method, path, Req::new()).await;
        assert_eq!(a.status, 404, "{method} {path}");
        assert_eq!(a.json(), json!({"error": "not found"}));
        assert_eq!(a.load(), "0/2");
    }
    r.stop().await;
}

#[tokio::test]
async fn health_metrics_and_readiness() {
    let r = runner().await;
    let a = r.request("GET", "/healthz", Req::new().no_auth()).await;
    assert_eq!(
        a.json(),
        json!({"protocol": 1, "engine": "monty", "engineVersion": "1.7.0"})
    );
    let a = r.request("GET", "/metrics", Req::new().no_auth()).await;
    assert_eq!(a.status, 200);
    assert_eq!(
        a.header("content-type"),
        Some("text/plain; version=0.0.4; charset=utf-8")
    );
    for name in [
        "code_runner_workers_busy",
        "code_runner_workers_total",
        "code_runner_runs_started_total",
        "code_runner_runs_refused_total",
        "code_runner_run_duration_seconds",
        "code_runner_sandbox_layer",
        "code_runner_run_process_signals_total",
    ] {
        assert!(a.text.contains(&format!("# TYPE {name} ")), "{name}");
    }
    assert!(
        a.text
            .contains(r#"code_runner_run_duration_seconds_bucket{kind="done",le="130"} 0"#)
    );
    // The required layers are on on Linux (Landlock is as the kernel has it), off elsewhere.
    let (on, n) = if cfg!(target_os = "linux") {
        ("on", 1)
    } else {
        ("off", 0)
    };
    assert!(a.text.contains(&format!(
        r#"code_runner_sandbox_layer{{layer="seccomp"}} {n}"#
    )));
    assert!(r.logs().contains(&format!(
        r#""event":"sandbox","layers":{{"no_new_privs":"{on}","seccomp":"{on}","landlock":"#
    )));
    let (m, id) = start("result = f()");
    r.post(&m).await;
    let ready = r.request("GET", "/readyz", Req::new().no_auth()).await;
    assert_eq!(ready.status, 200);
    assert_eq!(ready.json(), json!({"busy": 1, "workers": 2}));
    assert_eq!(ready.load(), "1/2");
    r.request("DELETE", &format!("/v1/runs/{id}"), Req::new())
        .await;
    r.stop().await;
}

#[tokio::test]
async fn a_connection_idle_longer_than_the_headers_timeout_still_takes_a_request() {
    let r = runner_with(|o| o.timeouts.headers = Duration::from_millis(300)).await;
    let mut s = TcpStream::connect(r.addr()).await.expect("connect");
    let get = b"GET /readyz HTTP/1.1\r\nHost: x\r\n\r\n";
    for _ in 0..2 {
        s.write_all(get).await.expect("write");
        let mut buf = vec![0u8; 4096];
        let n = s.read(&mut buf).await.expect("read");
        assert!(
            buf[..n].starts_with(b"HTTP/1.1 200"),
            "{}",
            String::from_utf8_lossy(&buf[..n])
        );
        tokio::time::sleep(Duration::from_millis(1000)).await;
    }
    r.stop().await;
}

/// How long until the server closes a connection on which `sent` went out.
async fn closed_after(r: &common::Runner, sent: &[u8]) -> (Duration, Vec<u8>) {
    let t0 = Instant::now();
    let mut s = TcpStream::connect(r.addr()).await.expect("connect");
    s.write_all(sent).await.expect("write");
    let mut got = Vec::new();
    let _ = tokio::time::timeout(Duration::from_secs(5), s.read_to_end(&mut got)).await;
    (t0.elapsed(), got)
}

// Node checked these timeouts on its own clock; the check runs with short timeouts instead.
#[tokio::test]
async fn a_client_that_does_not_finish_its_headers_is_cut_off() {
    let r = runner_with(|o| o.timeouts.headers = Duration::from_millis(300)).await;
    let (t, got) = closed_after(&r, b"POST /v1/runs HTTP/1.1\r\nHost: x\r\n").await;
    assert!(
        t >= Duration::from_millis(300) && t < Duration::from_millis(1300),
        "{t:?}"
    );
    assert!(got.is_empty());
    r.stop().await;
}

#[tokio::test]
async fn a_client_that_does_not_finish_its_body_is_cut_off() {
    let r = runner_with(|o| o.timeouts.request = Duration::from_millis(500)).await;
    let (m, _) = start("result = 1");
    let req = Req {
        length: Some(m.len() + 10),
        ..Req::new().licence(GOOD_KEY)
    };
    let mut sent = common::head("POST", "/v1/runs", &req).into_bytes();
    sent.extend_from_slice(m.as_bytes());
    let (t, got) = closed_after(&r, &sent).await;
    assert!(
        t >= Duration::from_millis(500) && t < Duration::from_millis(1500),
        "{t:?}"
    );
    assert!(got.is_empty(), "{}", String::from_utf8_lossy(&got));
    assert_eq!(r.service.busy(), 0);
    r.stop().await;
}

#[tokio::test]
async fn an_idle_connection_is_closed_after_the_keep_alive() {
    let r = runner_with(|o| o.timeouts.keep_alive = Duration::from_millis(400)).await;
    let (t, got) = closed_after(&r, b"GET /healthz HTTP/1.1\r\nHost: x\r\n\r\n").await;
    assert!(got.starts_with(b"HTTP/1.1 200"));
    assert!(
        t >= Duration::from_millis(400) && t < Duration::from_millis(1400),
        "{t:?}"
    );
    r.stop().await;
}

#[tokio::test]
async fn the_defaults_are_the_typescript_runners() {
    let t = code_runner::server::Timeouts::default();
    assert_eq!(t.headers, Duration::from_secs(10));
    assert_eq!(t.request, Duration::from_secs(30));
    assert_eq!(t.keep_alive, Duration::from_secs(65));
    let s = code_runner::drain::Stopping::default();
    assert_eq!(s.drain, Duration::from_secs(130));
}

// hyper starts its own header timer, 30 s by default, on every idle kept-alive connection: that
// is the gateway's idle timeout, the race the runner's 65 s avoids. The clock is tokio's, paused,
// and moved only by `advance`: a task that always yields keeps the runtime from moving it on its
// own while sockets are waited on. No run processes are needed.
#[tokio::test(start_paused = true)]
async fn an_idle_connection_outlives_hypers_own_header_timer() {
    let busy = tokio::spawn(async {
        loop {
            tokio::task::yield_now().await;
        }
    });
    let r = runner_with(|o| o.run_bin = "/nonexistent/code-runner-run".into()).await;
    let mut s = TcpStream::connect(r.addr()).await.expect("connect");
    let get = b"GET /healthz HTTP/1.1\r\nHost: x\r\n\r\n";
    for n in 0..3 {
        s.write_all(get).await.expect("write");
        let mut buf = vec![0u8; 4096];
        let got = s.read(&mut buf).await.expect("read");
        assert!(
            buf[..got].starts_with(b"HTTP/1.1 200"),
            "request {n}: {:?}",
            String::from_utf8_lossy(&buf[..got])
        );
        // Past hyper's 30 s, short of the runner's 65 s.
        tokio::time::advance(Duration::from_secs(40)).await;
        for _ in 0..100 {
            tokio::task::yield_now().await;
        }
    }
    // And the runner's own keep-alive still closes it.
    tokio::time::advance(Duration::from_secs(30)).await;
    let mut buf = [0u8; 16];
    assert_eq!(s.read(&mut buf).await.expect("read"), 0);
    busy.abort();
    r.stop().await;
}

// Security review M2: at most workers × 2 + 64 connections are open at once; one past it waits to
// be accepted until another closes.
#[tokio::test]
async fn connections_past_the_cap_wait_until_one_closes() {
    let r = runner_with(|o| o.workers = 1).await;
    let cap = code_runner::procs::connections(1);
    assert_eq!(cap, 66);
    let mut idle = Vec::new();
    for _ in 0..cap {
        idle.push(TcpStream::connect(r.addr()).await.expect("connect"));
    }
    // Every one of them is accepted before the next comes.
    tokio::time::sleep(Duration::from_millis(300)).await;
    let addr = r.addr();
    let waiting = tokio::spawn(async move {
        common::request(addr, "GET", "/healthz", Req::new().no_auth()).await
    });
    tokio::time::sleep(Duration::from_millis(500)).await;
    assert!(
        !waiting.is_finished(),
        "a connection past the cap was served"
    );
    drop(idle.pop());
    let a = tokio::time::timeout(Duration::from_secs(5), waiting)
        .await
        .expect("served once a connection closed")
        .expect("request");
    assert_eq!(a.status, 200);
    drop(idle);
    r.stop().await;
}
