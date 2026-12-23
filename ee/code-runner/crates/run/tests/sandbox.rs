// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The sandbox layers of the run process, seen from outside (Linux, a build with feature `probes`).
//!
//! A probe is a run process of its own, `code-runner-run --probe <name>`: it closes itself as for a
//! run, says it is ready, then tries one forbidden thing on its engine thread (the thread every
//! script runs on) and prints what came of it, `{"probe":"<name>","result":"<errno name|allowed>"}`,
//! unless the filter kills it first (SIGSYS). ptrace and process_vm_readv have no safe call in std
//! to probe them with (the run process allows `unsafe` only for prctl, setrlimit and the two probes of
//! `sandbox/faults.rs`): the filter's
//! own tests check that no call of design 13's never-list is allowed (`sandbox/seccomp.rs`). The `CODE_RUNNER_TEST_*` variables, read only by a
//! build with `probes`, leave a layer out or make it fail.

#![cfg(all(target_os = "linux", feature = "probes"))]

use std::{
    io::{BufRead, BufReader, Write},
    os::{
        linux::net::SocketAddrExt,
        unix::{
            net::{SocketAddr, UnixListener},
            process::ExitStatusExt,
        },
    },
    process::{Command, ExitStatus, Stdio},
};

use code_runner_protocol::line::{FromRun, Layer, Layers};

/// What a run process printed, line by line, and how it ended.
struct Ran {
    lines: Vec<String>,
    status: ExitStatus,
}

impl Ran {
    fn layers(&self) -> Layers {
        match self.lines.first().map(|l| FromRun::read(l)) {
            Some(Ok(FromRun::Ready(layers))) => layers,
            _ => panic!("not ready: {:?}", self.lines),
        }
    }

    /// The probe's result, when it lived to print it.
    fn result(&self) -> Option<String> {
        let line = self.lines.get(1)?;
        let v: serde_json::Value = serde_json::from_str(line).expect("a probe line");
        v["result"].as_str().map(str::to_owned)
    }
}

/// Runs `code-runner-run` with `args`, the variables `env` and the lines `input`.
fn run(args: &[&str], env: &[(&str, &str)], input: &[&str]) -> Ran {
    let mut child = Command::new(env!("CARGO_BIN_EXE_code-runner-run"))
        .args(args)
        .env_clear()
        .envs(env.iter().copied())
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .expect("the run process starts");
    let mut stdin = child.stdin.take().expect("stdin");
    for line in input {
        // The process may have gone already: what it did is in its exit.
        let _ = writeln!(stdin, "{line}");
    }
    drop(stdin);
    let lines = BufReader::new(child.stdout.take().expect("stdout"))
        .lines()
        .map_while(Result::ok)
        .collect();
    let status = child.wait().expect("waits");
    Ran { lines, status }
}

fn probe(name: &str, env: &[(&str, &str)]) -> Ran {
    run(&["--probe", name], env, &[])
}

const ON: Layers = Layers {
    no_new_privs: Layer::On,
    seccomp: Layer::On,
    landlock: Layer::On,
    rlimits: Layer::On,
};

/// The kernel's Landlock: the tests ask more of it only where it is on.
fn landlock() -> Layer {
    probe("none", &[]).layers().landlock
}

#[test]
fn every_required_layer_is_on() {
    let ran = probe("none", &[]);
    let layers = ran.layers();
    assert_eq!(
        Layers {
            landlock: Layer::On,
            ..layers
        },
        ON
    );
    // Best effort: on, or partly on with an older ABI, or off without Landlock; never failed.
    assert_ne!(layers.landlock, Layer::Failed);
    assert_eq!(ran.result().as_deref(), Some("allowed"));
    assert_eq!(ran.status.code(), Some(0));
}

