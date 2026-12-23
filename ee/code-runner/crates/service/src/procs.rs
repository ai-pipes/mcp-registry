// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Runs in processes of their own (`code-runner-run`). Each process leads its own process group,
//! starts with an empty environment and is the first the kernel's OOM killer takes. `SPARES`
//! processes are kept ready ahead of the runs. Every step has a deadline of cpuMs + 2 s, past which
//! the group is killed and the step fails as cpu_time. A run holds its slot until its process has
//! exited, and every process is waited for, so none is left a zombie.
//!
//! A process is given runs only with its required sandbox layers on (design 13): one that cannot
//! turn them on says `{"error":"sandbox"}` and exits 70, and the runner checks the layers a ready
//! process reports too (on Linux; elsewhere every layer is off, which is allowed unless
//! CODE_RUNNER_REQUIRE_LANDLOCK asks for Landlock). Either way the
//! process counts as never started: `run process failed`, class `Sandbox`.

use std::{
    collections::{HashSet, VecDeque},
    os::unix::process::ExitStatusExt,
    path::PathBuf,
    process::{ExitStatus, Stdio},
    sync::{
        Arc, Mutex, MutexGuard,
        atomic::{AtomicBool, Ordering},
    },
    time::Duration,
};

use code_runner_protocol::{
    Resume, StartRun,
    line::{FromRun, Layer, Layers, ToRun},
};
use tokio::{
    io::{AsyncBufReadExt, AsyncWriteExt, BufReader},
    process::{Child, ChildStdin, ChildStdout, Command},
    task::JoinHandle,
    time::{Instant, timeout},
};

use crate::{
    log::{Log, Val},
    metrics::{Metrics, Signal},
    runs::{Abort, Execution, NoFreeWorker, Starter, StepText},
};

/// Processes kept ready ahead of the runs.
pub const SPARES: usize = 2;
/// How long a process may take to get ready.
pub const READY: Duration = Duration::from_secs(10);
/// A step may take this much longer than the script's CPU time: type checking, hand-over.
const GRACE: Duration = Duration::from_secs(2);
/// How long a process may take to exit once asked to.
const CLOSE: Duration = Duration::from_secs(2);
/// The longest arguments of a call step, as the engine bounds them (`MAX_ARGUMENT_BYTES`).
const MAX_ARGUMENTS: usize = 2 << 20;
/// What a step line may hold besides its arguments or result: its type, seq, function name, line,
/// a message of 2000 characters escaped.
const ENVELOPE: usize = 64 << 10;

/// The longest line a run may send: the longest step the engine makes for it, a call with the
/// longest arguments or a result of `result_bytes`, plus its envelope (security review M1). The
/// service builds a tree of every step, about 33 times its size, so the bound is kept tight.
fn max_line(result_bytes: u64) -> usize {
    let result = usize::try_from(result_bytes).unwrap_or(usize::MAX);
    MAX_ARGUMENTS.max(result).saturating_add(ENVELOPE)
}
/// Monty's allocator ends a process past its hard ceiling with this (`OOM_EXIT_CODE`).
const OUT_OF_MEMORY: i32 = 65;
/// A run process without a required sandbox layer exits with this.
const NO_SANDBOX: i32 = 70;

fn lock<T>(m: &Mutex<T>) -> MutexGuard<'_, T> {
    m.lock().unwrap_or_else(std::sync::PoisonError::into_inner)
}

/// Removes variables from the service's environment, so no process it starts could inherit them.
/// Call before any other thread exists.
#[allow(
    unsafe_code,
    reason = "changing the environment is unsafe once threads run; main calls this before any"
)]
pub fn forget_env(names: &[&str]) {
    for name in names {
        // SAFETY: called from main before the runtime or any other thread is started, so nothing
        // reads the environment concurrently.
        unsafe { std::env::remove_var(name) };
    }
}

/// Raises the soft limit on open files to the hard one (Rust, unlike Go, leaves it as it found
/// it: 1024 in Docker), and checks it is at least `need`. The limit it has, or the most it could
/// get when that is short of `need`.
#[allow(
    unsafe_code,
    reason = "getrlimit(2) and setrlimit(2) have no safe wrapper in std"
)]
pub fn raise_open_files(need: u64) -> Result<u64, u64> {
    let mut limit = libc::rlimit {
        rlim_cur: 0,
        rlim_max: 0,
    };
    // SAFETY: getrlimit(2) writes the rlimit passed by reference, which lives through the call.
    if unsafe { libc::getrlimit(libc::RLIMIT_NOFILE, &raw mut limit) } != 0 {
        return Err(0);
    }
    if limit.rlim_cur < limit.rlim_max {
        let raised = libc::rlimit {
            rlim_cur: limit.rlim_max,
            rlim_max: limit.rlim_max,
        };
        // SAFETY: setrlimit(2) reads the rlimit passed by reference, which lives through the call.
        // Raising the soft limit up to the hard one needs no privilege. Where the hard limit is
        // unlimited and the kernel takes no such soft limit (macOS), the soft limit stays.
        if unsafe { libc::setrlimit(libc::RLIMIT_NOFILE, &raw const raised) } == 0 {
            limit.rlim_cur = limit.rlim_max;
        }
    }
    let got = limit.rlim_cur;
    if got >= need { Ok(got) } else { Err(got) }
}

