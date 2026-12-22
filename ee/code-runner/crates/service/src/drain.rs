// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Stopping the runner (design 8), as the TypeScript runner stopped.
//!
//! The first SIGTERM (or SIGINT) logs `stopping`, refuses new runs (429, `/readyz` 503, the load
//! reported full) and waits up to `drain` for the runs held to end; resumes and cancels still
//! work. Then the runs left are cancelled, those in the middle of a step included, the connections
//! closed once they have sent the answers they owe (at most 2 s), and every run process killed: `stopped`, exit 0. Past `drain` + `late` the runner kills
//! its processes and exits 1 (`stopped late`); a second signal does so at once (`stopped at once`).
//! Stopping never waits on a run.

use std::{sync::Arc, time::Duration};

use tokio::{
    sync::{mpsc, watch},
    task::JoinHandle,
};

use crate::{
    log::{Log, Val},
    procs::Procs,
    runs::Runs,
};

/// How long a stopping runner waits for its runs, and how much longer it may take to end them.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Stopping {
    pub drain: Duration,
    pub late: Duration,
}

impl Default for Stopping {
    fn default() -> Self {
        Self {
            drain: Duration::from_secs(130),
            late: Duration::from_secs(5),
        }
    }
}

/// Waits for the first signal, stops the runner, and returns the exit status.
pub(crate) async fn stop(
    mut signals: mpsc::UnboundedReceiver<()>,
    runs: Arc<Runs<Procs>>,
    log: Log,
    shutdown: watch::Sender<bool>,
    server: JoinHandle<()>,
    stopping: Stopping,
) -> i32 {
    if signals.recv().await.is_none() {
        return 0;
    }
    let procs = runs.starter().clone();
    log.event("stopping", &[("busy", Val::Num(runs.busy() as u64))]);
    let stopped = async {
        runs.drain(stopping.drain).await;
        shutdown.send_replace(true);
        let _ = server.await;
        procs.close().await;
        log.event("stopped", &[]);
        0
    };
    tokio::select! {
        code = stopped => code,
        () = tokio::time::sleep(stopping.drain + stopping.late) => {
            procs.kill();
            log.event("stopped late", &[]);
            1
        }
        _ = signals.recv() => {
            procs.kill();
            log.event("stopped at once", &[]);
            1
        }
    }
}
