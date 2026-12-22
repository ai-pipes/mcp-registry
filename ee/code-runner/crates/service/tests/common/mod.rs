// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! What the service's tests share: a runner on a free port, a plain HTTP/1.1 client, messages,
//! stand-in run processes and a licence check that knows a few fixed keys.

#![allow(dead_code, reason = "each test binary uses a part of these helpers")]

pub mod licences;

use std::{
    net::{IpAddr, Ipv4Addr, SocketAddr},
    path::PathBuf,
    sync::{
        Arc, Mutex,
        atomic::{AtomicU32, Ordering},
    },
    time::Duration,
};

use code_runner::{
    Options, Service,
    auth::{Licence, Verdict},
    drain::Stopping,
    log::Log,
    server::Timeouts,
};
use tokio::{
    io::{AsyncReadExt, AsyncWriteExt},
    net::TcpStream,
};

pub const TOKEN: &str = "a-test-token-of-at-least-32-bytes!!";
pub const GOOD_KEY: &str = "mrl1.eyJ0ZXN0IjoxfQ.c2lnbmF0dXJl";
pub const STUBS: &str = "from typing import Any\\ndef f(**kwargs: Any) -> Any: ...\\n";

/// The licence check of the tests: `GOOD_KEY` is good, a few words name the other verdicts.
pub fn licence() -> Licence {
    Arc::new(|key| match key {
        None | Some("") => Verdict::Missing,
        Some(GOOD_KEY) => Verdict::Ok,
        Some("no-feature") => Verdict::NoFeature,
        Some("expired") => Verdict::Expired,
        Some(_) => Verdict::Invalid,
    })
}

/// The run process binary, built next to the service's by `cargo test --workspace`.
pub fn run_bin() -> PathBuf {
    let bin = PathBuf::from(env!("CARGO_BIN_EXE_code-runner")).with_file_name("code-runner-run");
    assert!(
        bin.exists(),
        "{} is missing: run the tests with cargo test --workspace",
        bin.display()
    );
    bin
}

pub struct Runner {
    pub service: Service,
    pub logs: Arc<Mutex<Vec<String>>>,
}

impl Runner {
    pub fn addr(&self) -> SocketAddr {
        self.service.addr
    }

    pub fn logs(&self) -> String {
        self.logs.lock().expect("logs").join("\n")
    }

    pub async fn post(&self, m: &str) -> Answer {
        self.request("POST", "/v1/runs", Req::new().body(m).licence(GOOD_KEY))
            .await
    }

    pub async fn resume(&self, run_id: &str, body: &str) -> Answer {
        let path = format!("/v1/runs/{run_id}/resume");
        self.request("POST", &path, Req::new().body(body)).await
    }

    pub async fn request(&self, method: &str, path: &str, r: Req) -> Answer {
        request(self.addr(), method, path, r).await
    }

    pub async fn metrics(&self) -> String {
        self.request("GET", "/metrics", Req::new().no_auth())
            .await
            .text
    }

    /// Stops the runner at once, so a test leaves no process behind.
    pub async fn stop(self) {
        self.service.signal();
        self.service.signal();
        let _ = self.service.exited().await;
    }
}

/// The options of a test runner: 2 workers, the real run process.
pub fn options() -> (Options, Arc<Mutex<Vec<String>>>) {
    let (log, logs) = Log::capture();
    let o = Options {
        host: IpAddr::V4(Ipv4Addr::LOCALHOST),
        port: 0,
        workers: 2,
        token: TOKEN.to_owned(),
        licence: licence(),
        log,
        run_bin: run_bin(),
        ready: Duration::from_secs(10),
        require_landlock: false,
        timeouts: Timeouts::default(),
        stopping: Stopping::default(),
    };
    (o, logs)
}

pub async fn runner_with(change: impl FnOnce(&mut Options)) -> Runner {
    let (mut o, logs) = options();
    change(&mut o);
    let service = code_runner::serve(o).await.expect("serve");
    Runner { service, logs }
}

pub async fn runner() -> Runner {
    runner_with(|_| {}).await
}

static N: AtomicU32 = AtomicU32::new(0);

/// A fresh run id.
pub fn run_id() -> String {
    let n = N.fetch_add(1, Ordering::SeqCst) + 1;
    format!(
        "00000000-0000-4000-8000-{:012}",
        u64::from(std::process::id()) * 10_000 + u64::from(n)
    )
}

/// A start message as JSON text, and its run id.
pub fn start_with(script: &str, cpu_ms: u32, idle_ms: u32) -> (String, String) {
    let id = run_id();
    let script = serde_json::to_string(script).expect("script");
    let m = format!(
        r#"{{"protocol":1,"runId":"{id}","script":{script},"stubs":"{STUBS}","functions":["f"],"limits":{{"cpuMs":{cpu_ms},"memoryBytes":67108864,"idleMs":{idle_ms},"resultBytes":24000}}}}"#
    );
    (m, id)
}

pub fn start(script: &str) -> (String, String) {
    start_with(script, 10000, 130000)
}

/// What a request is sent with.
#[derive(Clone)]
pub struct Req {
    pub body: Vec<u8>,
    pub auth: Option<String>,
    pub licence: Option<String>,
    /// Sent as the body's length when set, whatever the body is.
    pub length: Option<usize>,
}

impl Req {
    pub fn new() -> Self {
        Self {
            body: Vec::new(),
            auth: Some(format!("Bearer {TOKEN}")),
            licence: None,
            length: None,
        }
    }

    pub fn body(mut self, b: impl AsRef<[u8]>) -> Self {
        self.body = b.as_ref().to_vec();
        self
    }

    pub fn no_auth(mut self) -> Self {
        self.auth = None;
        self
    }

