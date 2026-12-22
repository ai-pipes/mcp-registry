// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! One-line JSON logs on stdout: `{"time": "<ISO-8601 ms Z>", "event": ..., ...}`.
//!
//! Entries hold run ids, durations, kinds, statuses and the class names of errors, never code,
//! arguments, values or a licence key.

use std::{
    io::Write,
    sync::{Arc, Mutex},
    time::{SystemTime, UNIX_EPOCH},
};

/// A value of a log entry.
#[derive(Debug, Clone, Copy)]
pub enum Val<'a> {
    Str(&'a str),
    Num(u64),
    /// An object of string values, in order.
    Obj(&'a [(&'a str, &'a str)]),
}

type Sink = dyn Fn(&str) + Send + Sync;

/// Where log lines go: stdout, or a test's list.
#[derive(Clone)]
pub struct Log {
    sink: Arc<Sink>,
}

impl Log {
    /// Lines to stdout.
    #[must_use]
    pub fn stdout() -> Self {
        Self {
            sink: Arc::new(|line| {
                let mut out = std::io::stdout().lock();
                let _ = out.write_all(line.as_bytes());
                let _ = out.write_all(b"\n");
                let _ = out.flush();
            }),
        }
    }

    /// Lines into a list, for tests.
    #[must_use]
    pub fn capture() -> (Self, Arc<Mutex<Vec<String>>>) {
        let lines = Arc::new(Mutex::new(Vec::new()));
        let kept = Arc::clone(&lines);
        let log = Self {
            sink: Arc::new(move |line| {
                kept.lock()
                    .unwrap_or_else(std::sync::PoisonError::into_inner)
                    .push(line.to_owned());
            }),
        };
        (log, lines)
    }

    /// Writes one entry: its time, its event, then its fields in order.
    pub fn event(&self, event: &str, fields: &[(&str, Val<'_>)]) {
        let mut line = format!(r#"{{"time":"{}","event":{}"#, now_iso(), quote(event));
        for (name, value) in fields {
            line.push(',');
            line.push_str(&quote(name));
            line.push(':');
            match value {
                Val::Str(s) => line.push_str(&quote(s)),
                Val::Num(n) => line.push_str(&n.to_string()),
                Val::Obj(members) => {
                    line.push('{');
                    for (n, (k, v)) in members.iter().enumerate() {
                        if n > 0 {
                            line.push(',');
                        }
                        line.push_str(&quote(k));
                        line.push(':');
                        line.push_str(&quote(v));
                    }
                    line.push('}');
                }
            }
        }
        line.push('}');
        (self.sink)(&line);
    }
}

fn quote(s: &str) -> String {
    serde_json::to_string(s).unwrap_or_else(|_| "\"\"".to_owned())
}

/// The time as JavaScript's `toISOString` writes it, e.g. `2026-12-22T15:04:05.123Z`.
fn now_iso() -> String {
    let since = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    iso(since.as_millis())
}

fn iso(ms: u128) -> String {
    let secs = ms / 1000;
    let days = i64::try_from(secs / 86_400).unwrap_or(0);
    let rest = secs % 86_400;
    let (y, m, d) = civil(days);
    format!(
        "{y:04}-{m:02}-{d:02}T{:02}:{:02}:{:02}.{:03}Z",
        rest / 3600,
        rest / 60 % 60,
        rest % 60,
        ms % 1000
    )
}

/// The proleptic Gregorian date of a day count from 1970-01-01 (Howard Hinnant's algorithm).
fn civil(days: i64) -> (i64, i64, i64) {
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z.rem_euclid(146_097);
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let y = yoe + era * 400 + i64::from(m <= 2);
    (y, m, d)
}

#[cfg(test)]
mod tests {
    use super::{Log, Val, iso};

    #[test]
    fn times_are_written_as_javascript_writes_them() {
        assert_eq!(iso(0), "1970-01-01T00:00:00.000Z");
        assert_eq!(iso(951_782_400_123), "2000-02-29T00:00:00.123Z");
        assert_eq!(iso(1_798_007_045_007), "2026-12-23T06:24:05.007Z");
    }

    #[test]
    fn an_entry_is_one_json_line_with_its_time_first() {
        let (log, lines) = Log::capture();
        log.event(
            "run ended",
            &[
                ("runId", Val::Str("a\"b")),
                ("kind", Val::Str("done")),
                ("ms", Val::Num(12)),
                (
                    "layers",
                    Val::Obj(&[("seccomp", "on"), ("landlock", "off")]),
                ),
            ],
        );
        let lines = lines.lock().expect("lines");
        let line = &lines[0];
        assert!(line.starts_with(r#"{"time":""#), "{line}");
        let rest = &line[line.find(r#"Z","#).expect("a time") + 3..];
        assert_eq!(
            rest,
            r#""event":"run ended","runId":"a\"b","kind":"done","ms":12,"layers":{"seccomp":"on","landlock":"off"}}"#
        );
    }
}
