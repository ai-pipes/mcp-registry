// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The run processes: deadlines, failures and spares, and how the system sees them. Each run gets a
//! process of its own, every process is waited for, and (on Linux) each starts with an empty
//! environment, leads its own process group and is the first the OOM killer takes (the TypeScript
//! runner's processes.test.ts).

mod common;

use std::{
    collections::BTreeSet,
    time::{Duration, Instant},
};

use common::{GOOD_KEY, Req, request, runner, runner_with, start, start_with};
use serde_json::json;

#[tokio::test]
async fn starts_at_once_each_get_a_process_of_their_own() {
    let r = runner().await;
    let (a, b) = (start("result = f()"), start("result = f()"));
    let before: BTreeSet<u32> = r.service.processes().into_iter().collect();
    let (x, y) = tokio::join!(r.post(&a.0), r.post(&b.0));
    assert_eq!(x.json()["type"], "call");
    assert_eq!(y.json()["type"], "call");
    let after: BTreeSet<u32> = r.service.processes().into_iter().collect();
    // Two runs and two new spares.
    assert!(after.len() >= 4, "{after:?}");
    let x = r
        .resume(&a.1, r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#)
        .await;
    let y = r
        .resume(&b.1, r#"{"seq":1,"outcome":{"ok":true,"value":2}}"#)
        .await;
    assert_eq!(x.json(), json!({"type": "done", "result": 1}));
    assert_eq!(y.json(), json!({"type": "done", "result": 2}));
    assert!(before.iter().all(|p| !r.service.processes().contains(p)));
    r.stop().await;
}

#[tokio::test]
async fn every_process_is_waited_for_none_is_left_a_zombie() {
    let r = runner().await;
    let mut seen = BTreeSet::new();
    for n in 0..30 {
        seen.extend(r.service.processes());
        let script = if n % 3 == 0 {
            "result = f()"
        } else {
            "result = 1"
        };
        let (m, id) = start(script);
        r.post(&m).await;
        if n % 3 == 0 {
            if n % 2 == 0 {
                r.resume(&id, r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#)
                    .await;
            } else {
                r.request("DELETE", &format!("/v1/runs/{id}"), common::Req::new())
                    .await;
            }
        }
    }
    assert!(common::within(3000, || r.service.busy() == 0).await);
    let live: BTreeSet<u32> = r.service.processes().into_iter().collect();
    // A process that has ended and been waited for is gone; a zombie would still answer kill -0.
    let left: Vec<u32> = seen
        .iter()
        .copied()
        .filter(|p| !live.contains(p) && common::alive(*p))
        .collect();
    assert!(left.is_empty(), "{left:?}");
    assert!(live.len() <= 2, "{live:?}");
    r.stop().await;
    assert!(common::within(1000, || live.iter().all(|p| !common::alive(*p))).await);
}

#[tokio::test]
async fn a_run_that_stalls_its_process_holds_up_no_other_run() {
    let r = runner().await;
    // One power Monty computes for about 9 s without a look at its clock.
    let (m, _) = start_with("x = 7**30000000\nresult = 1", 500, 130000);
    let t0 = Instant::now();
    let stalled = tokio::spawn({
        let addr = r.addr();
        async move {
            request(
                addr,
                "POST",
                "/v1/runs",
                Req::new().body(m).licence(GOOD_KEY),
            )
            .await
        }
    });
    tokio::time::sleep(Duration::from_millis(300)).await;
    let t1 = Instant::now();
    let (quick, _) = start("result = 1");
    assert_eq!(
        r.post(&quick).await.json(),
        json!({"type": "done", "result": 1})
    );
    assert!(
        t1.elapsed() < Duration::from_millis(500),
        "{:?}",
        t1.elapsed()
    );
    let stalled = stalled.await.expect("stalled").json();
    assert_eq!(stalled["kind"], "limit", "{stalled}");
    assert_eq!(stalled["limit"], "cpu_time", "{stalled}");
    assert!(
        t0.elapsed() < Duration::from_millis(3500),
        "{:?}",
        t0.elapsed()
    );
    assert_eq!(stalled["message"], "The script ran past its time limit.");
    // Its process group is gone: nothing burns CPU afterwards.
    assert!(common::within(1000, || r.service.processes().len() <= 2).await);
    r.stop().await;
}

#[tokio::test]
async fn refused_arguments_of_2_mib_in_a_loop_end_at_the_deadline() {
    let r = runner().await;
    let script = "big = 'x' * 1900000\nwhile True:\n    try:\n        f(x=[big, {1}])\n    except TypeError:\n        pass\nresult = 1";
    let (m, _) = start_with(script, 1000, 130000);
    let t0 = Instant::now();
    let looping = tokio::spawn({
        let addr = r.addr();
        async move {
            request(
                addr,
                "POST",
                "/v1/runs",
                Req::new().body(m).licence(GOOD_KEY),
            )
            .await
        }
    });
    tokio::time::sleep(Duration::from_millis(300)).await;
    let t1 = Instant::now();
    let (quick, _) = start("result = 1");
    assert_eq!(
        r.post(&quick).await.json(),
        json!({"type": "done", "result": 1})
    );
    assert!(
        t1.elapsed() < Duration::from_millis(500),
        "{:?}",
        t1.elapsed()
    );
    let step = looping.await.expect("looping").json();
    let elapsed = t0.elapsed();
    assert!(
        elapsed < Duration::from_millis(1000 + 2000 + 1000),
        "{elapsed:?}"
    );
    let message = step["message"].as_str().unwrap_or("");
    assert!(
        (step["kind"] == "limit" && step["limit"] == "cpu_time")
            || message.contains("TimeoutError"),
        "{step}"
    );
    r.stop().await;
}

#[tokio::test]
async fn no_run_process_to_be_had_is_429_with_the_load() {
    // Long enough that the first start gets a ready spare even on a machine under heavy load.
    const READY_WAIT: Duration = Duration::from_millis(5000);
    // Processes started once the marker exists never get ready (a container out of processes).
    let bin = common::fake(&format!(
        "if [ -e \"$MARKER\" ]; then exec /bin/sleep 1000; fi\n{}\nread -r l\n{}\nread -r l",
        common::READY,
        common::DONE
    ));
    let marker = bin.with_file_name("marker");
    let r = runner_with(|o| {
        o.run_bin = bin;
        o.ready = READY_WAIT;
    })
    .await;
    assert_eq!(r.post(&start("result = 1").0).await.status, 200);
    std::fs::write(&marker, "").expect("marker");
    // The spares started before the marker are ready: they die, as the OOM killer would take them.
    tokio::time::sleep(Duration::from_millis(200)).await;
    for pid in r.service.processes() {
        common::signal(pid, "KILL");
    }
    tokio::time::sleep(Duration::from_millis(100)).await;
    let t0 = Instant::now();
    let a = r.post(&start("result = 1").0).await;
    assert_eq!(a.status, 429);
    // Within one wait for a process, not two.
    assert!(
        t0.elapsed() < READY_WAIT + Duration::from_millis(2000),
        "{:?}",
        t0.elapsed()
    );
    assert_eq!(a.load(), "0/2");
    assert!(
        r.metrics()
            .await
            .contains(r#"code_runner_runs_refused_total{reason="busy"} 1"#)
    );
    assert!(
        r.logs()
            .contains(r#""event":"run process failed","error":"ReadyTimeout""#)
    );
    r.stop().await;
}

#[tokio::test]
async fn a_process_past_its_memory_ceiling_fails_the_run_as_memory() {
    let bin = common::fake(&format!("{}\nread -r l\nexit 65", common::READY));
    let r = runner_with(|o| o.run_bin = bin).await;
    let a = r.post(&start("result = 1").0).await;
    assert_eq!(
        a.json(),
        json!({"type": "failed", "kind": "limit", "message": "MemoryError: memory limit exceeded", "limit": "memory"})
    );
    assert_eq!(r.service.busy(), 0);
    assert!(
        r.metrics()
            .await
            .contains(r#"code_runner_run_duration_seconds_count{kind="limit"} 1"#)
    );
    r.stop().await;
}

#[tokio::test]
async fn a_process_that_fails_ends_its_run_as_stopped_with_its_class_logged() {
    let cases = [
        (format!("{}\nread -r l\nexit 3", common::READY), "HostExit"),
        (
            format!(
                "{}\nread -r l\necho '{{\"error\":\"panic\"}}'\nread -r l",
                common::READY
            ),
            "panic",
        ),
        (
            format!("{}\nread -r l\necho 'not json'\nread -r l", common::READY),
            "ProtocolIssue",
        ),
        // Security review L1: a class the run process does not send is never logged as it is.
        (
            format!(
                "{}\nread -r l\necho '{{\"error\":\"the user data\"}}'\nread -r l",
                common::READY
            ),
            "other",
        ),
    ];
    for (body, class) in cases {
        let bin = common::fake(&body);
        let r = runner_with(|o| o.run_bin = bin).await;
        let (m, id) = start("result = 1");
        let a = r.post(&m).await;
        assert_eq!(
            a.json(),
            json!({"type": "failed", "kind": "runtime", "message": "The script's process stopped."}),
            "{class}"
        );
        let logged = format!(r#""event":"run stopped","runId":"{id}","error":"{class}""#);
        assert!(r.logs().contains(&logged), "{class}: {}", r.logs());
        assert!(!r.logs().contains("the user data"), "{}", r.logs());
        assert_eq!(r.service.busy(), 0);
        r.stop().await;
    }
}

/// A stand-in run process whose first step is a call of `bytes` bytes, line break excluded.
fn call_of(bytes: usize) -> std::path::PathBuf {
    let (head, tail) = (
        r#"{"type":"call","seq":1,"function":"f","arguments":{"x":""#,
        r#""},"line":1}"#,
    );
    let fill = bytes - head.len() - tail.len();
    common::fake(&format!(
        "{}\nread -r l\nprintf '%s' '{head}'\n/usr/bin/head -c {fill} /dev/zero | /usr/bin/tr '\\0' a\nprintf '%s\\n' '{tail}'\nread -r l",
        common::READY
    ))
}

// Security review M1: a step line is at most max(2 MiB, resultBytes) + 64 KiB. One past it ends the
// run as any line that is no step does, and is never held whole.
#[tokio::test]
async fn a_step_line_past_its_bound_stops_the_run() {
    let bound = (2 << 20) + (64 << 10);
    let r = runner_with(|o| o.run_bin = call_of(bound)).await;
    let a = r.post(&start("result = f()").0).await;
    assert_eq!(a.json()["type"], "call", "a line of the bound is a step");
    r.stop().await;

    let r = runner_with(|o| o.run_bin = call_of(bound + 1)).await;
    let (m, id) = start("result = f()");
    let a = r.post(&m).await;
    assert_eq!(
        a.json(),
        json!({"type": "failed", "kind": "runtime", "message": "The script's process stopped."})
    );
    let logged = format!(r#""event":"run stopped","runId":"{id}","error":"ProtocolIssue""#);
    assert!(r.logs().contains(&logged), "{}", r.logs());
    assert!(common::within(3000, || r.service.busy() == 0).await);
    r.stop().await;
}

#[tokio::test]
async fn a_spare_that_died_is_replaced_and_the_next_run_gets_a_live_process() {
    let r = runner().await;
    let spares = r.service.processes();
    assert!(!spares.is_empty());
    for pid in &spares {
        common::signal(*pid, "KILL");
    }
    // The runner hears of it only when it takes the spare.
    tokio::time::sleep(Duration::from_millis(200)).await;
    let t0 = Instant::now();
    let a = r.post(&start_with("result = 1", 1000, 130000).0).await;
    assert_eq!(a.json(), json!({"type": "done", "result": 1}));
    assert!(
        t0.elapsed() < Duration::from_millis(1000),
        "{:?}",
        t0.elapsed()
    );
    // The spare it took was reaped as found (its group never signalled again) and counted.
    assert!(
        r.metrics()
            .await
            .contains(r#"code_runner_run_process_signals_total{signal="SIGKILL"} 1"#),
        "{}",
        r.metrics().await
    );
    r.stop().await;
}

#[tokio::test]
async fn a_run_holds_its_slot_until_its_process_has_exited() {
    let stuck = common::fake(&format!(
        "{}\nread -r l\n{}\nexec /bin/sleep 1000",
        common::READY,
        common::CALL
    ));
    let r = runner_with(|o| {
        o.run_bin = stuck;
        o.workers = 1;
    })
    .await;
    let (m, id) = start("result = f()");
    assert_eq!(r.post(&m).await.json()["type"], "call");
    r.request("DELETE", &format!("/v1/runs/{id}"), Req::new())
        .await;
    tokio::time::sleep(Duration::from_millis(500)).await;
    // The process does not close: until it is killed, after 2 s, it holds the slot.
    assert_eq!(r.service.busy(), 1);
    assert_eq!(r.post(&start("result = 1").0).await.status, 429);
    assert!(common::within(3000, || r.service.busy() == 0).await);
    r.stop().await;
}

/// A script that pauses at `f`, works for a while, and pauses again.
const SLOW_STEP: &str = "f()\nx = 0\nfor i in range(3000000):\n    x += i\nf()\nresult = 1";

/// Sends a resume and drops the connection after `ms`, before any answer.
async fn resume_and_leave(addr: std::net::SocketAddr, id: &str, body: &str, ms: u64) {
    use tokio::io::AsyncWriteExt;
    let mut s = tokio::net::TcpStream::connect(addr).await.expect("connect");
    let req = Req::new().body(body);
    let head = common::head("POST", &format!("/v1/runs/{id}/resume"), &req);
    s.write_all(head.as_bytes()).await.expect("head");
    s.write_all(&req.body).await.expect("body");
    tokio::time::sleep(Duration::from_millis(ms)).await;
}

// The work of a request is the runner's, not the connection's: a client that goes away frees
// nothing it should not.
#[tokio::test]
async fn a_client_gone_mid_body_or_mid_step_frees_nothing_wrongly() {
    let r = runner().await;
    let (m, id) = start(SLOW_STEP);
    r.post(&m).await;
    // Mid-body: 1 MiB of 7 goes out, then the client goes.
    {
        use tokio::io::AsyncWriteExt;
        let mut s = tokio::net::TcpStream::connect(r.addr())
            .await
            .expect("connect");
        let req = Req {
            length: Some(7 << 20),
            ..Req::new()
        };
        let head = common::head("POST", &format!("/v1/runs/{id}/resume"), &req);
        s.write_all(head.as_bytes()).await.expect("head");
        s.write_all(&vec![b' '; 1 << 20]).await.expect("part");
    }
    tokio::time::sleep(Duration::from_millis(100)).await;
    assert_eq!(r.service.busy(), 1);
    // Mid-step: the step is still made, and the run pauses at its next call.
    resume_and_leave(
        r.addr(),
        &id,
        r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#,
        50,
    )
    .await;
    let mut last = None;
    for _ in 0..200 {
        let a = r
            .resume(&id, r#"{"seq":2,"outcome":{"ok":true,"value":1}}"#)
            .await;
        if a.status != 409 {
            last = Some(a);
            break;
        }
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
    let last = last.expect("the run never paused again");
    assert_eq!(last.json(), json!({"type": "done", "result": 1}));
    assert_eq!(r.service.busy(), 0);
    r.stop().await;
}

#[tokio::test]
async fn delete_during_a_step_stops_the_run_once_its_step_is_made() {
    let r = runner().await;
    let (m, id) = start(SLOW_STEP);
    r.post(&m).await;
    let resumed = tokio::spawn({
        let addr = r.addr();
        let id = id.clone();
        async move {
            let body = r#"{"seq":1,"outcome":{"ok":true,"value":1}}"#;
            request(
                addr,
                "POST",
                &format!("/v1/runs/{id}/resume"),
                Req::new().body(body),
            )
            .await
        }
    });
    tokio::time::sleep(Duration::from_millis(50)).await;
    let a = r
        .request("DELETE", &format!("/v1/runs/{id}"), Req::new())
        .await;
    assert_eq!(a.status, 204);
    let resumed = resumed.await.expect("resumed");
    assert_eq!(resumed.status, 404);
    assert_eq!(resumed.json(), json!({"error": "unknown run"}));
    assert!(common::within(3000, || r.service.busy() == 0).await);
    let a = r
        .resume(&id, r#"{"seq":2,"outcome":{"ok":true,"value":1}}"#)
        .await;
    assert_eq!(a.status, 404);
    assert!(
        r.metrics()
            .await
            .contains(r#"code_runner_run_duration_seconds_count{kind="cancelled"} 1"#)
    );
    r.stop().await;
}

#[cfg(target_os = "linux")]
mod linux {
    use super::common::{self, runner, start};

    fn stat_field(pid: u32, n: usize) -> String {
        let stat = std::fs::read_to_string(format!("/proc/{pid}/stat")).expect("stat");
        // The name, in parentheses, may hold spaces: count from its end.
        let rest = &stat[stat.rfind(')').expect("name") + 2..];
        rest.split(' ').nth(n - 3).expect("field").to_owned()
    }

    #[tokio::test]
    async fn a_run_process_has_an_empty_environment_its_own_group_and_oom_score_adj_1000() {
        let own = std::fs::read_to_string("/proc/self/oom_score_adj").expect("own");
        let r = runner().await;
        let (m, id) = start("result = f()");
        r.post(&m).await;
        for pid in r.service.processes() {
            let environ = std::fs::read(format!("/proc/{pid}/environ")).expect("environ");
            assert!(environ.is_empty(), "{}", String::from_utf8_lossy(&environ));
            // Field 5 is the process group.
            assert_eq!(stat_field(pid, 5), pid.to_string());
            let adj = std::fs::read_to_string(format!("/proc/{pid}/oom_score_adj")).expect("adj");
            assert_eq!(adj.trim(), "1000");
        }
        assert_eq!(
            std::fs::read_to_string("/proc/self/oom_score_adj").expect("own"),
            own
        );
        r.request("DELETE", &format!("/v1/runs/{id}"), common::Req::new())
            .await;
        r.stop().await;
    }
}
