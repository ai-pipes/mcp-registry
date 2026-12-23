// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The process's own limits: its rlimits, its death with the service, and `no_new_privs`.

use code_runner_protocol::line::Layer;

/// The rlimits of a run process, soft and hard alike: no new file descriptors past 8 (it has 3),
/// no file written, no core dump, and 60 s of CPU as a backstop (the service's step deadline comes
/// first).
const RLIMITS: [(libc::__rlimit_resource_t, libc::rlim_t); 4] = [
    (libc::RLIMIT_NOFILE, 8),
    (libc::RLIMIT_FSIZE, 0),
    (libc::RLIMIT_CORE, 0),
    (libc::RLIMIT_CPU, 60),
];

/// Sets every rlimit; on only when all of them are set.
pub fn rlimits() -> Layer {
    let mut all = true;
    for (resource, value) in RLIMITS {
        all &= set(resource, value);
    }
    if all { Layer::On } else { Layer::Failed }
}

#[allow(unsafe_code, reason = "setrlimit(2) has no safe wrapper in std")]
fn set(resource: libc::__rlimit_resource_t, value: libc::rlim_t) -> bool {
    let limit = libc::rlimit {
        rlim_cur: value,
        rlim_max: value,
    };
    // SAFETY: setrlimit(2) reads the rlimit passed by reference, which lives through the call, and
    // writes no memory of this process. Lowering a limit needs no privilege.
    unsafe { libc::setrlimit(resource, &raw const limit) == 0 }
}

/// Sets `no_new_privs` (it is never unset) and reads it back.
#[allow(unsafe_code, reason = "prctl(2) has no safe wrapper in std")]
pub fn no_new_privs() -> Layer {
    // SAFETY: PR_SET_NO_NEW_PRIVS and PR_GET_NO_NEW_PRIVS take plain integers and touch no memory
    // of this process. The kernel reads the arguments as unsigned longs, so they go as such.
    let on = unsafe {
        libc::prctl(libc::PR_SET_NO_NEW_PRIVS, ONE, ZERO, ZERO, ZERO) == 0
            && libc::prctl(libc::PR_GET_NO_NEW_PRIVS, ZERO, ZERO, ZERO, ZERO) == 1
    };
    if on { Layer::On } else { Layer::Failed }
}

const ZERO: libc::c_ulong = 0;
const ONE: libc::c_ulong = 1;

/// Has the kernel kill this process when its parent, the service, ends (security review L4): a
/// service that is not PID 1 (an init in the container, a shared PID namespace, a bare binary)
/// leaves no run behind. `parent` is the parent read before; when it is gone already, the
/// process exits at once. Whether the signal is set. It needs no system call
/// afterwards, so the filter allows nothing for it.
#[allow(unsafe_code, reason = "prctl(2) has no safe wrapper in std")]
pub fn die_with_parent(parent: u32) -> bool {
    let signal = libc::c_ulong::try_from(libc::SIGKILL).unwrap_or(ZERO);
    // SAFETY: PR_SET_PDEATHSIG takes plain integers and touches no memory of this process.
    let set = unsafe { libc::prctl(libc::PR_SET_PDEATHSIG, signal, ZERO, ZERO, ZERO) == 0 };
    // The parent may have ended before the signal was set: then this process has been handed to
    // another, and nobody will ever read it. (One that ended before `parent` was read leaves the
    // input at its end, and the process exits at its first read.)
    if std::os::unix::process::parent_id() != parent {
        std::process::exit(1);
    }
    set
}
