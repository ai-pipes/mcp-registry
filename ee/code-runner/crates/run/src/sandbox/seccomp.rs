// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The seccomp filter: an allow-list of system calls per architecture (`syscalls_*.rs`, from a trace
//! of the engine's test corpus, `make code-runner-syscalls`); any other call kills the process. It
//! goes on every thread at once (TSYNC). Opening a file is refused with EACCES rather than killing
//! (`REFUSED`): a second filter, stacked on the first, answers those calls, and the kernel takes
//! the stricter answer of the two. A few calls are allowed with their arguments narrowed:
//! `read` from standard input only, `write` to standard output and error only, `mmap` and
//! `mprotect` never executable, and `tgkill` to this process only (`abort` raises SIGABRT that
//! way: a stack overflow or a double panic then shows as SIGABRT, not as a forbidden call).

use std::collections::BTreeMap;

use code_runner_protocol::line::Layer;
use seccompiler::{
    BpfProgram, SeccompAction, SeccompCmpArgLen, SeccompCmpOp, SeccompCondition, SeccompFilter,
    SeccompRule,
};

#[cfg(target_arch = "aarch64")]
use super::syscalls_aarch64::{ALLOWED, ARCH, REFUSED};
#[cfg(target_arch = "x86_64")]
use super::syscalls_x86_64::{ALLOWED, ARCH, REFUSED};

/// Puts the filters on every thread of the process.
pub fn filter() -> Layer {
    // The refusing filter first: the allow-list forbids the seccomp call itself.
    let applied = programs().and_then(|(allow, refuse)| {
        seccompiler::apply_filter_all_threads(&refuse)?;
        seccompiler::apply_filter_all_threads(&allow)
    });
    match applied {
        Ok(()) => Layer::On,
        Err(_) => Layer::Failed,
    }
}

/// A rule that holds when argument `arg` (a 32-bit one) is `value`, or has none of `mask`'s bits.
fn when(arg: u8, op: SeccompCmpOp, value: u64) -> Result<SeccompRule, seccompiler::Error> {
    let condition = SeccompCondition::new(arg, SeccompCmpArgLen::Dword, op, value)?;
    Ok(SeccompRule::new(vec![condition])?)
}

/// The calls allowed with narrowed arguments, each with its rules (any one of them allows it).
fn narrowed() -> Result<BTreeMap<i64, Vec<SeccompRule>>, seccompiler::Error> {
    let pid = u64::from(std::process::id());
    let no_exec = || when(2, SeccompCmpOp::MaskedEq(libc::PROT_EXEC as u64), 0);
    Ok(BTreeMap::from([
        (libc::SYS_read, vec![when(0, SeccompCmpOp::Eq, 0)?]),
        (
            libc::SYS_write,
            vec![when(0, SeccompCmpOp::Eq, 1)?, when(0, SeccompCmpOp::Eq, 2)?],
        ),
        (libc::SYS_mmap, vec![no_exec()?]),
        (libc::SYS_mprotect, vec![no_exec()?]),
        (libc::SYS_tgkill, vec![when(0, SeccompCmpOp::Eq, pid)?]),
        // std's SIGSEGV/SIGBUS handler, on a fault outside a stack guard page, sets the default
        // action back with sigaction() and returns, so the fault ends the process by SIGSEGV or
        // SIGBUS. Without this a real memory fault in Monty (the likeliest sign of an escape
        // attempt) would end it by SIGSYS, which says "a call outside the list". No other signal.
        (
            libc::SYS_rt_sigaction,
            vec![
                when(0, SeccompCmpOp::Eq, libc::SIGSEGV as u64)?,
                when(0, SeccompCmpOp::Eq, libc::SIGBUS as u64)?,
            ],
        ),
    ]))
}

