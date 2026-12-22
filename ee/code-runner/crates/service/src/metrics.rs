// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! What the runner tells an autoscaler and an operator: Prometheus text (format 0.0.4) for the
//! workers and the runs, as the TypeScript runner wrote it, then the sandbox layers of the run
//! processes and the signals that ended them.

use std::sync::{
    Mutex,
    atomic::{AtomicU64, Ordering},
};

use code_runner_protocol::{
    FailKind,
    check::StepKind,
    json_number,
    line::{Layer, Layers},
};

/// How a run ended: as its last step, cancelled by the gateway or a shutdown, or left idle.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum EndKind {
    Done,
    Syntax,
    Type,
    Runtime,
    Tool,
    Limit,
    Cancelled,
    Expired,
}

impl EndKind {
    const ALL: [Self; 8] = [
        Self::Done,
        Self::Syntax,
        Self::Type,
        Self::Runtime,
        Self::Tool,
        Self::Limit,
        Self::Cancelled,
        Self::Expired,
    ];

    #[must_use]
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Done => "done",
            Self::Syntax => "syntax",
            Self::Type => "type",
            Self::Runtime => "runtime",
            Self::Tool => "tool",
            Self::Limit => "limit",
            Self::Cancelled => "cancelled",
            Self::Expired => "expired",
        }
    }

    /// The end of a run whose last step is `step`; `None` for a call.
    #[must_use]
    pub fn of(step: StepKind) -> Option<Self> {
        Some(match step {
            StepKind::Call { .. } => return None,
            StepKind::Done => Self::Done,
            StepKind::Failed(FailKind::Syntax) => Self::Syntax,
            StepKind::Failed(FailKind::Type) => Self::Type,
            StepKind::Failed(FailKind::Runtime) => Self::Runtime,
            StepKind::Failed(FailKind::Tool) => Self::Tool,
            StepKind::Failed(FailKind::Limit) => Self::Limit,
        })
    }
}

/// Why a start was refused: a licence the runner does not take, or no worker for it (429).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Refused {
    Licence,
    Busy,
}

/// A signal that ended a run process the runner did not end itself.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Signal {
    Kill,
    Sys,
    Segv,
    Abrt,
    Other,
}

impl Signal {
    const ALL: [Self; 5] = [Self::Kill, Self::Sys, Self::Segv, Self::Abrt, Self::Other];

    #[must_use]
    pub fn of(number: i32) -> Self {
        match number {
            libc::SIGKILL => Self::Kill,
            libc::SIGSYS => Self::Sys,
            libc::SIGSEGV => Self::Segv,
            libc::SIGABRT => Self::Abrt,
            _ => Self::Other,
        }
    }

    fn as_str(self) -> &'static str {
        match self {
            Self::Kill => "SIGKILL",
            Self::Sys => "SIGSYS",
            Self::Segv => "SIGSEGV",
            Self::Abrt => "SIGABRT",
            Self::Other => "other",
        }
    }
}

const BUCKETS: [f64; 10] = [0.01, 0.05, 0.1, 0.5, 1.0, 5.0, 10.0, 30.0, 60.0, 130.0];

#[derive(Default, Clone, Copy)]
struct Histogram {
    counts: [u64; BUCKETS.len()],
    sum: f64,
    count: u64,
}

#[derive(Default)]
pub struct Metrics {
    started: AtomicU64,
    refused_licence: AtomicU64,
    refused_busy: AtomicU64,
    durations: Mutex<[Histogram; EndKind::ALL.len()]>,
    layers: Mutex<Option<Layers>>,
    signals: [AtomicU64; Signal::ALL.len()],
}

impl Metrics {
    pub fn started(&self) {
        self.started.fetch_add(1, Ordering::Relaxed);
    }

    pub fn refused(&self, why: Refused) {
        match why {
            Refused::Licence => &self.refused_licence,
            Refused::Busy => &self.refused_busy,
        }
        .fetch_add(1, Ordering::Relaxed);
    }

