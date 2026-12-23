// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! `engine_corpus_under_sandbox`: the engine's whole test corpus (`crates/engine/tests/corpus`),
//! with its expectations unchanged, run through `code-runner-run` with its sandbox layers on.
//!
//! The corpus reaches the engine only as `code_runner_engine`; here that name is this crate, whose
//! `start` and `Session` drive one run process per run, as the service does: a step is the line the
//! process sends, a process past its memory ceiling (exit 65) fails its run as the service fails it,
//! and any other end (SIGSYS above all: a system call outside the filter) fails the test. Every
//! process must report its required layers on and exit 0.
//!
//! Two kinds of case cannot go through a process the way the corpus states them, and go through
//! the engine in this process instead (each says so on stderr):
//! - an answer the protocol refuses (an integer past 4300 digits, `1e400`): the service answers
//!   400 and no run process ever sees it; the run is closed and goes on here, from a copy of it
//!   kept in step in this process while it is paused (so a timed answer is not charged a replay);
//! - a step whose text holds serde_json's private marker keys, which `RawValue` cannot carry: the
//!   run is replayed here, and its step must be the process's line byte for byte.
//!
//! Like the service, a run takes a process that is ready already, and a ready one is started in its
//! place apart: the corpus's time bounds are the engine's, not a process start's.
//!
//! With `CODE_RUNNER_SYSCALLS_TRACE=<dir>` each process runs under `strace` into that directory,
//! with the filter left off (`CODE_RUNNER_TEST_TRACE`, a build with feature `probes`): that is how
//! `make code-runner-syscalls` collects the system calls of the corpus.

#![cfg(target_os = "linux")]

extern crate code_runner_engine as engine;
extern crate self as code_runner_engine;

use std::{
    fmt,
    io::{BufRead, BufReader, Write},
    os::unix::process::ExitStatusExt,
    process::{Child, ChildStdin, ChildStdout, Command, Stdio},
    sync::{
        Mutex, OnceLock, PoisonError,
        atomic::{AtomicU32, Ordering},
        mpsc,
    },
    thread::JoinHandle,
};

pub use code_runner_protocol::{Limits, Outcome, StartRun, json_number};
use code_runner_protocol::{
    Resume,
    line::{FromRun, Layer, ToRun},
};
use serde_json::value::RawValue;

#[path = "../../engine/tests/corpus/main.rs"]
mod engine_corpus_under_sandbox;

/// A step as the engine writes it: the line the run process sent, or the engine's own step for a
/// run that went on in this process.
pub enum Step {
    Line(Box<RawValue>),
    Here(engine::Step),
}

impl serde::Serialize for Step {
    fn serialize<S: serde::Serializer>(&self, s: S) -> Result<S::Ok, S::Error> {
        match self {
            Self::Line(line) => line.serialize(s),
            Self::Here(step) => step.serialize(s),
        }
    }
}

/// The step the service answers for a process that ended past its memory ceiling.
const OUT_OF_MEMORY: &str = r#"{"type":"failed","kind":"limit","message":"MemoryError: memory limit exceeded","limit":"memory"}"#;

pub enum Started {
    Paused(Session, Step),
    Ended(Step),
}

/// A run paused at call `seq`. Dropping it closes the run.
pub struct Session {
    run: Run,
    seq: u32,
}

/// Where a run goes on: its process, or this process (see the module's comment).
enum Run {
    Process(Box<Proc>),
    Here(engine::Session),
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct NotWaiting {
    pub seq: u32,
}

impl fmt::Display for NotWaiting {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "call {} is not waiting for an answer", self.seq)
    }
}

/// Processes being closed apart (see `Session::resume`).
static CLOSING: Mutex<Vec<JoinHandle<()>>> = Mutex::new(Vec::new());

/// Run processes that are ready, as the service keeps them.
static READY: Mutex<Vec<Proc>> = Mutex::new(Vec::new());

/// What the spawner thread is asked for: a ready process kept for a later run, or one handed back
/// at once to a run that found none ready.
enum Spawn {
    Ready,
    Now(mpsc::Sender<Proc>),
}

/// Starts every run process on a thread that lives as long as the tests: a run process dies with
/// the thread that started it (PR_SET_PDEATHSIG), as the service starts them on its runtime's
/// threads. A test's own thread is short-lived, so no process is ever started on one.
fn spawner() -> &'static Mutex<mpsc::Sender<Spawn>> {
    static SPAWNER: OnceLock<Mutex<mpsc::Sender<Spawn>>> = OnceLock::new();
    SPAWNER.get_or_init(|| {
        let (tx, rx) = mpsc::channel::<Spawn>();
        std::thread::spawn(move || {
            for ask in rx {
                let next = Proc::spawn();
                match ask {
                    Spawn::Ready => READY
                        .lock()
                        .unwrap_or_else(PoisonError::into_inner)
                        .push(next),
                    // The run waits on the other end; had it gone, the process is dropped.
                    Spawn::Now(reply) => drop(reply.send(next)),
                }
            }
        });
        Mutex::new(tx)
    })
}