/// The file descriptors a runner of `workers` may hold at once: two pipes per run process (the
/// spares too), its connections (`connections`), and a margin for the listener, the runtime, the
/// standard streams and a process being started.
#[must_use]
pub fn open_files(workers: usize) -> u64 {
    let n = 2 * (workers + SPARES) + connections(workers) + 32;
    u64::try_from(n).unwrap_or(u64::MAX)
}

/// The most connections a runner of `workers` keeps open at once (security review M2): the
/// gateways need one per run in a step, and a few to spare. Past it, connections wait to be
/// accepted.
#[must_use]
pub fn connections(workers: usize) -> usize {
    workers.saturating_mul(2).saturating_add(64)
}

/// Kills the process group `pid` leads, its run process and anything it started, at once. Only
/// for a process not yet reaped: call it through `Inner::kill_group`, which checks that under
/// the lock every reap takes too, so a pid the kernel may have handed on is never signalled.
#[allow(unsafe_code, reason = "kill(2) has no safe wrapper in std")]
fn kill_group(pid: u32) {
    let Ok(pid) = i32::try_from(pid) else {
        return;
    };
    // SAFETY: kill(2) takes plain integers and touches no memory of this process; a negative pid
    // names the group, which the process leads (process_group(0)) and which has not been reaped.
    unsafe {
        libc::kill(-pid, libc::SIGKILL);
    }
}

/// One ready run process.
struct Proc {
    child: Child,
    pid: u32,
    stdin: ChildStdin,
    out: BufReader<ChildStdout>,
}

struct Inner {
    bin: PathBuf,
    ready: Duration,
    require_landlock: bool,
    spares: Mutex<VecDeque<JoinHandle<Option<Proc>>>>,
    /// Every process started and not yet reaped. A pid leaves it in the same critical section that
    /// reaps it (`try_reap`), and a group is signalled only while its pid is in it.
    live: Mutex<HashSet<u32>>,
    closed: AtomicBool,
    sandbox_logged: AtomicBool,
    log: Log,
    metrics: Arc<Metrics>,
}

impl Inner {
    /// Kills the group `pid` leads unless it has been reaped.
    fn kill_group(&self, pid: u32) {
        let live = lock(&self.live);
        if live.contains(&pid) {
            kill_group(pid);
        }
    }
}

/// The run processes of a runner.
#[derive(Clone)]
pub struct Procs(Arc<Inner>);

impl Procs {
    /// Starts the spares and waits until the first is ready (or has failed).
    pub async fn new(
        bin: PathBuf,
        ready: Duration,
        require_landlock: bool,
        log: Log,
        metrics: Arc<Metrics>,
    ) -> Self {
        let procs = Self(Arc::new(Inner {
            bin,
            ready,
            require_landlock,
            spares: Mutex::new(VecDeque::new()),
            live: Mutex::new(HashSet::new()),
            closed: AtomicBool::new(false),
            sandbox_logged: AtomicBool::new(false),
            log,
            metrics,
        }));
        let first = tokio::spawn(spawn(Arc::clone(&procs.0), ready));
        let first = first.await.ok().flatten();
        let mut spares = lock(&procs.0.spares);
        spares.push_back(tokio::spawn(async move { first }));
        while spares.len() < SPARES {
            spares.push_back(tokio::spawn(spawn(Arc::clone(&procs.0), ready)));
        }
        drop(spares);
        procs
    }

    /// The process ids of every process not yet waited for.
    #[must_use]
    pub fn live(&self) -> Vec<u32> {
        lock(&self.0.live).iter().copied().collect()
    }

    /// Kills every process at once: for a runner that must stop now.
    pub fn kill(&self) {
        self.0.closed.store(true, Ordering::SeqCst);
        // Under the lock every reap takes: no pid in it has been reaped.
        for pid in lock(&self.0.live).iter() {
            kill_group(*pid);
        }
    }

