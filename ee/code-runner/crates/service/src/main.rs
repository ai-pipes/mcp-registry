// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! `code-runner`: the code runner's service (`serve`, the default), the image's health check
//! (`health`) and the licence keys it builds in (`licence-keys`, as `licence-keys.json`).
//! Configuration comes from the environment only (`config`).

use std::{
    io::{Read, Write},
    net::{IpAddr, Ipv4Addr, TcpStream},
    process::ExitCode,
    time::Duration,
};

use code_runner::{
    Options,
    config::{self, Process},
    drain::Stopping,
    licence::{self, Keys, LicenceCache},
    log::Log,
    procs::{self, READY},
    server::Timeouts,
};

fn main() -> ExitCode {
    match std::env::args().nth(1).as_deref() {
        None | Some("serve") => serve(),
        Some("health") => health(),
        #[cfg(feature = "probes")]
        Some("bench-run") => code_runner::bench::main(std::env::args().nth(2).as_deref()),
        Some("licence-keys") => {
            print!("{}", licence::BUILT_IN_KEYS);
            ExitCode::SUCCESS
        }
        Some(_) => {
            eprintln!("code-runner: the commands are serve, health and licence-keys");
            ExitCode::from(2)
        }
    }
}

fn serve() -> ExitCode {
    let c = match config::read(&Process) {
        Ok(c) => c,
        Err(message) => {
            eprintln!("code-runner: {message}");
            return ExitCode::from(1);
        }
    };
    // Every run holds file descriptors (its process's pipes, its connection): with too few, runs
    // would fail at half the workers (security review M2).
    let need = procs::open_files(c.workers);
    if let Err(got) = procs::raise_open_files(need) {
        eprintln!(
            "code-runner: the limit on open files is {got}, and {} workers need {need}: raise it (docker run --ulimit nofile={need})",
            c.workers
        );
        return ExitCode::from(1);
    }
    // Read once: no process the runner starts later could inherit it.
    procs::forget_env(&["CODE_RUNNER_TOKEN", "CODE_RUNNER_TOKEN_FILE"]);
    let run_bin = match std::env::current_exe() {
        Ok(path) => path.with_file_name("code-runner-run"),
        Err(_) => {
            eprintln!("code-runner: cannot find its own binary");
            return ExitCode::from(1);
        }
    };
    let Ok(runtime) = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
    else {
        eprintln!("code-runner: cannot start its runtime");
        return ExitCode::from(1);
    };
    let code = runtime.block_on(async move {
        let options = Options {
            host: IpAddr::V4(Ipv4Addr::UNSPECIFIED),
            port: c.port,
            workers: c.workers,
            token: c.token,
            licence: LicenceCache::new(Keys::built_in()).into_licence(),
            log: Log::stdout(),
            run_bin,
            ready: READY,
            require_landlock: c.require_landlock,
            timeouts: Timeouts::default(),
            stopping: Stopping::default(),
        };
        // Before the port opens: a SIGTERM that comes as soon as the runner listens is heard.
        let Some(mut signals) = signals() else {
            eprintln!("code-runner: cannot handle signals");
            return 1;
        };
        let service = match code_runner::serve(options).await {
            Ok(service) => service,
            Err(e) => {
                eprintln!(
                    "code-runner: cannot listen on port {}: {}",
                    c.port,
                    e.kind()
                );
                return 1;
            }
        };
        let forward = service.signaller();
        tokio::spawn(async move {
            while signals.recv().await.is_some() {
                forward();
            }
        });
        service.exited().await
    });
    // Exits at once: a stuck run must not hold the process.
    std::process::exit(code)
}

/// SIGTERM and SIGINT, one message each.
fn signals() -> Option<tokio::sync::mpsc::UnboundedReceiver<()>> {
    use tokio::signal::unix::{SignalKind, signal};
    let (tx, rx) = tokio::sync::mpsc::unbounded_channel();
    for kind in [SignalKind::terminate(), SignalKind::interrupt()] {
        let mut s = signal(kind).ok()?;
        let tx = tx.clone();
        tokio::spawn(async move {
            while s.recv().await.is_some() {
                if tx.send(()).is_err() {
                    return;
                }
            }
        });
    }
    Some(rx)
}

/// `code-runner health`: 0 when `/healthz` on PORT answers 200 (the image has no curl).
fn health() -> ExitCode {
    let Ok(port) = config::port(&Process) else {
        return ExitCode::from(1);
    };
    let ok = (|| -> std::io::Result<bool> {
        let mut s = TcpStream::connect((Ipv4Addr::LOCALHOST, port))?;
        s.set_read_timeout(Some(Duration::from_secs(4)))?;
        s.set_write_timeout(Some(Duration::from_secs(4)))?;
        s.write_all(b"GET /healthz HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")?;
        let mut head = [0u8; 12];
        s.read_exact(&mut head)?;
        Ok(&head == b"HTTP/1.1 200")
    })();
    if matches!(ok, Ok(true)) {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}
