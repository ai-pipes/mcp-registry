// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The runs a runner holds (design 8): each holds a worker from its start until it ends, paused
//! runs included. A paused run waits for the resume of its call, at most idleMs, on one timer that
//! a resume or the end cancels. Nothing is shared between runs or between runners.

use std::{
    collections::HashMap,
    future::Future,
    sync::{Arc, Mutex, MutexGuard},
    time::Duration,
};

use code_runner_protocol::{Resume, StartRun, check::StepKind};
use tokio::{
    sync::watch,
    task::{AbortHandle, JoinSet},
    time::Instant,
};

use crate::metrics::EndKind;

/// A step as the gateway gets it: its JSON text, and what it says.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct StepText {
    pub text: String,
    pub kind: StepKind,
}

impl StepText {
    fn failed(text: &str, kind: code_runner_protocol::FailKind) -> Self {
        Self {
            text: text.to_owned(),
            kind: StepKind::Failed(kind),
        }
    }

    /// A run ended by a cancel or a shutdown in the middle of a step.
    #[must_use]
    pub fn cancelled() -> Self {
        Self::failed(
            r#"{"type":"failed","kind":"runtime","message":"The run was cancelled."}"#,
            code_runner_protocol::FailKind::Runtime,
        )
    }

    /// A run whose process ended without its step.
    #[must_use]
    pub fn stopped() -> Self {
        Self::failed(
            r#"{"type":"failed","kind":"runtime","message":"The script's process stopped."}"#,
            code_runner_protocol::FailKind::Runtime,
        )
    }

    /// A step past its deadline, cpuMs + 2 s.
    #[must_use]
    pub fn past_deadline() -> Self {
        Self::failed(
            r#"{"type":"failed","kind":"limit","message":"The script ran past its time limit.","limit":"cpu_time"}"#,
            code_runner_protocol::FailKind::Limit,
        )
    }

    /// A run process that went past the allocator's hard ceiling.
    #[must_use]
    pub fn out_of_memory() -> Self {
        Self::failed(
            r#"{"type":"failed","kind":"limit","message":"MemoryError: memory limit exceeded","limit":"memory"}"#,
            code_runner_protocol::FailKind::Limit,
        )
    }
}

/// Ends a run at once, even in the middle of a step: its step then comes back failed.
pub type Abort = watch::Receiver<bool>;

/// No process could be had for a run: the start is a 429 and holds nothing.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct NoFreeWorker;

/// A started run, seen from the table.
pub trait Execution: Send + 'static {
    /// Answers the waiting call and returns the next step.
    fn resume(&mut self, r: Resume, abort: Abort) -> impl Future<Output = StepText> + Send + '_;
    /// Ends the run; resolves once its process has exited.
    fn cancel(self) -> impl Future<Output = ()> + Send;
}

/// Starts runs.
pub trait Starter: Send + Sync + 'static {
    type Exec: Execution;
    fn start(
        &self,
        m: StartRun,
        abort: Abort,
    ) -> impl Future<Output = Result<(Self::Exec, StepText), NoFreeWorker>> + Send + '_;
}

/// What a start comes to.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Started {
    Step(StepText),
    Busy,
    Draining,
    Exists,
}

/// What a resume comes to.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Resumed {
    Step(StepText),
    Unknown,
    Conflict,
}

/// What a claim comes to.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Claim {
    Ok,
    Unknown,
    Conflict,
}

/// Hears of the end of every started run: its id, how it ended, how long it took in ms.
pub type OnEnd = Box<dyn Fn(&str, EndKind, u64) + Send + Sync>;

struct Run<E> {
    key: u64,
    id: String,
    started_at: Instant,
    idle: Duration,
    state: Mutex<State<E>>,
    abort: watch::Sender<bool>,
    freed: watch::Sender<bool>,
}

struct State<E> {
    /// The execution, when started and not in the middle of a step.
    exec: Option<E>,
    started: bool,
    /// The seq of the call that waits for a resume.
    waiting: u32,
    /// A start or a resume is going on.
    moving: bool,
    /// The body of a resume is arriving (claim): no other resume is taken meanwhile.
    receiving: bool,
    idle: Option<AbortHandle>,
    /// Set when the run is stopped while it moves: it ends as this once it stops.
    stop_as: Option<EndKind>,
    released: bool,
}

struct Table<E> {
    /// The runs a gateway may still reach, by id.
    runs: HashMap<String, Arc<Run<E>>>,
    /// The runs that hold a worker, including those no longer reachable that still stop.
    holding: HashMap<u64, Arc<Run<E>>>,
    draining: bool,
    next: u64,
}

