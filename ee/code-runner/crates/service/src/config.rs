// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The runner's configuration, from the environment only. A bad value ends the process with
//! `code-runner: <message>` on stderr and status 1; the first bad value, in the order PORT, the
//! token, CODE_RUNNER_WORKERS, CODE_RUNNER_REQUIRE_LANDLOCK, is the one reported.

/// The runner's configuration.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Config {
    pub port: u16,
    pub token: String,
    pub workers: usize,
    /// Landlock is a required sandbox layer of the run processes (`CODE_RUNNER_REQUIRE_LANDLOCK=1`).
    pub require_landlock: bool,
}

/// The most runs a runner takes at once.
pub const MAX_WORKERS: usize = 4096;

/// What the environment says: a variable's value, a file's bytes.
pub trait Env {
    fn var(&self, name: &str) -> Option<String>;
    fn read(&self, path: &str) -> Option<Vec<u8>>;
}

/// The process's own environment and file system.
pub struct Process;

impl Env for Process {
    fn var(&self, name: &str) -> Option<String> {
        std::env::var_os(name).map(|v| v.to_string_lossy().into_owned())
    }

    fn read(&self, path: &str) -> Option<Vec<u8>> {
        std::fs::read(path).ok()
    }
}

/// Workers by default: 16 runs per CPU the process may use (its cgroup quota counted), at most 1024.
#[must_use]
pub fn default_workers() -> usize {
    let cpus = std::thread::available_parallelism().map_or(1, std::num::NonZero::get);
    cpus.saturating_mul(16).min(1024)
}

/// Reads the configuration; the message of the first bad value.
pub fn read(env: &impl Env) -> Result<Config, String> {
    let port = integer("PORT", env.var("PORT"), 1, 65535, 8080)?;
    let token = token(env)?;
    let workers = integer(
        "CODE_RUNNER_WORKERS",
        env.var("CODE_RUNNER_WORKERS"),
        1,
        MAX_WORKERS,
        default_workers(),
    )?;
    let require_landlock = match env.var("CODE_RUNNER_REQUIRE_LANDLOCK").as_deref() {
        None | Some("" | "0") => false,
        Some("1") => true,
        Some(_) => return Err("CODE_RUNNER_REQUIRE_LANDLOCK must be 0 or 1".to_owned()),
    };
    Ok(Config {
        port: u16::try_from(port).unwrap_or(8080),
        token,
        workers,
        require_landlock,
    })
}

/// The port alone, for `code-runner health`.
pub fn port(env: &impl Env) -> Result<u16, String> {
    let port = integer("PORT", env.var("PORT"), 1, 65535, 8080)?;
    Ok(u16::try_from(port).unwrap_or(8080))
}

/// Unset or empty is the default; otherwise decimal digits only (leading zeros are fine).
fn integer(
    name: &str,
    value: Option<String>,
    min: usize,
    max: usize,
    default: usize,
) -> Result<usize, String> {
    let value = match value {
        None => return Ok(default),
        Some(v) if v.is_empty() => return Ok(default),
        Some(v) => v,
    };
    let refused = || format!("{name} must be an integer from {min} to {max}");
    if !value.bytes().all(|b| b.is_ascii_digit()) {
        return Err(refused());
    }
    let digits = value.trim_start_matches('0');
    if digits.len() > 18 {
        return Err(refused());
    }
    let n: usize = if digits.is_empty() {
        0
    } else {
        digits.parse().map_err(|_| refused())?
    };
    if (min..=max).contains(&n) {
        Ok(n)
    } else {
        Err(refused())
    }
}

fn token(env: &impl Env) -> Result<String, String> {
    let set = |v: &Option<String>| v.as_deref().is_some_and(|s| !s.is_empty());
    let inline = env.var("CODE_RUNNER_TOKEN");
    let file = env.var("CODE_RUNNER_TOKEN_FILE");
    if set(&inline) == set(&file) {
        return Err("set exactly one of CODE_RUNNER_TOKEN and CODE_RUNNER_TOKEN_FILE".to_owned());
    }
    let token = match (inline, file) {
        (_, Some(path)) if !path.is_empty() => {
            let bytes = env
                .read(&path)
                .ok_or_else(|| "CODE_RUNNER_TOKEN_FILE cannot be read".to_owned())?;
            js_trim(&String::from_utf8_lossy(&bytes)).to_owned()
        }
        (Some(inline), _) => inline,
        _ => String::new(),
    };
    if token.len() < 32 {
        return Err("the code runner token must be at least 32 bytes".to_owned());
    }
    Ok(token)
}

/// JavaScript's `trim`: white space and line terminators, the BOM included, U+0085 not.
fn js_trim(s: &str) -> &str {
    s.trim_matches(|c: char| (c.is_whitespace() && c != '\u{85}') || c == '\u{feff}')
}

#[cfg(test)]
mod tests {
    use std::collections::HashMap;

    use super::{Config, Env, default_workers, read};

    struct Fake {
        vars: HashMap<&'static str, &'static str>,
        files: HashMap<&'static str, &'static [u8]>,
    }

    impl Env for Fake {
        fn var(&self, name: &str) -> Option<String> {
            self.vars.get(name).map(|v| (*v).to_owned())
        }

        fn read(&self, path: &str) -> Option<Vec<u8>> {
            self.files.get(path).map(|b| b.to_vec())
        }
    }

    const TOKEN: &str = "a-test-token-of-at-least-32-bytes!!";

