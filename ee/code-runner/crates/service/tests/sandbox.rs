// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The sandbox layers of the run processes, seen from the runner: a process without a required
//! layer is never given a run, so a start finds no worker (429) and the log says why; an optional
//! layer that is off shows in the metrics and in the one `sandbox` line, and runs go on.

mod common;

use common::{runner_with, start};
use serde_json::json;

const NO_FREE_WORKER: &str = r#"{"error":"no free worker"}"#;

fn ready(layers: [&str; 4]) -> String {
    let [no_new_privs, seccomp, landlock, rlimits] = layers;
    format!(
        r#"echo '{{"ready":{{"layers":{{"no_new_privs":"{no_new_privs}","seccomp":"{seccomp}","landlock":"{landlock}","rlimits":"{rlimits}"}}}}}}'"#
    )
}

/// A stand-in run process that gets ready with `layers` and ends every run with 1.
fn ready_with(layers: [&str; 4]) -> std::path::PathBuf {
    common::fake(&format!(
        "{}\nread -r l\n{}\nread -r l",
        ready(layers),
        common::DONE
    ))
}

// The run process that cannot turn a required layer on says so and exits 70 (code-runner-run).
#[tokio::test]
async fn missing_required_layer_refuses_runs() {
    let bin = common::fake("echo '{\"error\":\"sandbox\"}'\nexit 70");
    let r = runner_with(|o| o.run_bin = bin).await;
    let a = r.post(&start("result = 1").0).await;
    assert_eq!(a.status, 429);
    assert_eq!(a.text, NO_FREE_WORKER);
    assert!(
        r.logs()
            .contains(r#""event":"run process failed","error":"Sandbox""#),
        "{}",
        r.logs()
    );
    assert!(
        r.metrics()
            .await
            .contains(r#"code_runner_runs_refused_total{reason="busy"} 1"#)
    );
    r.stop().await;
}

// The same exit without its line.
#[tokio::test]
async fn exit_70_alone_is_a_sandbox_failure() {
    let r = runner_with(|o| o.run_bin = common::fake("exit 70")).await;
    assert_eq!(r.post(&start("result = 1").0).await.status, 429);
    assert!(
        r.logs()
            .contains(r#""event":"run process failed","error":"Sandbox""#),
        "{}",
        r.logs()
    );
    r.stop().await;
}

// On Linux the runner itself checks the layers a process reports: a process that says it is ready
// without one of the required layers on is refused as well.
#[cfg(target_os = "linux")]
#[tokio::test]
async fn a_ready_process_without_a_required_layer_is_refused_on_linux() {
    for layers in [
        ["off", "on", "on", "on"],
        ["on", "off", "on", "on"],
        ["on", "failed", "on", "on"],
        ["on", "partial", "on", "on"],
        ["on", "on", "on", "off"],
    ] {
        let r = runner_with(|o| o.run_bin = ready_with(layers)).await;
        assert_eq!(
            r.post(&start("result = 1").0).await.status,
            429,
            "{layers:?}"
        );
        assert!(
            r.logs()
                .contains(r#""event":"run process failed","error":"Sandbox""#),
            "{layers:?}: {}",
            r.logs()
        );
        r.stop().await;
    }
}

// Off Linux (development) every layer is off, and that is allowed.
#[cfg(not(target_os = "linux"))]
#[tokio::test]
async fn every_layer_off_is_allowed_off_linux() {
    let r = runner_with(|o| o.run_bin = ready_with(["off"; 4])).await;
    assert_eq!(
        r.post(&start("result = 1").0).await.json(),
        json!({"type": "done", "result": 1})
    );
    r.stop().await;
}

#[tokio::test]
async fn missing_optional_layer_is_reported() {
    for landlock in ["off", "failed"] {
        let r = runner_with(|o| o.run_bin = ready_with(["on", "on", landlock, "on"])).await;
        assert_eq!(
            r.post(&start("result = 1").0).await.json(),
            json!({"type": "done", "result": 1}),
            "{landlock}"
        );
        let metrics = r.metrics().await;
        assert!(
            metrics.contains(r#"code_runner_sandbox_layer{layer="landlock"} 0"#),
            "{metrics}"
        );
        assert!(
            metrics.contains(r#"code_runner_sandbox_layer{layer="seccomp"} 1"#),
            "{metrics}"
        );
        let logs = r.logs();
        let line = format!(
            r#""event":"sandbox","layers":{{"no_new_privs":"on","seccomp":"on","landlock":"{landlock}","rlimits":"on"}}"#
        );
        // One line, however many processes started.
        assert_eq!(logs.matches(r#""event":"sandbox""#).count(), 1, "{logs}");
        assert!(logs.contains(&line), "{logs}");
        r.stop().await;
    }
}

// A partial Landlock (an older ABI) counts as on, in the metric and for CODE_RUNNER_REQUIRE_LANDLOCK.
#[tokio::test]
async fn a_partial_landlock_counts_as_on() {
    let r = runner_with(|o| {
        o.run_bin = ready_with(["on", "on", "partial", "on"]);
        o.require_landlock = true;
    })
    .await;
    assert_eq!(
        r.post(&start("result = 1").0).await.json(),
        json!({"type": "done", "result": 1})
    );
    assert!(
        r.metrics()
            .await
            .contains(r#"code_runner_sandbox_layer{layer="landlock"} 1"#)
    );
    r.stop().await;
}

// CODE_RUNNER_REQUIRE_LANDLOCK=1 makes Landlock a required layer.
#[tokio::test]
async fn a_required_landlock_that_is_off_refuses_runs() {
    let r = runner_with(|o| {
        o.run_bin = ready_with(["on", "on", "off", "on"]);
        o.require_landlock = true;
    })
    .await;
    let a = r.post(&start("result = 1").0).await;
    assert_eq!(a.status, 429);
    assert!(
        r.logs()
            .contains(r#""event":"run process failed","error":"Sandbox""#),
        "{}",
        r.logs()
    );
    r.stop().await;
}

// The real run process, its layers left out or made to fail by the variables a build with feature
// `probes` reads (set by a wrapper: the runner starts its processes with an empty environment).
#[cfg(all(target_os = "linux", feature = "probes"))]
mod real {
    use super::{NO_FREE_WORKER, common, json, runner_with, start};

    fn wrapped(var: &str) -> std::path::PathBuf {
        let bin = common::run_bin();
        common::fake(&format!("{var}=1 exec '{}' \"$@\"", bin.display()))
    }

    #[tokio::test]
    async fn missing_optional_layer_is_reported() {
        let r = runner_with(|o| o.run_bin = wrapped("CODE_RUNNER_TEST_NO_LANDLOCK")).await;
        assert_eq!(
            r.post(&start("result = 1").0).await.json(),
            json!({"type": "done", "result": 1})
        );
        let metrics = r.metrics().await;
        for (layer, n) in [
            ("no_new_privs", 1),
            ("seccomp", 1),
            ("landlock", 0),
            ("rlimits", 1),
        ] {
            assert!(
                metrics.contains(&format!(
                    r#"code_runner_sandbox_layer{{layer="{layer}"}} {n}"#
                )),
                "{metrics}"
            );
        }
        r.stop().await;
    }

    #[tokio::test]
    async fn missing_required_layer_refuses_runs() {
        let r = runner_with(|o| o.run_bin = wrapped("CODE_RUNNER_TEST_FAIL_SECCOMP")).await;
        let a = r.post(&start("result = 1").0).await;
        assert_eq!((a.status, a.text.as_str()), (429, NO_FREE_WORKER));
        assert!(
            r.logs()
                .contains(r#""event":"run process failed","error":"Sandbox""#),
            "{}",
            r.logs()
        );
        r.stop().await;
    }
}