pub struct Runs<S: Starter> {
    starter: S,
    workers: usize,
    on_end: OnEnd,
    table: Mutex<Table<S::Exec>>,
}

fn lock<T>(m: &Mutex<T>) -> MutexGuard<'_, T> {
    m.lock().unwrap_or_else(std::sync::PoisonError::into_inner)
}

impl<S: Starter> Runs<S> {
    pub fn new(starter: S, workers: usize, on_end: OnEnd) -> Arc<Self> {
        Arc::new(Self {
            starter,
            workers,
            on_end,
            table: Mutex::new(Table {
                runs: HashMap::new(),
                holding: HashMap::new(),
                draining: false,
                next: 0,
            }),
        })
    }

    pub fn starter(&self) -> &S {
        &self.starter
    }

    /// Runs started and not ended, paused ones included.
    pub fn busy(&self) -> usize {
        lock(&self.table).holding.len()
    }

    pub fn workers(&self) -> usize {
        self.workers
    }

    pub fn draining(&self) -> bool {
        lock(&self.table).draining
    }

    pub async fn start(self: &Arc<Self>, m: StartRun) -> Started {
        let run = {
            let mut t = lock(&self.table);
            if t.draining {
                return Started::Draining;
            }
            if t.runs.contains_key(&m.run_id) {
                return Started::Exists;
            }
            if t.holding.len() >= self.workers {
                return Started::Busy;
            }
            t.next += 1;
            let run = Arc::new(Run {
                key: t.next,
                id: m.run_id.clone(),
                started_at: Instant::now(),
                idle: Duration::from_millis(u64::from(m.limits.idle_ms)),
                state: Mutex::new(State {
                    exec: None,
                    started: false,
                    waiting: 0,
                    moving: true,
                    receiving: false,
                    idle: None,
                    stop_as: None,
                    released: false,
                }),
                abort: watch::channel(false).0,
                freed: watch::channel(false).0,
            });
            t.runs.insert(run.id.clone(), Arc::clone(&run));
            t.holding.insert(run.key, Arc::clone(&run));
            run
        };
        let started = self.starter.start(m, run.abort.subscribe()).await;
        let (exec, first) = match started {
            Ok(started) => started,
            Err(NoFreeWorker) => {
                // Not started: the run never was, and no end is reported.
                self.forget(&run);
                lock(&self.table).holding.remove(&run.key);
                lock(&run.state).released = true;
                run.freed.send_replace(true);
                return Started::Busy;
            }
        };
        let stop_as = {
            let mut st = lock(&run.state);
            st.exec = Some(exec);
            st.started = true;
            self.settle(&run, &mut st, &first);
            st.stop_as
        };
        if let Some(kind) = stop_as {
            self.close(&run, kind).await;
            return Started::Step(StepText::cancelled());
        }
        Started::Step(self.after(&run, first).await)
    }

    /// Claims a paused run for a resume whose body is still to be read, so that a body is read only
    /// for a run that can take it and at most one per run at once. `Ok` is followed by
    /// `resume(.., true)` or by `release`.
    pub fn claim(&self, id: &str) -> Claim {
        let Some(run) = lock(&self.table).runs.get(id).cloned() else {
            return Claim::Unknown;
        };
        let mut st = lock(&run.state);
        if st.moving || st.receiving || !st.started {
            return Claim::Conflict;
        }
        st.receiving = true;
        Claim::Ok
    }

    /// Gives up a claim whose resume will not come (its body was refused or never arrived).
    pub fn release(&self, id: &str) {
        if let Some(run) = lock(&self.table).runs.get(id).cloned() {
            lock(&run.state).receiving = false;
        }
    }

    pub async fn resume(self: &Arc<Self>, id: &str, r: Resume, claimed: bool) -> Resumed {
        let Some(run) = lock(&self.table).runs.get(id).cloned() else {
            return Resumed::Unknown;
        };
        let mut exec = {
            let mut st = lock(&run.state);
            if claimed {
                st.receiving = false;
            }
            if st.moving || st.receiving || !st.started || r.seq != st.waiting {
                return Resumed::Conflict;
            }
            let Some(exec) = st.exec.take() else {
                return Resumed::Conflict;
            };
            st.moving = true;
            if let Some(idle) = st.idle.take() {
                idle.abort();
            }
            exec
        };
        let step = exec.resume(r, run.abort.subscribe()).await;
        let stop_as = {
            let mut st = lock(&run.state);
            st.exec = Some(exec);
            self.settle(&run, &mut st, &step);
            st.stop_as
        };
        if let Some(kind) = stop_as {
            // Cancelled or expired meanwhile: it ends now that its step is made.
            self.close(&run, kind).await;
            return Resumed::Unknown;
        }
        Resumed::Step(self.after(&run, step).await)
    }

