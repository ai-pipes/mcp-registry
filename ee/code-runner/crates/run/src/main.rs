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

use std::{
    io::{self, BufRead, Write},
    process::ExitCode,
    thread,
};

use code_runner_engine::{Started, Step};
use code_runner_protocol::line::{FromRun, Layers, ToRun};

/// The allocator that counts every live byte, for Monty's limit and the hard ceiling.
#[global_allocator]
static ALLOC: monty_alloc::LimitedAllocator = monty_alloc::LimitedAllocator;

/// The engine's thread stack: Monty and its type checker recurse on deep code.
const STACK_BYTES: usize = 16 << 20;

/// Ends the process: the run is over or the service broke the protocol.
enum End {
    Done,
    Refused,
    Gone,
}

fn main() -> ExitCode {
    // Created at once, before any script: the whole run lives on it.
    let engine = thread::Builder::new()
        .name("engine".to_owned())
        .stack_size(STACK_BYTES)
        .spawn(serve);
    let ended = match engine {
        Ok(thread) => thread.join(),
        Err(_) => return ExitCode::from(1),
    };
    match ended {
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

/// The run, from the ready line to its end.
fn serve() -> End {
    let mut input = io::stdin().lock();
    let mut out = io::stdout().lock();
    // Task 6 turns the sandbox layers on before this line.
    if send(&mut out, &FromRun::ready_line(&Layers::OFF)).is_err() {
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
