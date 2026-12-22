// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! `code-runner-run`: one run in a process of its own (design 8).
//!
//! The service starts it with an empty environment, as the leader of its own process group, and
//! talks to it in lines (`code_runner_protocol::line`): it says it is ready, takes one start, answers
//! it and every resume with a step, and exits 0 after the last step, on `close` or when its input
//! ends. Anything else (a second start, a message it does not expect) ends it with 2; a panic sends
//! `{"error":"panic"}` and ends it with 1. Its memory is bounded twice: Monty's own limit raises
//! MemoryError in the script, and the allocator's hard ceiling, armed once the start is read, ends
//! the process with 65 (`monty_types::OOM_EXIT_CODE`) whatever allocates past it.
//!
//! Before its ready line it closes itself in its sandbox (`sandbox`, design 13): rlimits,
//! `no_new_privs` and Landlock on the main thread; then the engine thread, the only other thread it
//! will ever have; then the seccomp filter on both. Without a required layer it sends
//! `{"error":"sandbox"}` and exits 70, before it reads anything.

mod sandbox;

#[cfg(feature = "probes")]
mod probes;

use std::{
    io::{self, BufRead, Write},
    process::ExitCode,
    sync::mpsc,
    thread,
};

use code_runner_engine::{Started, Step};
use code_runner_protocol::line::{FromRun, Layers, ToRun};

/// The allocator that counts every live byte, for Monty's limit and the hard ceiling.
#[global_allocator]
static ALLOC: monty_alloc::LimitedAllocator = monty_alloc::LimitedAllocator;

/// The engine's thread stack: Monty and its type checker recurse on deep code.
const STACK_BYTES: usize = 16 << 20;

/// The exit of a process without a required sandbox layer.
const NO_SANDBOX: u8 = 70;

/// Ends the process: the run is over or the service broke the protocol.
enum End {
    Done,
    Refused,
    Gone,
}

fn main() -> ExitCode {
    let closing = sandbox::close();
    // Created before the filter, which forbids new threads, and waiting until it is on: the whole
    // run lives on it.
    let (parked, is_parked) = mpsc::channel::<()>();
    let (go, gone) = mpsc::channel::<Layers>();
    let engine = thread::Builder::new()
        .name("engine".to_owned())
        .stack_size(STACK_BYTES)
        .spawn(move || {
            let _ = parked.send(());
            match gone.recv() {
                Ok(layers) => work(&layers),
                Err(_) => End::Gone,
            }
        });
    let Ok(engine) = engine else {
        return ExitCode::from(1);
    };
    // The thread has made its own start-up calls (its signal stack among them) by now.
    if is_parked.recv().is_err() {
        return ExitCode::from(1);
    }
    let layers = match closing.seal() {
        Ok(layers) => layers,
        Err(_) => {
            let mut out = io::stdout().lock();
            let _ = writeln!(out, "{}", FromRun::error_line("sandbox"));
            let _ = out.flush();
            return ExitCode::from(NO_SANDBOX);
        }
    };
    if go.send(layers).is_err() {
        return ExitCode::from(1);
    }
    match engine.join() {
        Ok(End::Done | End::Gone) => ExitCode::SUCCESS,
        Ok(End::Refused) => ExitCode::from(2),
        Err(_) => {
            let mut out = io::stdout().lock();
            let _ = writeln!(out, "{}", FromRun::error_line("panic"));
            let _ = out.flush();
            ExitCode::from(1)
        }
    }
}

/// What the engine thread does once the sandbox is on: the run, or a probe.
fn work(layers: &Layers) -> End {
    #[cfg(feature = "probes")]
    if let Some(name) = probes::named() {
        let mut out = io::stdout().lock();
        if send(&mut out, &FromRun::ready_line(layers)).is_err() {
            return End::Gone;
        }
        return match probes::run(&name, &mut out) {
            Ok(()) => End::Done,
            Err(_) => End::Gone,
        };
    }
    serve(layers)
}

/// The run, from the ready line to its end.
fn serve(layers: &Layers) -> End {
    let mut input = io::stdin().lock();
    let mut out = io::stdout().lock();
    if send(&mut out, &FromRun::ready_line(layers)).is_err() {
        return End::Gone;
    }
    let m = match read(&mut input) {
        Read::Gone => return End::Gone,
        Read::Message(ToRun::Start(m)) => m,
        Read::Message(_) | Read::Stray => return End::Refused,
    };
    // Before the type check, which allocates outside Monty's accounting.
    let memory = usize::try_from(m.limits.memory_bytes).unwrap_or(usize::MAX);
    let ceiling = monty_types::memory_limit_with_headroom(Some(memory), true);
    if monty_alloc::set_hard_limit(ceiling).is_err() {
        return End::Refused;
    }
    let mut started = code_runner_engine::start(m);
    loop {
        let (session, step) = match started {
            Started::Ended(step) => {
                let _ = send_step(&mut out, &step);
                return End::Done;
            }
            Started::Paused(session, step) => (session, step),
        };
        if send_step(&mut out, &step).is_err() {
            return End::Gone;
        }
        started = match read(&mut input) {
            Read::Gone | Read::Message(ToRun::Close) => return End::Done,
            Read::Message(ToRun::Resume(r)) => match session.resume(r.seq, r.outcome) {
                Ok(next) => next,
                Err(_) => return End::Refused,
            },
            Read::Message(ToRun::Start(_)) | Read::Stray => return End::Refused,
        };
    }
}

/// What came on the input.
enum Read {
    Message(ToRun),
    /// A line that is no message.
    Stray,
    /// The input has ended: the service is gone.
    Gone,
}

fn read(input: &mut impl BufRead) -> Read {
    let mut line = String::new();
    match input.read_line(&mut line) {
        Ok(0) | Err(_) => Read::Gone,
        Ok(_) => ToRun::read(line.trim_end_matches('\n')).map_or(Read::Stray, Read::Message),
    }
}

fn send_step(out: &mut impl Write, step: &Step) -> io::Result<()> {
    let line = serde_json::to_string(step).map_err(io::Error::other)?;
    send(out, &line)
}

fn send(out: &mut impl Write, line: &str) -> io::Result<()> {
    out.write_all(line.as_bytes())?;
    out.write_all(b"\n")?;
    out.flush()
}
