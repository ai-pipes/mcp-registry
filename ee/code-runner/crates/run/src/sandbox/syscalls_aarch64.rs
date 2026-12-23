// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The system calls a run process makes on aarch64 once its filter is on: traced on the engine's
//! whole test corpus (`make code-runner-syscalls`, 109 run processes), every call after the point
//! where the filter goes on. The ones the trace did not show are marked, with why they are here.
//! `read`, `write`, `mmap`, `mprotect`, `tgkill` and `rt_sigaction` are allowed with narrowed
//! arguments (`seccomp.rs`), so they are not listed.

use seccompiler::TargetArch;

pub const ARCH: TargetArch = TargetArch::aarch64;

/// Allowed with any arguments.
pub const ALLOWED: &[i64] = &[
    // memory: the allocator and Monty's lists
    libc::SYS_munmap,
    libc::SYS_mremap,
    libc::SYS_madvise,
    // not traced: the main thread's allocations (the main arena grows with brk), on a panic
    libc::SYS_brk,
    // the engine thread and the main thread, and std's locks
    libc::SYS_futex,
    // std::thread::available_parallelism (its cgroup file is refused, `REFUSED`)
    libc::SYS_sched_getaffinity,
    // hash seeds
    libc::SYS_getrandom,
    // the engine thread's end: its signal stack goes, then the thread
    libc::SYS_sigaltstack,
    libc::SYS_rt_sigprocmask,
    libc::SYS_exit,
    libc::SYS_exit_group,
    // not traced: clocks when the vDSO cannot answer (a thread's CPU clock, some hypervisors)
    libc::SYS_clock_gettime,
    // not traced: a sleep in Monty (std::thread::sleep), a lock's backoff
    libc::SYS_clock_nanosleep,
    libc::SYS_sched_yield,
    // not traced: the return from a signal handler (std's stack overflow handler), and what
    // abort needs before its SIGABRT (`tgkill`, narrowed)
    libc::SYS_rt_sigreturn,
    // not traced: a timed sleep or futex wait interrupted by a stop and a continue (SIGSTOP and
    // SIGCONT, or a cgroup freeze, `docker pause`) resumes through restart_syscall; without it the
    // run would end by SIGSYS, which reads as a call outside the list
    libc::SYS_restart_syscall,
    libc::SYS_getpid,
    libc::SYS_gettid,
];

/// Refused with EACCES instead of killing the process: std and glibc read a file now and then and
/// cope when they cannot (`/proc/self/cgroup` for available_parallelism, the type checker asks;
/// `/proc/sys/vm/overcommit_memory` when malloc shrinks a heap). Landlock refuses them the same way.
pub const REFUSED: &[i64] = &[libc::SYS_openat];
