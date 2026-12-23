// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The system calls a run process makes on x86_64 once its filter is on. strace sees no system
//! call of an emulated x86_64 process on an arm64 host, so this list is the aarch64 one
//! (`syscalls_aarch64.rs`, traced) by name, plus the x86_64-only calls the runtime may make in
//! their place; CI on x86_64 runs the whole corpus under the filter (`tests/sandbox_corpus.rs`).
//! `read`, `write`, `mmap`, `mprotect`, `tgkill` and `rt_sigaction` are allowed with narrowed
//! arguments (`seccomp.rs`), so they are not listed.

use seccompiler::TargetArch;

pub const ARCH: TargetArch = TargetArch::x86_64;

/// Allowed with any arguments; see `syscalls_aarch64.rs` for why each is here.
pub const ALLOWED: &[i64] = &[
    libc::SYS_munmap,
    libc::SYS_mremap,
    libc::SYS_madvise,
    libc::SYS_brk,
    libc::SYS_futex,
    libc::SYS_sched_getaffinity,
    libc::SYS_getrandom,
    libc::SYS_sigaltstack,
    libc::SYS_rt_sigprocmask,
    libc::SYS_exit,
    libc::SYS_exit_group,
    libc::SYS_clock_gettime,
    libc::SYS_clock_nanosleep,
    libc::SYS_sched_yield,
    libc::SYS_rt_sigreturn,
    // not traced: a timed sleep or futex wait interrupted by a stop and a continue (SIGSTOP and
    // SIGCONT, or a cgroup freeze, `docker pause`) resumes through restart_syscall; without it the
    // run would end by SIGSYS, which reads as a call outside the list
    libc::SYS_restart_syscall,
    libc::SYS_getpid,
    libc::SYS_gettid,
    // x86_64 only: the vDSO's fallback for gettimeofday
    libc::SYS_gettimeofday,
];

/// Refused with EACCES instead of killing the process (see `syscalls_aarch64.rs`); x86_64 still
/// has the old `open`, which glibc no longer uses but other code could.
pub const REFUSED: &[i64] = &[libc::SYS_openat, libc::SYS_open];