    pub fn ended(&self, kind: EndKind, seconds: f64) {
        let mut all = self
            .durations
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        let Some(at) = EndKind::ALL.iter().position(|k| *k == kind) else {
            return;
        };
        let h = &mut all[at];
        for (i, le) in BUCKETS.iter().enumerate() {
            if seconds <= *le {
                h.counts[i] += 1;
            }
        }
        h.sum += seconds;
        h.count += 1;
    }

    /// Keeps the layers of the latest ready run process.
    pub fn layers(&self, layers: Layers) {
        *self
            .layers
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner) = Some(layers);
    }

    pub fn signal(&self, signal: Signal) {
        if let Some(at) = Signal::ALL.iter().position(|s| *s == signal) {
            self.signals[at].fetch_add(1, Ordering::Relaxed);
        }
    }

    /// The Prometheus text, with the workers in use and in all.
    #[must_use]
    pub fn render(&self, busy: usize, workers: usize) -> String {
        let mut out = vec![
            "# HELP code_runner_workers_busy Workers held by a run, paused runs included.".to_owned(),
            "# TYPE code_runner_workers_busy gauge".to_owned(),
            format!("code_runner_workers_busy {busy}"),
            "# HELP code_runner_workers_total Runs this runner takes at once.".to_owned(),
            "# TYPE code_runner_workers_total gauge".to_owned(),
            format!("code_runner_workers_total {workers}"),
            "# HELP code_runner_runs_started_total Runs started.".to_owned(),
            "# TYPE code_runner_runs_started_total counter".to_owned(),
            format!(
                "code_runner_runs_started_total {}",
                self.started.load(Ordering::Relaxed)
            ),
            "# HELP code_runner_runs_refused_total Starts refused, by reason.".to_owned(),
            "# TYPE code_runner_runs_refused_total counter".to_owned(),
            format!(
                r#"code_runner_runs_refused_total{{reason="licence"}} {}"#,
                self.refused_licence.load(Ordering::Relaxed)
            ),
            format!(
                r#"code_runner_runs_refused_total{{reason="busy"}} {}"#,
                self.refused_busy.load(Ordering::Relaxed)
            ),
            "# HELP code_runner_run_duration_seconds Run time from start to end, by how the run ended."
                .to_owned(),
            "# TYPE code_runner_run_duration_seconds histogram".to_owned(),
        ];
        let durations = *self
            .durations
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        for (kind, h) in EndKind::ALL.iter().zip(durations) {
            let kind = kind.as_str();
            for (le, count) in BUCKETS.iter().zip(h.counts) {
                out.push(format!(
                    r#"code_runner_run_duration_seconds_bucket{{kind="{kind}",le="{}"}} {count}"#,
                    json_number(*le)
                ));
            }
            out.push(format!(
                r#"code_runner_run_duration_seconds_bucket{{kind="{kind}",le="+Inf"}} {}"#,
                h.count
            ));
            out.push(format!(
                r#"code_runner_run_duration_seconds_sum{{kind="{kind}"}} {}"#,
                json_number(h.sum)
            ));
            out.push(format!(
                r#"code_runner_run_duration_seconds_count{{kind="{kind}"}} {}"#,
                h.count
            ));
        }
        out.push(
            "# HELP code_runner_sandbox_layer Sandbox layers of the latest ready run process, 1 when on."
                .to_owned(),
        );
        out.push("# TYPE code_runner_sandbox_layer gauge".to_owned());
        let layers = *self
            .layers
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        for (name, layer) in layers.unwrap_or(Layers::OFF).named() {
            let on = u8::from(matches!(layer, Layer::On | Layer::Partial));
            out.push(format!(
                r#"code_runner_sandbox_layer{{layer="{name}"}} {on}"#
            ));
        }
        out.push(
            "# HELP code_runner_run_process_signals_total Run processes ended by a signal the runner did not send, by signal."
                .to_owned(),
        );
        out.push("# TYPE code_runner_run_process_signals_total counter".to_owned());
        for (signal, n) in Signal::ALL.iter().zip(&self.signals) {
            out.push(format!(
                r#"code_runner_run_process_signals_total{{signal="{}"}} {}"#,
                signal.as_str(),
                n.load(Ordering::Relaxed)
            ));
        }
        let mut text = out.join("\n");
        text.push('\n');
        text
    }
}