// Each probe runs on the engine thread, which exists before the filter (TSYNC puts it there too):
// the filter kills the process at the first forbidden call, before Landlock is asked.
#[test]
fn forbidden_calls_on_the_engine_thread_kill_the_process() {
    for name in ["socket", "fork", "thread", "execve", "sigaction"] {
        let ran = probe(name, &[]);
        assert_eq!(ran.layers().seccomp, Layer::On, "{name}");
        assert_eq!(
            ran.status.signal(),
            Some(libc::SIGSYS),
            "{name}: {:?}, {:?}",
            ran.lines,
            ran.status
        );
        assert_eq!(ran.result(), None, "{name}");
    }
}

// A real memory fault (outside any stack guard page) ends the process by SIGSEGV, not SIGSYS: std's
// handler sets the default action back with rt_sigaction, which the filter allows for SIGSEGV and
// SIGBUS only (a sigaction of SIGUSR1 is killed, above).
#[test]
fn a_memory_fault_on_the_engine_thread_is_a_segfault() {
    let ran = probe("fault", &[]);
    assert_eq!(ran.layers().seccomp, Layer::On);
    assert!(
        matches!(ran.status.signal(), Some(libc::SIGSEGV | libc::SIGBUS)),
        "{:?}, {:?}",
        ran.lines,
        ran.status
    );
    assert_eq!(ran.result(), None);
}

// Opening a file is refused, not fatal: std and glibc try to read a file of /proc now and then
// and cope without it (syscalls_*.rs, REFUSED).
#[test]
fn opening_a_file_on_the_engine_thread_is_refused() {
    let ran = probe("open", &[]);
    assert_eq!(ran.layers().seccomp, Layer::On);
    assert_eq!(ran.result().as_deref(), Some("EACCES"), "{:?}", ran.lines);
    assert_eq!(ran.status.code(), Some(0));
}

// Without the filter (CODE_RUNNER_TEST_TRACE), Landlock alone keeps the engine thread from the
// file system and, from ABI 4, from TCP: it is in force on that thread, not only on main.
#[test]
fn the_engine_thread_is_under_landlock() {
    let without_filter = [("CODE_RUNNER_TEST_TRACE", "1")];
    let open = probe("open", &without_filter);
    assert_eq!(open.layers().seccomp, Layer::Off);
    // The kernels the runner is tested on (Docker Desktop's, CI's) have Landlock.
    assert!(
        matches!(open.layers().landlock, Layer::On | Layer::Partial),
        "{:?}",
        open.lines
    );
    assert_eq!(open.result().as_deref(), Some("EACCES"), "{:?}", open.lines);
    let connect = probe("connect", &without_filter);
    if connect.layers().landlock == Layer::On {
        assert_eq!(
            connect.result().as_deref(),
            Some("EACCES"),
            "{:?}",
            connect.lines
        );
    }
    // The scope of abstract unix sockets (ABI 6): this test's socket is outside the sandbox.
    let name = format!("code-runner-probe-{}", std::process::id());
    let addr = SocketAddr::from_abstract_name(name.as_bytes()).expect("an abstract name");
    let _listener = UnixListener::bind_addr(&addr).expect("binds");
    let abstract_socket = probe(
        "abstract",
        &[
            ("CODE_RUNNER_TEST_TRACE", "1"),
            ("CODE_RUNNER_PROBE_SOCKET", &name),
        ],
    );
    if abstract_socket.layers().landlock == Layer::On {
        assert_eq!(
            abstract_socket.result().as_deref(),
            Some("EPERM"),
            "{:?}",
            abstract_socket.lines
        );
    }
}