    pub fn auth(mut self, a: &str) -> Self {
        self.auth = Some(a.to_owned());
        self
    }

    pub fn licence(mut self, l: &str) -> Self {
        self.licence = Some(l.to_owned());
        self
    }
}

#[derive(Debug)]
pub struct Answer {
    pub status: u16,
    pub headers: Vec<(String, String)>,
    pub text: String,
}

impl Answer {
    pub fn header(&self, name: &str) -> Option<&str> {
        self.headers
            .iter()
            .find(|(n, _)| n.eq_ignore_ascii_case(name))
            .map(|(_, v)| v.as_str())
    }

    pub fn load(&self) -> &str {
        self.header("x-code-runner-load").unwrap_or("")
    }

    pub fn json(&self) -> serde_json::Value {
        serde_json::from_str(&self.text).unwrap_or_else(|_| panic!("not JSON: {:?}", self.text))
    }
}

pub fn head(method: &str, path: &str, r: &Req) -> String {
    let mut head = format!("{method} {path} HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n");
    if let Some(a) = &r.auth {
        head.push_str(&format!("Authorization: {a}\r\n"));
    }
    if let Some(l) = &r.licence {
        head.push_str(&format!("X-MCP-Registry-Licence: {l}\r\n"));
    }
    head.push_str(&format!(
        "Content-Length: {}\r\n\r\n",
        r.length.unwrap_or(r.body.len())
    ));
    head
}

/// One request on a connection of its own. The body is sent while the answer is read: a refused
/// body may be cut off, and the answer still counts.
pub async fn request(addr: SocketAddr, method: &str, path: &str, r: Req) -> Answer {
    let stream = TcpStream::connect(addr).await.expect("connect");
    let (mut read, mut write) = stream.into_split();
    let head = head(method, path, &r);
    let sending = tokio::spawn(async move {
        let _ = write.write_all(head.as_bytes()).await;
        let _ = write.write_all(&r.body).await;
        write
    });
    let mut raw = Vec::new();
    let _ = read.read_to_end(&mut raw).await;
    sending.abort();
    parse(&raw)
}

/// Reads the answer an HTTP/1.1 server wrote and closed.
pub fn parse(raw: &[u8]) -> Answer {
    let text = String::from_utf8_lossy(raw);
    let (head, body) = text
        .split_once("\r\n\r\n")
        .unwrap_or_else(|| panic!("no answer: {text:?}"));
    let mut lines = head.split("\r\n");
    let status = lines
        .next()
        .and_then(|l| l.split(' ').nth(1))
        .and_then(|s| s.parse().ok())
        .expect("status");
    let headers = lines
        .filter_map(|l| l.split_once(": "))
        .map(|(n, v)| (n.to_owned(), v.to_owned()))
        .collect();
    Answer {
        status,
        headers,
        text: body.to_owned(),
    }
}

/// Waits up to `ms` for `f` to hold, looking every 20 ms.
pub async fn within(ms: u64, mut f: impl FnMut() -> bool) -> bool {
    let end = tokio::time::Instant::now() + Duration::from_millis(ms);
    loop {
        if f() {
            return true;
        }
        if tokio::time::Instant::now() >= end {
            return false;
        }
        tokio::time::sleep(Duration::from_millis(20)).await;
    }
}

/// Runs the shell's own `kill` (images without procps have no /bin/kill); whether it succeeded.
fn kill(args: &str) -> bool {
    std::process::Command::new("/bin/sh")
        .args(["-c", &format!("kill {args}")])
        .env_clear()
        .stderr(std::process::Stdio::null())
        .status()
        .expect("sh")
        .success()
}

/// Whether the process `pid` exists (a zombie counts).
pub fn alive(pid: u32) -> bool {
    kill(&format!("-0 {pid}"))
}

/// Sends `signal` (a name such as KILL or TERM) to `pid`.
pub fn signal(pid: u32, signal: &str) {
    assert!(
        kill(&format!("-s {signal} {pid}")),
        "kill -s {signal} {pid} failed"
    );
}

#[test]
fn alive_tells_a_live_process_from_a_gone_one() {
    assert!(alive(std::process::id()));
    let mut child = std::process::Command::new("/bin/sh")
        .arg("-c")
        .arg("exit 0")
        .spawn()
        .expect("sh");
    let pid = child.id();
    child.wait().expect("wait");
    assert!(!alive(pid));
}

/// A stand-in run process: a shell script in a directory of its own. `$MARKER` in `body` is a
/// path in that directory, absent at first.
pub fn fake(body: &str) -> PathBuf {
    static K: AtomicU32 = AtomicU32::new(0);
    let dir = std::env::temp_dir().join(format!(
        "code-runner-fake-{}-{}",
        std::process::id(),
        K.fetch_add(1, Ordering::SeqCst)
    ));
    std::fs::create_dir_all(&dir).expect("dir");
    let marker = dir.join("marker");
    let _ = std::fs::remove_file(&marker);
    let path = dir.join("run");
    let script = format!("#!/bin/sh\nMARKER='{}'\n{body}\n", marker.display());
    std::fs::write(&path, script).expect("write");
    let mut perms = std::fs::metadata(&path).expect("meta").permissions();
    std::os::unix::fs::PermissionsExt::set_mode(&mut perms, 0o755);
    std::fs::set_permissions(&path, perms).expect("chmod");
    path
}

/// A ready line with every layer on: on Linux the runner takes no process without its required ones.
pub const READY: &str = r#"echo '{"ready":{"layers":{"no_new_privs":"on","seccomp":"on","landlock":"on","rlimits":"on"}}}'"#;
pub const CALL: &str = r#"echo '{"type":"call","seq":1,"function":"f","arguments":{},"line":1}'"#;
pub const DONE: &str = r#"echo '{"type":"done","result":1}'"#;