    /// Kills every process and waits for the spares.
    pub async fn close(&self) {
        self.kill();
        let spares: Vec<_> = lock(&self.0.spares).drain(..).collect();
        for spare in spares {
            // A spare may have started after the kill above.
            if let Ok(Some(p)) = spare.await {
                self.0.kill_group(p.pid);
                reap(&self.0, p).await;
            }
        }
    }

    /// The spare at the front, or a process spawned in what is left of `ready` from now: a spare
    /// that failed, or died after it got ready (the OOM killer takes run processes first), is
    /// replaced within that time. The spare is taken before anything is awaited, so no two runs
    /// ever share a process.
    async fn take(&self) -> Option<Proc> {
        let deadline = Instant::now() + self.0.ready;
        let taken = {
            let mut spares = lock(&self.0.spares);
            let taken = spares.pop_front();
            if !self.0.closed.load(Ordering::SeqCst) {
                while spares.len() < SPARES {
                    spares.push_back(tokio::spawn(spawn(Arc::clone(&self.0), self.0.ready)));
                }
            }
            taken
        };
        let mut p = match taken {
            Some(spare) => spare.await.ok().flatten(),
            None => None,
        };
        if let Some(mut proc) = p.take() {
            match try_reap(&self.0, &mut proc) {
                Reaped::Running => return Some(proc),
                // Died while it waited, the OOM killer's doing, say: it is reaped, and its group
                // (of one) is not signalled again.
                Reaped::Exited(status) => {
                    if let Some(signal) = status.signal() {
                        self.0.metrics.signal(Signal::of(signal));
                    }
                }
                Reaped::Unknown => {
                    self.0.kill_group(proc.pid);
                    reap(&self.0, proc).await;
                }
            }
        }
        let left = deadline.checked_duration_since(Instant::now())?;
        if left.is_zero() {
            return None;
        }
        spawn(Arc::clone(&self.0), left).await
    }
}

/// Starts a run process and waits up to `ready` for its ready line.
async fn spawn(inner: Arc<Inner>, ready: Duration) -> Option<Proc> {
    if inner.closed.load(Ordering::SeqCst) {
        return None;
    }
    // The process dies with the thread that starts it (PR_SET_PDEATHSIG, `code-runner-run`): this
    // runs on a runtime worker thread, which lives as long as the runtime, never on a blocking one.
    let mut cmd = Command::new(&inner.bin);
    // Nothing of the runner's own (its token above all) reaches the process that runs a script,
    // and nothing it prints reaches the runner's logs: it could hold values of a run.
    cmd.env_clear()
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .process_group(0)
        .kill_on_drop(true);
    let mut child = match cmd.spawn() {
        Ok(child) => child,
        Err(e) => {
            let class = format!("{:?}", e.kind());
            inner
                .log
                .event("run process failed", &[("error", Val::Str(&class))]);
            return None;
        }
    };
    let (Some(pid), Some(stdin), Some(stdout)) =
        (child.id(), child.stdin.take(), child.stdout.take())
    else {
        let _ = child.start_kill();
        let _ = child.wait().await;
        return None;
    };
    lock(&inner.live).insert(pid);
    // The OOM killer takes run processes before the runner: when the container runs out of
    // memory, a run fails, not the runner. Raising it needs no privilege; without /proc (not
    // Linux) nothing changes.
    let _ = std::fs::write(format!("/proc/{pid}/oom_score_adj"), "1000");
    let mut proc = Proc {
        child,
        pid,
        stdin,
        out: BufReader::new(stdout),
    };
    let failure = match timeout(ready, read_line(&mut proc.out, max_line(0))).await {
        Ok(Ok(Some(line))) => match FromRun::read(&line) {
            Ok(FromRun::Ready(layers)) => {
                inner.metrics.layers(layers);
                if !inner.sandbox_logged.swap(true, Ordering::SeqCst) {
                    let named = layers.named().map(|(name, layer)| (name, layer.as_str()));
                    inner.log.event("sandbox", &[("layers", Val::Obj(&named))]);
                }
                if sandboxed(layers, inner.require_landlock) {
                    return Some(proc);
                }
                SANDBOX
            }
            Ok(FromRun::Error(class)) if class == "sandbox" => SANDBOX,
            _ => "NotReady",
        },
        Ok(_) => "ExitBeforeReady",
        Err(_) => "ReadyTimeout",
    };
    inner.kill_group(proc.pid);
    let status = reap(&inner, proc).await;
    let failure = if status.and_then(|s| s.code()) == Some(NO_SANDBOX) {
        SANDBOX
    } else {
        failure
    };
    if !inner.closed.load(Ordering::SeqCst) {
        inner
            .log
            .event("run process failed", &[("error", Val::Str(failure))]);
    }
    None
}