// Read from outside, while the process waits for its start: it may not open /proc itself.
#[test]
fn rlimits_are_set() {
    let mut child = Command::new(env!("CARGO_BIN_EXE_code-runner-run"))
        .env_clear()
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .expect("the run process starts");
    let mut ready = String::new();
    BufReader::new(child.stdout.take().expect("stdout"))
        .read_line(&mut ready)
        .expect("a ready line");
    let limits = std::fs::read_to_string(format!("/proc/{}/limits", child.id())).expect("limits");
    drop(child.stdin.take());
    assert_eq!(child.wait().expect("waits").code(), Some(0));
    let limit = |name: &str| {
        let line = limits
            .lines()
            .find(|l| l.starts_with(name))
            .unwrap_or_else(|| panic!("{name}: {limits}"));
        line[name.len()..]
            .split_whitespace()
            .take(2)
            .collect::<Vec<_>>()
            .join(" ")
    };
    assert_eq!(limit("Max open files"), "8 8");
    assert_eq!(limit("Max file size"), "0 0");
    assert_eq!(limit("Max core file size"), "0 0");
    assert_eq!(limit("Max cpu time"), "60 60");
}

const START: &str = r#"{"start":{"protocol":1,"runId":"00000000-0000-4000-8000-000000000001","script":"result = 1","stubs":"","functions":[],"limits":{"cpuMs":10000,"memoryBytes":67108864,"idleMs":130000,"resultBytes":24000}}}"#;

#[test]
fn missing_optional_layer_is_reported() {
    let ran = run(&[], &[("CODE_RUNNER_TEST_NO_LANDLOCK", "1")], &[START]);
    assert_eq!(
        ran.layers(),
        Layers {
            landlock: Layer::Off,
            ..ON
        }
    );
    assert_eq!(
        ran.lines.get(1).map(String::as_str),
        Some(r#"{"type":"done","result":1}"#)
    );
    assert_eq!(ran.status.code(), Some(0));
    if landlock() == Layer::Off {
        eprintln!("Landlock is off on this kernel anyway");
    }
}

#[test]
fn missing_required_layer_refuses_runs() {
    let ran = run(&[], &[("CODE_RUNNER_TEST_FAIL_SECCOMP", "1")], &[START]);
    assert_eq!(ran.lines, [r#"{"error":"sandbox"}"#]);
    assert_eq!(ran.status.code(), Some(70));
}

// Security review L4: a run process whose parent ends is killed by the kernel (PR_SET_PDEATHSIG),
// even while its input stays open. Its parent here is a shell that starts it, waits until it is
// ready (closed in its sandbox, the signal set), and is then killed.
#[test]
fn a_run_process_dies_with_its_parent() {
    let mut shell = Command::new("/bin/sh")
        // The input through fd 3: an asynchronous list gets /dev/null as its fd 0 first.
        .args([
            "-c",
            "exec 3<&0; \"$0\" <&3 3<&- & echo $!; wait",
            env!("CARGO_BIN_EXE_code-runner-run"),
        ])
        .env_clear()
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .expect("the shell starts");
    // The run process inherits the shell's input, a pipe this test keeps open, and its output.
    let _input = shell.stdin.take().expect("stdin");
    let mut out = BufReader::new(shell.stdout.take().expect("stdout"));
    let (mut pid, mut ready) = (None, false);
    while pid.is_none() || !ready {
        let mut line = String::new();
        assert!(
            out.read_line(&mut line).expect("reads") > 0,
            "no pid or ready line"
        );
        match line.trim().parse::<u32>() {
            Ok(n) => pid = Some(n),
            Err(_) => ready = matches!(FromRun::read(line.trim()), Ok(FromRun::Ready(_))),
        }
    }
    let pid = pid.expect("a pid");
    shell.kill().expect("kills the shell");
    shell.wait().expect("waits");
    let state = || {
        let stat = std::fs::read_to_string(format!("/proc/{pid}/stat")).unwrap_or_default();
        stat.rsplit(')')
            .next()
            .and_then(|rest| rest.split_whitespace().next())
            .map(str::to_owned)
    };
    // A zombie of the run process counts as gone: it has ended.
    let gone = (0..100).any(|_| {
        let ended = matches!(state().as_deref(), None | Some("Z" | "X"));
        if !ended {
            std::thread::sleep(std::time::Duration::from_millis(50));
        }
        ended
    });
    assert!(
        gone,
        "the run process {pid} outlived its parent: {:?}",
        state()
    );
}