/// Asks the spawner thread for something.
fn ask_spawner(ask: Spawn) {
    spawner()
        .lock()
        .unwrap_or_else(PoisonError::into_inner)
        .send(ask)
        .expect("the spawner thread lives as long as the tests");
}

/// A process for a run that found none ready: started on the spawner thread too, never on the
/// test's own thread, whose end would kill it by PR_SET_PDEATHSIG.
fn spawn_now() -> Proc {
    let (tx, rx) = mpsc::channel();
    ask_spawner(Spawn::Now(tx));
    rx.recv().expect("the spawner thread hands a process back")
}

#[must_use]
pub fn start(m: StartRun) -> Started {
    let closing: Vec<_> = CLOSING
        .lock()
        .unwrap_or_else(PoisonError::into_inner)
        .drain(..)
        .collect();
    for c in closing {
        c.join().expect("a closed run process exits 0");
    }
    let ready = READY.lock().unwrap_or_else(PoisonError::into_inner).pop();
    // None ready: this run's process first, then the next ready one.
    let mut proc = ready.unwrap_or_else(spawn_now);
    ask_spawner(Spawn::Ready);
    proc.start = Some(m.clone());
    proc.send(&ToRun::Start(m).line());
    proc.step()
}

/// Whether an answer surely holds an integer of more than 4300 digits, which the protocol refuses:
/// a quick look, so that a timed answer is not charged the protocol's reading of it.
fn too_many_digits(value: &str) -> bool {
    let (mut in_string, mut escaped, mut digits) = (false, false, 0_usize);
    for b in value.bytes() {
        if in_string {
            match b {
                _ if escaped => escaped = false,
                b'\\' => escaped = true,
                b'"' => in_string = false,
                _ => {}
            }
        } else if b.is_ascii_digit() {
            digits += 1;
            if digits > 4300 {
                return true;
            }
        } else {
            in_string = b == b'"';
            digits = 0;
        }
    }
    false
}

impl Session {
    #[must_use]
    pub fn seq(&self) -> u32 {
        self.seq
    }

    /// A resume for another call is refused here, as the service refuses it (409), and never
    /// reaches the process.
    pub fn resume(self, seq: u32, outcome: Outcome) -> Result<Started, (Session, NotWaiting)> {
        if seq != self.seq {
            return Err((self, NotWaiting { seq }));
        }
        let line = ToRun::Resume(Resume {
            seq,
            outcome: outcome.clone(),
        })
        .line();
        let surely_refused = matches!(&outcome, Outcome::Ok(v) if too_many_digits(v));
        match self.run {
            Run::Process(mut proc) if !surely_refused && ToRun::read(&line).is_some() => {
                proc.shadow =
                    proc.shadow
                        .take()
                        .and_then(|copy| match copy.resume(seq, outcome.clone()) {
                            Ok(engine::Started::Paused(copy, _)) => Some(copy),
                            _ => None,
                        });
                proc.answers.push((seq, outcome));
                proc.send(&line);
                Ok((*proc).step())
            }
            Run::Process(mut proc) => {
                eprintln!("answer {seq}: the protocol refuses it; the run goes on in this process");
                let copy = proc.shadow.take().expect("a paused run has its copy here");
                // The process is closed apart, its exit (and a quick look's verdict) checked at the
                // next start: the time of a timed answer is the engine's alone.
                let closing = std::thread::spawn(move || {
                    assert!(
                        ToRun::read(&line).is_none(),
                        "the protocol takes the answer"
                    );
                    drop(proc);
                });
                CLOSING
                    .lock()
                    .unwrap_or_else(PoisonError::into_inner)
                    .push(closing);
                Ok(here_step(copy.resume(seq, outcome)))
            }
            Run::Here(session) => Ok(here_step(session.resume(seq, outcome))),
        }
    }
}

/// A step of a run that goes on in this process.
fn here_step(r: Result<engine::Started, (engine::Session, engine::NotWaiting)>) -> Started {
    match r {
        Ok(engine::Started::Paused(session, step)) => {
            let seq = session.seq();
            Started::Paused(
                Session {
                    run: Run::Here(session),
                    seq,
                },
                Step::Here(step),
            )
        }
        Ok(engine::Started::Ended(step)) => Started::Ended(Step::Here(step)),
        Err((_, e)) => panic!("{e}"),
    }
}