/// The class of a process refused for its sandbox.
const SANDBOX: &str = "Sandbox";

/// Whether a process with `layers` may take runs: on Linux its required layers on, and everywhere
/// Landlock on (or partly, with an older ABI) when it is required too. Elsewhere than Linux
/// (development) the layers are off, and only a Landlock asked for is required.
fn sandboxed(layers: Layers, require_landlock: bool) -> bool {
    let required = [layers.no_new_privs, layers.seccomp, layers.rlimits];
    (!cfg!(target_os = "linux") || required.iter().all(|l| *l == Layer::On))
        && (!require_landlock || matches!(layers.landlock, Layer::On | Layer::Partial))
}

/// What `try_reap` found.
enum Reaped {
    Running,
    Exited(ExitStatus),
    /// The process cannot be waited for; it counts as reaped.
    Unknown,
}

/// Reaps the process if it has exited, and forgets it in the same critical section, so that no
/// `Inner::kill_group` sees its pid once the kernel may hand it on.
fn try_reap(inner: &Inner, proc: &mut Proc) -> Reaped {
    let mut live = lock(&inner.live);
    match proc.child.try_wait() {
        Ok(None) => Reaped::Running,
        Ok(Some(status)) => {
            live.remove(&proc.pid);
            Reaped::Exited(status)
        }
        Err(_) => {
            live.remove(&proc.pid);
            Reaped::Unknown
        }
    }
}

/// Waits until the process has exited, then reaps and forgets it (`try_reap`). tokio's own wait
/// would reap it outside the lock, so this waits for SIGCHLD instead, looking every 50 ms too, as
/// signals of several children may come as one.
async fn wait_exit(inner: &Inner, proc: &mut Proc) -> Option<ExitStatus> {
    let mut children = tokio::signal::unix::signal(tokio::signal::unix::SignalKind::child()).ok();
    loop {
        match try_reap(inner, proc) {
            Reaped::Running => {}
            Reaped::Exited(status) => return Some(status),
            Reaped::Unknown => return None,
        }
        match children.as_mut() {
            Some(children) => {
                let _ = timeout(Duration::from_millis(50), children.recv()).await;
            }
            None => tokio::time::sleep(Duration::from_millis(10)).await,
        }
    }
}

/// Waits for a process that has ended or been killed, and forgets it.
async fn reap(inner: &Inner, mut proc: Proc) -> Option<ExitStatus> {
    wait_exit(inner, &mut proc).await
}

/// Reads one line, without its line break; `None` at the end of the output. A line past `max`
/// bytes or not UTF-8 is an error.
async fn read_line(r: &mut BufReader<ChildStdout>, max: usize) -> std::io::Result<Option<String>> {
    let mut line = Vec::new();
    loop {
        let buf = r.fill_buf().await?;
        if buf.is_empty() {
            return Ok(None);
        }
        let end = buf.iter().position(|b| *b == b'\n');
        let n = end.unwrap_or(buf.len());
        if line.len() + n > max {
            return Err(std::io::Error::other("the line is too long"));
        }
        line.extend_from_slice(&buf[..n]);
        r.consume(end.map_or(n, |end| end + 1));
        if end.is_some() {
            break;
        }
    }
    String::from_utf8(line)
        .map(Some)
        .map_err(|_| std::io::Error::other("the line is not UTF-8"))
}

impl Starter for Procs {
    type Exec = ProcRun;

    async fn start(&self, m: StartRun, abort: Abort) -> Result<(ProcRun, StepText), NoFreeWorker> {
        let proc = self.take().await.ok_or(NoFreeWorker)?;
        let mut run = ProcRun {
            deadline: Duration::from_millis(u64::from(m.limits.cpu_ms)) + GRACE,
            max_line: max_line(m.limits.result_bytes),
            run_id: m.run_id.clone(),
            proc: Some(proc),
            inner: Arc::clone(&self.0),
            gone: false,
            killed: false,
        };
        let first = run.step(ToRun::Start(m).line(), abort).await;
        Ok((run, first))
    }
}

/// A run in its own process, seen from the runner.
pub struct ProcRun {
    proc: Option<Proc>,
    inner: Arc<Inner>,
    run_id: String,
    deadline: Duration,
    /// The longest line this run's process may send.
    max_line: usize,
    /// The process has ended or is being ended.
    gone: bool,
    /// The runner killed it.
    killed: bool,
}