    fn env(vars: &[(&'static str, &'static str)]) -> Fake {
        Fake {
            vars: vars.iter().copied().collect(),
            files: HashMap::from([
                (
                    "/run/token",
                    b"\n\t a-test-token-of-at-least-32-bytes!! \r\n\xef\xbb\xbf".as_slice(),
                ),
                ("/run/short", b"short\n".as_slice()),
            ]),
        }
    }

    #[test]
    fn defaults() {
        assert_eq!(
            read(&env(&[("CODE_RUNNER_TOKEN", TOKEN)])),
            Ok(Config {
                port: 8080,
                token: TOKEN.to_owned(),
                workers: default_workers(),
                require_landlock: false,
            })
        );
        let cpus = std::thread::available_parallelism().map_or(1, std::num::NonZero::get);
        assert_eq!(default_workers(), (16 * cpus).min(1024));
        let empty = env(&[
            ("CODE_RUNNER_TOKEN", TOKEN),
            ("PORT", ""),
            ("CODE_RUNNER_WORKERS", ""),
        ]);
        assert_eq!(
            read(&empty).map(|c| (c.port, c.workers)),
            Ok((8080, default_workers()))
        );
    }

    #[test]
    fn integers_are_decimal_digits_in_their_range() {
        let port = |v: &'static str| {
            read(&env(&[("CODE_RUNNER_TOKEN", TOKEN), ("PORT", v)])).map(|c| c.port)
        };
        assert_eq!(port("08080"), Ok(8080));
        assert_eq!(port("65535"), Ok(65535));
        for bad in [
            "0",
            "65536",
            "+1",
            "1e3",
            " 80",
            "-1",
            "1.0",
            "x",
            "99999999999999999999999",
        ] {
            assert_eq!(
                port(bad),
                Err("PORT must be an integer from 1 to 65535".to_owned()),
                "{bad}"
            );
        }
        let workers = |v: &'static str| {
            read(&env(&[
                ("CODE_RUNNER_TOKEN", TOKEN),
                ("CODE_RUNNER_WORKERS", v),
            ]))
            .map(|c| c.workers)
        };
        assert_eq!(workers("1"), Ok(1));
        assert_eq!(workers("4096"), Ok(4096));
        for bad in ["0", "4097", "2.5"] {
            assert_eq!(
                workers(bad),
                Err("CODE_RUNNER_WORKERS must be an integer from 1 to 4096".to_owned()),
                "{bad}"
            );
        }
    }

    #[test]
    fn the_token_comes_from_exactly_one_place() {
        let both = "set exactly one of CODE_RUNNER_TOKEN and CODE_RUNNER_TOKEN_FILE";
        assert_eq!(read(&env(&[])), Err(both.to_owned()));
        assert_eq!(
            read(&env(&[("CODE_RUNNER_TOKEN", "")])),
            Err(both.to_owned())
        );
        assert_eq!(
            read(&env(&[
                ("CODE_RUNNER_TOKEN", TOKEN),
                ("CODE_RUNNER_TOKEN_FILE", "/run/token")
            ])),
            Err(both.to_owned())
        );
        // An empty variable counts as unset.
        assert_eq!(
            read(&env(&[
                ("CODE_RUNNER_TOKEN", ""),
                ("CODE_RUNNER_TOKEN_FILE", "/run/token")
            ]))
            .map(|c| c.token),
            Ok(TOKEN.to_owned())
        );
        assert_eq!(
            read(&env(&[("CODE_RUNNER_TOKEN_FILE", "/run/none")])),
            Err("CODE_RUNNER_TOKEN_FILE cannot be read".to_owned())
        );
        let short = "the code runner token must be at least 32 bytes";
        assert_eq!(
            read(&env(&[("CODE_RUNNER_TOKEN_FILE", "/run/short")])),
            Err(short.to_owned())
        );
        assert_eq!(
            read(&env(&[("CODE_RUNNER_TOKEN", "x")])),
            Err(short.to_owned())
        );
        // An inline token is not trimmed; 32 bytes of UTF-8 are enough.
        assert_eq!(
            read(&env(&[("CODE_RUNNER_TOKEN", " ééééééééééééééé ")])).map(|c| c.token),
            Ok(" ééééééééééééééé ".to_owned())
        );
    }

    #[test]
    fn landlock_is_required_only_with_1() {
        let require = |v: &'static str| {
            read(&env(&[
                ("CODE_RUNNER_TOKEN", TOKEN),
                ("CODE_RUNNER_REQUIRE_LANDLOCK", v),
            ]))
            .map(|c| c.require_landlock)
        };
        assert_eq!(
            read(&env(&[("CODE_RUNNER_TOKEN", TOKEN)])).map(|c| c.require_landlock),
            Ok(false)
        );
        assert_eq!(require(""), Ok(false));
        assert_eq!(require("0"), Ok(false));
        assert_eq!(require("1"), Ok(true));
        for bad in ["true", "yes", "01", " 1", "2"] {
            assert_eq!(
                require(bad),
                Err("CODE_RUNNER_REQUIRE_LANDLOCK must be 0 or 1".to_owned()),
                "{bad}"
            );
        }
    }

    #[test]
    fn the_first_bad_value_is_reported() {
        assert_eq!(
            read(&env(&[("PORT", "0"), ("CODE_RUNNER_WORKERS", "0")])),
            Err("PORT must be an integer from 1 to 65535".to_owned())
        );
        assert_eq!(
            read(&env(&[("CODE_RUNNER_WORKERS", "0")])),
            Err("set exactly one of CODE_RUNNER_TOKEN and CODE_RUNNER_TOKEN_FILE".to_owned())
        );
    }
}