/// The call a step line waits at, when it is a call (the engine writes `type` and `seq` first).
fn call_seq(line: &str) -> Option<u32> {
    let rest = line.strip_prefix(r#"{"type":"call","seq":"#)?;
    rest.split(',').next()?.parse().ok()
}

struct Proc {
    /// The run's start (once it has one) and the answers it got, to replay it in this process.
    start: Option<StartRun>,
    answers: Vec<(u32, Outcome)>,
    /// While the run is paused, the same run paused here.
    shadow: Option<engine::Session>,
    child: Child,
    stdin: ChildStdin,
    out: BufReader<ChildStdout>,
    /// Waited for already.
    done: bool,
}

/// Whether the processes run under `strace`, without their filter.
fn trace_dir() -> Option<String> {
    std::env::var("CODE_RUNNER_SYSCALLS_TRACE")
        .ok()
        .filter(|d| !d.is_empty())
}

impl Proc {
    /// A run process that is ready.
    fn spawn() -> Self {
        static N: AtomicU32 = AtomicU32::new(0);
        let bin = env!("CARGO_BIN_EXE_code-runner-run");
        let mut cmd = match trace_dir() {
            Some(dir) => {
                let n = N.fetch_add(1, Ordering::SeqCst);
                let mut cmd = Command::new("strace");
                cmd.args(["-f", "-qq", "-o", &format!("{dir}/run-{n}"), "--", bin])
                    .env_clear()
                    .env("CODE_RUNNER_TEST_TRACE", "1");
                cmd
            }
            None => {
                let mut cmd = Command::new(bin);
                cmd.env_clear();
                cmd
            }
        };
        let mut child = cmd
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()
            .expect("the run process starts");
        let stdin = child.stdin.take().expect("stdin");
        let out = BufReader::new(child.stdout.take().expect("stdout"));
        let mut proc = Self {
            start: None,
            answers: Vec::new(),
            shadow: None,
            child,
            stdin,
            out,
            done: false,
        };
        let ready = proc.line().expect("a ready line");
        let Ok(FromRun::Ready(layers)) = FromRun::read(&ready) else {
            panic!("not ready: {ready}");
        };
        let seccomp = if trace_dir().is_some() {
            Layer::Off
        } else {
            Layer::On
        };
        assert_eq!(
            (layers.no_new_privs, layers.seccomp, layers.rlimits),
            (Layer::On, seccomp, Layer::On),
            "{ready}"
        );
        assert_ne!(layers.landlock, Layer::Failed, "{ready}");
        proc
    }

    fn send(&mut self, line: &str) {
        // The process may have gone already: what it did is in its exit.
        let _ = writeln!(self.stdin, "{line}");
        let _ = self.stdin.flush();
    }

    fn line(&mut self) -> Option<String> {
        let mut s = String::new();
        match self.out.read_line(&mut s) {
            Ok(0) | Err(_) => None,
            Ok(_) => Some(s.trim_end_matches('\n').to_owned()),
        }
    }

    /// The process's next step; it must exit 0 after the last.
    fn step(mut self) -> Started {
        let Some(line) = self.line() else {
            let status = self.wait();
            assert_eq!(
                status.code(),
                Some(65),
                "the run process ended without its step: {status:?} (signal {:?})",
                status.signal()
            );
            let memory = RawValue::from_string(OUT_OF_MEMORY.to_owned()).expect("JSON");
            return Started::Ended(Step::Line(memory));
        };
        assert!(line.starts_with(r#"{"type":""#), "not a step: {line}");
        if FromRun::read(&line).is_err() {
            eprintln!("the service would refuse this step: {line:.200}");
        }
        let step = RawValue::from_string(line.clone()).map_or_else(
            |_| {
                eprintln!("the step holds a marker key: the run is replayed in this process");
                let (engine::Started::Paused(_, step) | engine::Started::Ended(step)) =
                    self.replay();
                let text = serde_json::to_string(&step).expect("a step serializes");
                assert_eq!(text, line, "the engine here and the run process disagree");
                Step::Here(step)
            },
            Step::Line,
        );
        match call_seq(&line) {
            Some(seq) => {
                if self.shadow.is_none() {
                    let engine::Started::Paused(copy, _) = self.replay() else {
                        panic!("the run here did not pause where its process did");
                    };
                    self.shadow = Some(copy);
                }
                Started::Paused(
                    Session {
                        run: Run::Process(Box::new(self)),
                        seq,
                    },
                    step,
                )
            }
            None => {
                let status = self.wait();
                assert_eq!(status.code(), Some(0), "after its last step: {status:?}");
                Started::Ended(step)
            }
        }
    }

    /// The run again, from its start through its answers, on the engine in this process.
    fn replay(&self) -> engine::Started {
        let mut started = engine::start(self.start.clone().expect("a started run"));
        for (seq, outcome) in &self.answers {
            let engine::Started::Paused(session, _) = started else {
                panic!("the replayed run ended before answer {seq}");
            };
            started = session
                .resume(*seq, outcome.clone())
                .unwrap_or_else(|(_, e)| panic!("{e}"));
        }
        started
    }

    fn wait(&mut self) -> std::process::ExitStatus {
        self.done = true;
        self.child.wait().expect("waits")
    }
}

impl Drop for Proc {
    /// A paused run is closed: its process must exit 0.
    fn drop(&mut self) {
        if self.done {
            return;
        }
        self.send(r#"{"close":true}"#);
        let status = self.wait();
        if !std::thread::panicking() {
            assert_eq!(status.code(), Some(0), "after close: {status:?}");
        }
    }
}
