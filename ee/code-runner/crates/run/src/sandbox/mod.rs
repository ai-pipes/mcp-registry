// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The OS layers a run process closes itself in before it reads a script (design 13): rlimits
//! (with its death when the service ends, `PR_SET_PDEATHSIG`), `no_new_privs`, Landlock, then the
//! seccomp filter.
//!
//! `no_new_privs` and Landlock bind the calling thread and the threads it creates afterwards, so
//! they go on first ([`close`]); then the process creates every thread it will ever have; then the
//! filter goes on all of them at once (TSYNC, [`Closing::seal`]), and it forbids creating threads.
//! The required layers are `no_new_privs`, the rlimits and the filter; Landlock is best effort.
//! Off Linux (development) every layer is off, and that is allowed there only.

#[cfg(all(target_os = "linux", feature = "probes"))]
pub mod faults;
#[cfg(target_os = "linux")]
mod landlock;
#[cfg(target_os = "linux")]
mod limits;
#[cfg(target_os = "linux")]
mod seccomp;
#[cfg(all(target_os = "linux", target_arch = "aarch64"))]
mod syscalls_aarch64;
#[cfg(all(target_os = "linux", target_arch = "x86_64"))]
mod syscalls_x86_64;

#[cfg(target_os = "linux")]
pub use linux::close;

#[cfg(target_os = "linux")]
mod linux {
    use code_runner_protocol::line::{Layer, Layers};

    use super::{landlock, limits, seccomp};

    /// The layers on so far: all but the filter.
    pub struct Closing {
        layers: Layers,
        test: Test,
    }

    /// What the sandbox's tests change, from `CODE_RUNNER_TEST_*` in a build with feature
    /// `probes`; nothing in any other build.
    #[derive(Default, Clone, Copy)]
    struct Test {
        /// No layer at all: the cost of the sandbox (`code-runner bench-run`).
        no_sandbox: bool,
        /// Landlock left out, as on a kernel without it.
        no_landlock: bool,
        /// The filter fails, as on a kernel without seccomp.
        fail_seccomp: bool,
        /// The filter left out, for `strace` (`make code-runner-syscalls`); the last `getppid` call
        /// marks the point where it would go on.
        trace: bool,
    }

    impl Test {
        #[cfg(feature = "probes")]
        fn from_env() -> Self {
            let set = |name: &str| std::env::var_os(name).is_some_and(|v| v == "1");
            Self {
                no_sandbox: set("CODE_RUNNER_TEST_NO_SANDBOX"),
                no_landlock: set("CODE_RUNNER_TEST_NO_LANDLOCK"),
                fail_seccomp: set("CODE_RUNNER_TEST_FAIL_SECCOMP"),
                trace: set("CODE_RUNNER_TEST_TRACE"),
            }
        }

        #[cfg(not(feature = "probes"))]
        fn from_env() -> Self {
            Self::default()
        }
    }

    /// Sets the rlimits, `no_new_privs` and Landlock on the calling thread. Call it on the main
    /// thread before any other thread exists.
    #[must_use]
    pub fn close() -> Closing {
        let parent = std::os::unix::process::parent_id();
        let test = Test::from_env();
        if test.no_sandbox {
            return Closing {
                layers: Layers::OFF,
                test,
            };
        }
        // The process's bounds: its rlimits and its death with the service.
        let rlimits = if limits::die_with_parent(parent) {
            limits::rlimits()
        } else {
            Layer::Failed
        };
        let no_new_privs = limits::no_new_privs();
        let landlock = if test.no_landlock {
            Layer::Off
        } else {
            landlock::restrict()
        };
        Closing {
            layers: Layers {
                no_new_privs,
                seccomp: Layer::Off,
                landlock,
                rlimits,
            },
            test,
        }
    }

    impl Closing {
        /// Puts the filter on every thread of the process. Call it once every thread exists: none
        /// can be created after. The layers; `Err` when a required one is not on, and the process
        /// must not take a run.
        pub fn seal(self) -> Result<Layers, Layers> {
            let Self { mut layers, test } = self;
            if test.no_sandbox {
                return Ok(layers);
            }
            let filtered = if test.trace {
                let _ = std::os::unix::process::parent_id();
                true
            } else {
                // The filter needs no_new_privs: the process has no CAP_SYS_ADMIN.
                layers.seccomp = if test.fail_seccomp || layers.no_new_privs != Layer::On {
                    Layer::Failed
                } else {
                    seccomp::filter()
                };
                layers.seccomp == Layer::On
            };
            if filtered && layers.no_new_privs == Layer::On && layers.rlimits == Layer::On {
                Ok(layers)
            } else {
                Err(layers)
            }
        }
    }
}

/// Off Linux: no layer.
#[cfg(not(target_os = "linux"))]
pub struct Closing;

#[cfg(not(target_os = "linux"))]
#[must_use]
pub fn close() -> Closing {
    Closing
}

#[cfg(not(target_os = "linux"))]
impl Closing {
    pub fn seal(
        self,
    ) -> Result<code_runner_protocol::line::Layers, code_runner_protocol::line::Layers> {
        Ok(code_runner_protocol::line::Layers::OFF)
    }
}
