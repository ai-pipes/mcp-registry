// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The code runner's service (design 8): the HTTP protocol, the run table and the run processes.
//! It links no Monty: each run lives in a `code-runner-run` process of its own.

pub mod auth;
#[cfg(feature = "probes")]
pub mod bench;
pub mod config;
mod conn;
pub mod drain;
pub mod licence;
pub mod log;
pub mod metrics;
pub mod procs;
pub mod runs;
pub mod server;

use std::{
    net::{IpAddr, SocketAddr},
    path::PathBuf,
    sync::Arc,
    time::Duration,
};

use code_runner_protocol::ENGINE_VERSION;
use tokio::{
    net::TcpListener,
    sync::{mpsc, watch},
    task::JoinHandle,
};

use crate::{
    auth::{Licence, Token},
    drain::Stopping,
    log::{Log, Val},
    metrics::Metrics,
    procs::Procs,
    runs::Runs,
    server::{App, Timeouts},
};

/// What a runner is started with.
pub struct Options {
    pub host: IpAddr,
    /// 0 for any free port.
    pub port: u16,
    pub workers: usize,
    pub token: String,
    pub licence: Licence,
    pub log: Log,
    /// The `code-runner-run` binary.
    pub run_bin: PathBuf,
    /// How long a run process may take to get ready.
    pub ready: Duration,
    /// Landlock is a required sandbox layer of the run processes.
    pub require_landlock: bool,
    pub timeouts: Timeouts,
    pub stopping: Stopping,
}

/// A running runner.
pub struct Service {
    pub addr: SocketAddr,
    signals: mpsc::UnboundedSender<()>,
    exit: JoinHandle<i32>,
    runs: Arc<Runs<Procs>>,
}

impl Service {
    /// What a SIGTERM does.
    pub fn signal(&self) {
        let _ = self.signals.send(());
    }

    /// What a SIGTERM does, for a task of its own.
    pub fn signaller(&self) -> impl Fn() + Send + Sync + 'static {
        let signals = self.signals.clone();
        move || {
            let _ = signals.send(());
        }
    }

    /// The runs that hold a worker.
    #[must_use]
    pub fn busy(&self) -> usize {
        self.runs.busy()
    }

    /// The run processes not yet waited for, spares included.
    #[must_use]
    pub fn processes(&self) -> Vec<u32> {
        self.runs.starter().live()
    }

    /// Waits until the runner has stopped; its exit status.
    pub async fn exited(self) -> i32 {
        self.exit.await.unwrap_or(1)
    }
}

/// Starts a runner: its run processes, then its port.
pub async fn serve(o: Options) -> std::io::Result<Service> {
    let metrics = Arc::new(Metrics::default());
    let procs = Procs::new(
        o.run_bin,
        o.ready,
        o.require_landlock,
        o.log.clone(),
        Arc::clone(&metrics),
    )
    .await;
    let ended = (Arc::clone(&metrics), o.log.clone());
    let runs = Runs::new(
        procs,
        o.workers,
        Box::new(move |id, kind, ms| {
            ended.0.ended(kind, ms as f64 / 1000.0);
            ended.1.event(
                "run ended",
                &[
                    ("runId", Val::Str(id)),
                    ("kind", Val::Str(kind.as_str())),
                    ("ms", Val::Num(ms)),
                ],
            );
        }),
    );
    let listener = match TcpListener::bind((o.host, o.port)).await {
        Ok(listener) => listener,
        Err(e) => {
            runs.starter().close().await;
            return Err(e);
        }
    };
    let addr = listener.local_addr()?;
    let app = Arc::new(App {
        runs: Arc::clone(&runs),
        token: Token::new(&o.token),
        licence: o.licence,
        metrics,
        log: o.log.clone(),
        health: format!(r#"{{"protocol":1,"engine":"monty","engineVersion":"{ENGINE_VERSION}"}}"#),
        timeouts: o.timeouts,
    });
    let (shutdown, closing) = watch::channel(false);
    let server = tokio::spawn(server::serve(listener, app, closing));
    o.log.event(
        "listening",
        &[
            ("port", Val::Num(u64::from(addr.port()))),
            ("workers", Val::Num(o.workers as u64)),
        ],
    );
    let (signals, received) = mpsc::unbounded_channel();
    let exit = tokio::spawn(drain::stop(
        received,
        Arc::clone(&runs),
        o.log,
        shutdown,
        server,
        o.stopping,
    ));
    Ok(Service {
        addr,
        signals,
        exit,
        runs,
    })
}