    /// Ends a run; an unknown or ended run is fine. A run that moves stops once its step is made,
    /// so its process is never taken from under it.
    pub async fn cancel(self: &Arc<Self>, id: &str) {
        let run = lock(&self.table).runs.get(id).cloned();
        if let Some(run) = run {
            self.stop(&run, EndKind::Cancelled).await;
        }
    }

    /// Refuses new runs, waits up to `max` for the runs held to end, then ends the rest at once,
    /// those in the middle of a step included.
    pub async fn drain(self: &Arc<Self>, max: Duration) {
        lock(&self.table).draining = true;
        tokio::select! {
            () = self.all_freed() => {}
            () = tokio::time::sleep(max) => {}
        }
        let (reachable, holding): (Vec<_>, Vec<_>) = {
            let t = lock(&self.table);
            (
                t.runs.values().cloned().collect(),
                t.holding.values().cloned().collect(),
            )
        };
        let mut stops = JoinSet::new();
        for run in reachable {
            let me = Arc::clone(self);
            stops.spawn(async move { me.stop(&run, EndKind::Cancelled).await });
        }
        for run in holding {
            lock(&run.state).stop_as.get_or_insert(EndKind::Cancelled);
            run.abort.send_replace(true);
        }
        while stops.join_next().await.is_some() {}
        self.all_freed().await;
    }

    async fn all_freed(&self) {
        loop {
            let holding: Vec<_> = lock(&self.table).holding.values().cloned().collect();
            if holding.is_empty() {
                return;
            }
            for run in holding {
                let mut freed = run.freed.subscribe();
                let _ = freed.wait_for(|f| *f).await;
            }
        }
    }

    /// Ends the move of a run that made `step`, in the caller's critical section: a call that is
    /// to wait for its resume (the run is not stopping) gets its seq and idle timer in the same
    /// section that clears `moving`, so no resume can be taken in between against the old seq
    /// (security review L3).
    fn settle(self: &Arc<Self>, run: &Arc<Run<S::Exec>>, st: &mut State<S::Exec>, step: &StepText) {
        st.moving = false;
        if st.stop_as.is_some() {
            return;
        }
        if let code_runner_protocol::check::StepKind::Call { seq } = step.kind {
            let me = Arc::clone(self);
            let expiring = Arc::clone(run);
            let idle = run.idle;
            let timer = tokio::spawn(async move {
                tokio::time::sleep(idle).await;
                // In a task of its own: stopping aborts this timer.
                tokio::spawn(async move { me.stop(&expiring, EndKind::Expired).await });
            });
            st.waiting = seq;
            st.idle = Some(timer.abort_handle());
        }
    }

    /// Takes the step a run made: a call waits for its resume (`settle` armed it), anything else
    /// ends the run.
    async fn after(self: &Arc<Self>, run: &Arc<Run<S::Exec>>, step: StepText) -> StepText {
        let Some(kind) = EndKind::of(step.kind) else {
            return step;
        };
        self.forget(run);
        self.close(run, kind).await;
        step
    }

    /// Takes the run out of reach of the gateway.
    fn forget(&self, run: &Arc<Run<S::Exec>>) {
        let mut t = lock(&self.table);
        if t.runs.get(&run.id).is_some_and(|r| Arc::ptr_eq(r, run)) {
            t.runs.remove(&run.id);
        }
    }

    async fn stop(self: &Arc<Self>, run: &Arc<Run<S::Exec>>, kind: EndKind) {
        self.forget(run);
        let moving = {
            let mut st = lock(&run.state);
            if let Some(idle) = st.idle.take() {
                idle.abort();
            }
            if st.moving {
                st.stop_as.get_or_insert(kind);
            }
            st.moving
        };
        if !moving {
            self.close(run, kind).await;
        }
        let _ = run.freed.subscribe().wait_for(|f| *f).await;
    }

    /// Ends the run's process and reports its end, once.
    async fn close(&self, run: &Arc<Run<S::Exec>>, kind: EndKind) {
        let exec = {
            let mut st = lock(&run.state);
            if st.released {
                return;
            }
            st.released = true;
            if let Some(idle) = st.idle.take() {
                idle.abort();
            }
            st.exec.take()
        };
        if let Some(exec) = exec {
            exec.cancel().await;
        }
        lock(&self.table).holding.remove(&run.key);
        let ms = u64::try_from(run.started_at.elapsed().as_millis()).unwrap_or(u64::MAX);
        (self.on_end)(&run.id, kind, ms);
        run.freed.send_replace(true);
    }
}

#[cfg(test)]
#[path = "runs_tests.rs"]
mod tests;