impl ProcRun {
    async fn step(&mut self, line: String, mut abort: Abort) -> StepText {
        let max = self.max_line;
        let Some(p) = self.proc.as_mut().filter(|_| !self.gone) else {
            return if *abort.borrow() {
                StepText::cancelled()
            } else {
                StepText::stopped()
            };
        };
        let io = async {
            p.stdin.write_all(line.as_bytes()).await?;
            p.stdin.write_all(b"\n").await?;
            p.stdin.flush().await?;
            read_line(&mut p.out, max).await
        };
        let aborted = aborted(&mut abort);
        let answer = tokio::select! {
            answer = timeout(self.deadline, io) => answer,
            () = aborted => {
                self.kill();
                return StepText::cancelled();
            }
        };
        match answer {
            Err(_) => {
                self.kill();
                StepText::past_deadline()
            }
            Ok(Ok(Some(line))) => match FromRun::read(&line) {
                Ok(FromRun::Step(kind)) => StepText { text: line, kind },
                Ok(FromRun::Error(class)) => self.died(child_class(&class)),
                Ok(FromRun::Ready(_)) | Err(_) => self.died("ProtocolIssue"),
            },
            Ok(Ok(None)) => self.exited().await,
            Ok(Err(_)) => {
                // Not a line of the protocol (too long, say), or the pipe broke: see how the
                // process ended.
                let inner = Arc::clone(&self.inner);
                if self
                    .proc
                    .as_mut()
                    .is_some_and(|p| matches!(try_reap(&inner, p), Reaped::Running))
                {
                    self.died("ProtocolIssue")
                } else {
                    self.exited().await
                }
            }
        }
    }

    /// The process failed with an error of `class` (a fixed name, never text of the process): it
    /// is killed and its run stops.
    fn died(&mut self, class: &'static str) -> StepText {
        self.inner.log.event(
            "run stopped",
            &[
                ("runId", Val::Str(&self.run_id)),
                ("error", Val::Str(class)),
            ],
        );
        self.kill();
        StepText::stopped()
    }

    /// The process ended without its step: past its memory ceiling, or for a reason nobody
    /// expected.
    async fn exited(&mut self) -> StepText {
        self.gone = true;
        let status = match self.proc.as_mut() {
            Some(p) => timeout(Duration::from_secs(1), wait_exit(&self.inner, p))
                .await
                .ok()
                .flatten(),
            None => None,
        };
        if let Some(status) = status {
            if status.code() == Some(OUT_OF_MEMORY) {
                return StepText::out_of_memory();
            }
            if let Some(signal) = status.signal() {
                self.inner.metrics.signal(Signal::of(signal));
            }
        } else {
            self.kill();
        }
        self.inner.log.event(
            "run stopped",
            &[
                ("runId", Val::Str(&self.run_id)),
                ("error", Val::Str("HostExit")),
            ],
        );
        StepText::stopped()
    }

    fn kill(&mut self) {
        self.gone = true;
        self.killed = true;
        if let Some(p) = &self.proc {
            self.inner.kill_group(p.pid);
        }
    }
}

/// The class a run process names in `{"error":"<class>"}`, for the log: one of those it sends
/// (`code-runner-run`), or "other". The text comes from a process that runs an untrusted script
/// and is never logged as it is (security review L1).
fn child_class(class: &str) -> &'static str {
    match class {
        "panic" => "panic",
        "sandbox" => "sandbox",
        _ => "other",
    }
}

/// Resolves once `abort` is true (never when its sender is gone).
async fn aborted(abort: &mut Abort) {
    if abort.wait_for(|a| *a).await.map(drop).is_err() {
        std::future::pending::<()>().await;
    }
}

impl Execution for ProcRun {
    async fn resume(&mut self, r: Resume, abort: Abort) -> StepText {
        self.step(ToRun::Resume(r).line(), abort).await
    }

    /// Ends the run: the process is asked to close and killed when it does not in time (at once
    /// when it is gone already); resolves once it has exited.
    async fn cancel(mut self) {
        let Some(mut p) = self.proc.take() else {
            return;
        };
        if !self.gone {
            let close = format!("{}\n", ToRun::Close.line());
            let _ = p.stdin.write_all(close.as_bytes()).await;
            let _ = p.stdin.flush().await;
            match timeout(CLOSE, wait_exit(&self.inner, &mut p)).await {
                Ok(Some(status)) => {
                    if let Some(signal) = status.signal() {
                        self.inner.metrics.signal(Signal::of(signal));
                    }
                }
                _ => self.inner.kill_group(p.pid),
            }
        } else if self.killed {
            self.inner.kill_group(p.pid);
        }
        reap(&self.inner, p).await;
    }
}
