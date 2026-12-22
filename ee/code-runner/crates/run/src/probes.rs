// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The sandbox's probes (feature `probes` only, never in a published build): `--probe <name>`
//! closes the process as for a run, sends the ready line, then tries one forbidden thing on the
//! engine thread and prints what came of it, `{"probe":"<name>","result":"<errno name|allowed>"}`,
//! unless the filter kills the process first (SIGSYS). Each forbidden thing is the system call std
//! makes for it, except a memory fault and a `sigaction`, which safe Rust cannot make
//! (`sandbox/faults.rs`).

use std::{
    io::{self, Write},
    net::{Ipv4Addr, TcpStream},
    os::unix::process::CommandExt,
    process::Command,
};

/// The probe named in the arguments, `--probe <name>`.
#[must_use]
pub fn named() -> Option<String> {
    let mut args = std::env::args().skip(1);
    match (args.next().as_deref(), args.next()) {
        (Some("--probe"), Some(name)) => Some(name),
        _ => None,
    }
}

/// Runs the probe and prints its result.
pub fn run(name: &str, out: &mut impl Write) -> io::Result<()> {
    let result = match name {
        // Nothing forbidden: the layers alone.
        "none" => Ok(()),
        // openat
        "open" => std::fs::File::open("/etc/passwd").map(drop),
        // socket, then connect (Landlock denies TCP connect from ABI 4)
        "socket" | "connect" => TcpStream::connect((Ipv4Addr::LOCALHOST, 9)).map(drop),
        // clone or clone3, for the child that would run the program
        "fork" => Command::new("/bin/true").spawn().map(drop),
        // clone3 or clone, for a thread
        "thread" => std::thread::Builder::new().spawn(|| ()).and_then(|t| {
            t.join()
                .map_err(|_| io::Error::other("the thread panicked"))
        }),
        // execve, in this very process
        "execve" => Err(Command::new("/bin/true").exec()),
        // socket, then connect to an abstract unix socket outside the sandbox (Landlock scopes
        // them from ABI 6)
        "abstract" => abstract_socket(),
        // a real memory fault: std's SIGSEGV handler sets the default action back with
        // rt_sigaction, and the fault ends the process by SIGSEGV
        "fault" => memory_fault(),
        // rt_sigaction for a signal other than SIGSEGV and SIGBUS
        "sigaction" => sigaction_usr1(),
        _ => Err(io::Error::other("no such probe")),
    };
    let result = match result {
        Ok(()) => "allowed".to_owned(),
        Err(e) => errno(&e),
    };
    writeln!(out, r#"{{"probe":"{name}","result":"{result}"}}"#)?;
    out.flush()
}

#[cfg(target_os = "linux")]
fn abstract_socket() -> io::Result<()> {
    use std::os::{linux::net::SocketAddrExt, unix::net::SocketAddr, unix::net::UnixStream};
    let name = std::env::var("CODE_RUNNER_PROBE_SOCKET").map_err(io::Error::other)?;
    let addr = SocketAddr::from_abstract_name(name.as_bytes())?;
    UnixStream::connect_addr(&addr).map(drop)
}

#[cfg(not(target_os = "linux"))]
fn abstract_socket() -> io::Result<()> {
    Err(io::Error::other("Linux only"))
}

#[cfg(target_os = "linux")]
fn memory_fault() -> io::Result<()> {
    crate::sandbox::faults::memory_fault();
    Err(io::Error::other("the read did not fault"))
}

#[cfg(target_os = "linux")]
fn sigaction_usr1() -> io::Result<()> {
    crate::sandbox::faults::sigaction_usr1()
}

#[cfg(not(target_os = "linux"))]
fn memory_fault() -> io::Result<()> {
    Err(io::Error::other("Linux only"))
}

#[cfg(not(target_os = "linux"))]
fn sigaction_usr1() -> io::Result<()> {
    Err(io::Error::other("Linux only"))
}

fn errno(e: &io::Error) -> String {
    match e.raw_os_error() {
        Some(1) => "EPERM".to_owned(),
        Some(2) => "ENOENT".to_owned(),
        Some(13) => "EACCES".to_owned(),
        Some(111) if cfg!(target_os = "linux") => "ECONNREFUSED".to_owned(),
        Some(n) => format!("errno {n}"),
        None => e.to_string().replace('"', "'"),
    }
}