/// The allow-list, which kills on any other call, and the filter that refuses `REFUSED` (the
/// allow-list lets those through to it).
fn programs() -> Result<(BpfProgram, BpfProgram), seccompiler::Error> {
    let mut rules = narrowed()?;
    for nr in ALLOWED.iter().chain(REFUSED) {
        rules.entry(*nr).or_default();
    }
    let allow = SeccompFilter::new(
        rules,
        SeccompAction::KillProcess,
        SeccompAction::Allow,
        ARCH,
    )?;
    let refuse = SeccompFilter::new(
        REFUSED.iter().map(|nr| (*nr, Vec::new())).collect(),
        SeccompAction::Allow,
        SeccompAction::Errno(libc::EACCES as u32),
        ARCH,
    )?;
    Ok((allow.try_into()?, refuse.try_into()?))
}

#[cfg(test)]
mod tests {
    use super::{ALLOWED, REFUSED, narrowed, programs};

    /// The calls design 13 never allows, as this architecture numbers them.
    fn never() -> Vec<(&'static str, i64)> {
        let common = [
            ("openat", libc::SYS_openat),
            ("openat2", libc::SYS_openat2),
            ("socket", libc::SYS_socket),
            ("connect", libc::SYS_connect),
            ("bind", libc::SYS_bind),
            ("execve", libc::SYS_execve),
            ("execveat", libc::SYS_execveat),
            ("clone", libc::SYS_clone),
            ("clone3", libc::SYS_clone3),
            ("ptrace", libc::SYS_ptrace),
            ("process_vm_readv", libc::SYS_process_vm_readv),
            ("process_vm_writev", libc::SYS_process_vm_writev),
            ("kill", libc::SYS_kill),
            ("tkill", libc::SYS_tkill),
            ("mount", libc::SYS_mount),
            ("unshare", libc::SYS_unshare),
            ("setns", libc::SYS_setns),
            ("bpf", libc::SYS_bpf),
            ("keyctl", libc::SYS_keyctl),
            ("io_uring_setup", libc::SYS_io_uring_setup),
            ("io_uring_enter", libc::SYS_io_uring_enter),
            ("io_uring_register", libc::SYS_io_uring_register),
            ("userfaultfd", libc::SYS_userfaultfd),
            ("perf_event_open", libc::SYS_perf_event_open),
            ("prctl", libc::SYS_prctl),
            ("seccomp", libc::SYS_seccomp),
            ("landlock_restrict_self", libc::SYS_landlock_restrict_self),
        ];
        #[cfg(target_arch = "x86_64")]
        let only_here = [
            ("open", libc::SYS_open),
            ("creat", libc::SYS_creat),
            ("fork", libc::SYS_fork),
            ("vfork", libc::SYS_vfork),
        ];
        #[cfg(not(target_arch = "x86_64"))]
        let only_here: [(&'static str, i64); 0] = [];
        common.into_iter().chain(only_here).collect()
    }

    #[test]
    fn the_list_has_none_of_the_calls_never_allowed() {
        let narrowed = narrowed().expect("rules");
        for (name, nr) in never() {
            assert!(!ALLOWED.contains(&nr), "{name} is allowed");
            assert!(!narrowed.contains_key(&nr), "{name} is allowed");
        }
    }

    #[test]
    fn the_list_has_no_call_twice_and_none_narrowed() {
        let narrowed = narrowed().expect("rules");
        let mut seen = std::collections::BTreeSet::new();
        for nr in ALLOWED {
            assert!(seen.insert(*nr), "{nr} twice");
            assert!(!narrowed.contains_key(nr), "{nr} is narrowed already");
        }
    }

    // Opening a file is never allowed: it is refused with EACCES, never let through.
    #[test]
    fn refused_calls_are_never_allowed_calls() {
        let narrowed = narrowed().expect("rules");
        for nr in REFUSED {
            assert!(!ALLOWED.contains(nr) && !narrowed.contains_key(nr), "{nr}");
            assert!(never().iter().any(|(_, n)| n == nr), "{nr}");
        }
    }

    #[test]
    fn the_filters_compile() {
        let (allow, refuse) = programs().expect("programs");
        assert!(!allow.is_empty() && !refuse.is_empty());
    }
}
