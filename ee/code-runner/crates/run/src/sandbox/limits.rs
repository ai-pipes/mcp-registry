// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The process's own limits: its rlimits and `no_new_privs`.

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
    // of this process.
    let on = unsafe {
        libc::prctl(libc::PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) == 0
            && libc::prctl(libc::PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0) == 1
    };
    if on { Layer::On } else { Layer::Failed }
}
