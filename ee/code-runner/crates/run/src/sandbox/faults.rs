// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Two probes that safe Rust cannot make (feature `probes` only, never in a published build): a
//! real memory fault, and a `sigaction` of a signal the filter does not let a handler be set for.
//! They are the only `unsafe` of the run process besides `prctl` and `setrlimit` (`limits.rs`).

/// Reads an address no mapping holds (the first page is never mapped), far from any stack guard
/// page: the CPU faults, and the process must end by SIGSEGV, as for a real fault in Monty.
#[allow(
    unsafe_code,
    reason = "a real memory fault cannot be made in safe Rust"
)]
pub fn memory_fault() {
    let unmapped = std::ptr::with_exposed_provenance::<u8>(16);
    // SAFETY: not sound, on purpose: the read faults and the process ends by SIGSEGV before any
    // value is used. A volatile read is never elided, so the fault happens here.
    let _ = unsafe { std::ptr::read_volatile(unmapped) };
}

/// Asks for the handler of SIGUSR1 (it changes nothing); the filter allows `rt_sigaction` only
/// for SIGSEGV and SIGBUS, so the process must end by SIGSYS.
#[allow(unsafe_code, reason = "sigaction(2) has no safe wrapper in std")]
pub fn sigaction_usr1() -> std::io::Result<()> {
    let mut old = std::mem::MaybeUninit::<libc::sigaction>::zeroed();
    // SAFETY: a null new action only reads the current one into `old`, which lives through the
    // call and is large enough for it.
    let r = unsafe { libc::sigaction(libc::SIGUSR1, std::ptr::null(), old.as_mut_ptr()) };
    if r == 0 {
        Ok(())
    } else {
        Err(std::io::Error::last_os_error())
    }
}