#[cfg(test)]
mod tests {
    use code_runner_protocol::line::{Layer, Layers};

    use super::{EndKind, Metrics, Refused, Signal};

    // The text of the TypeScript runner, line for line, then the two series it did not have.
    #[test]
    fn the_text_is_the_typescript_runners() {
        let m = Metrics::default();
        m.started();
        m.refused(Refused::Busy);
        m.ended(EndKind::Done, 0.05);
        m.ended(EndKind::Done, 0.123);
        m.ended(EndKind::Expired, 200.0);
        m.layers(Layers {
            seccomp: Layer::On,
            landlock: Layer::Partial,
            ..Layers::OFF
        });
        m.signal(Signal::of(libc::SIGSYS));
        m.signal(Signal::of(libc::SIGTERM));
        let text = m.render(2, 8);
        let mut want = String::from(
            "# HELP code_runner_workers_busy Workers held by a run, paused runs included.
# TYPE code_runner_workers_busy gauge
code_runner_workers_busy 2
# HELP code_runner_workers_total Runs this runner takes at once.
# TYPE code_runner_workers_total gauge
code_runner_workers_total 8
# HELP code_runner_runs_started_total Runs started.
# TYPE code_runner_runs_started_total counter
code_runner_runs_started_total 1
# HELP code_runner_runs_refused_total Starts refused, by reason.
# TYPE code_runner_runs_refused_total counter
code_runner_runs_refused_total{reason=\"licence\"} 0
code_runner_runs_refused_total{reason=\"busy\"} 1
# HELP code_runner_run_duration_seconds Run time from start to end, by how the run ended.
# TYPE code_runner_run_duration_seconds histogram
",
        );
        let les = [
            "0.01", "0.05", "0.1", "0.5", "1", "5", "10", "30", "60", "130",
        ];
        for kind in [
            "done",
            "syntax",
            "type",
            "runtime",
            "tool",
            "limit",
            "cancelled",
            "expired",
        ] {
            let (counts, sum, count): (Vec<u64>, &str, u64) = match kind {
                "done" => (vec![0, 1, 1, 2, 2, 2, 2, 2, 2, 2], "0.173", 2),
                "expired" => (vec![0; 10], "200", 1),
                _ => (vec![0; 10], "0", 0),
            };
            for (le, n) in les.iter().zip(counts) {
                want.push_str(&format!(
                    "code_runner_run_duration_seconds_bucket{{kind=\"{kind}\",le=\"{le}\"}} {n}\n"
                ));
            }
            want.push_str(&format!(
                "code_runner_run_duration_seconds_bucket{{kind=\"{kind}\",le=\"+Inf\"}} {count}\n\
                 code_runner_run_duration_seconds_sum{{kind=\"{kind}\"}} {sum}\n\
                 code_runner_run_duration_seconds_count{{kind=\"{kind}\"}} {count}\n"
            ));
        }
        want.push_str(
            "# HELP code_runner_sandbox_layer Sandbox layers of the latest ready run process, 1 when on.
# TYPE code_runner_sandbox_layer gauge
code_runner_sandbox_layer{layer=\"no_new_privs\"} 0
code_runner_sandbox_layer{layer=\"seccomp\"} 1
code_runner_sandbox_layer{layer=\"landlock\"} 1
code_runner_sandbox_layer{layer=\"rlimits\"} 0
# HELP code_runner_run_process_signals_total Run processes ended by a signal the runner did not send, by signal.
# TYPE code_runner_run_process_signals_total counter
code_runner_run_process_signals_total{signal=\"SIGKILL\"} 0
code_runner_run_process_signals_total{signal=\"SIGSYS\"} 1
code_runner_run_process_signals_total{signal=\"SIGSEGV\"} 0
code_runner_run_process_signals_total{signal=\"SIGABRT\"} 0
code_runner_run_process_signals_total{signal=\"other\"} 1
",
        );
        assert_eq!(text, want);
    }
}
