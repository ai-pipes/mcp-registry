// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The run table on a fake starter and tokio's paused clock: workers, seq, idle runs and draining
//! (the TypeScript runner's runs.test.ts).

use std::{
    collections::VecDeque,
    sync::{
        Arc, Mutex,
        atomic::{AtomicUsize, Ordering},
    },
    time::Duration,
};

use code_runner_protocol::{FailKind, Limits, Outcome, Resume, StartRun, check::StepKind};
use tokio::sync::watch;

use super::{Abort, Claim, Execution, NoFreeWorker, Resumed, Runs, Started, Starter, StepText};
use crate::metrics::EndKind;

const IDLE_MS: u32 = 130_000;

fn message(n: u32) -> StartRun {
    StartRun {
        protocol: 1,
        run_id: format!("00000000-0000-4000-8000-{n:012}"),
        script: "result = f()".to_owned(),
        stubs: String::new(),
        functions: vec!["f".to_owned()],
        limits: Limits {
            cpu_ms: 10000,
            memory_bytes: 64 << 20,
            idle_ms: IDLE_MS,
            result_bytes: 24000,
        },
    }
}

fn id(n: u32) -> String {
    message(n).run_id
}

fn call(seq: u32) -> StepText {
    StepText {
        text: format!(r#"{{"type":"call","seq":{seq},"function":"f","arguments":{{}},"line":1}}"#),
        kind: StepKind::Call { seq },
    }
}

fn done() -> StepText {
    StepText {
        text: r#"{"type":"done","result":1}"#.to_owned(),
        kind: StepKind::Done,
    }
}

fn killed() -> StepText {
    StepText {
        text: r#"{"type":"failed","kind":"runtime","message":"killed"}"#.to_owned(),
        kind: StepKind::Failed(FailKind::Runtime),
    }
}

fn ok(seq: u32) -> Resume {
    Resume {
        seq,
        outcome: Outcome::Ok("1".to_owned()),
    }
}

/// What a test sees of an execution.
#[derive(Default)]
struct Seen {
    cancels: AtomicUsize,
    /// Resumes wait until this is true, when set.
    gate: Mutex<Option<watch::Receiver<bool>>>,
}

struct FakeExec {
    steps: VecDeque<StepText>,
    seen: Arc<Seen>,
}

async fn aborted(mut abort: Abort) {
    let _ = abort.wait_for(|a| *a).await;
}

impl Execution for FakeExec {
    async fn resume(&mut self, _r: Resume, abort: Abort) -> StepText {
        let gate = self.seen.gate.lock().expect("gate").clone();
        if let Some(mut gate) = gate {
            tokio::select! {
                _ = gate.wait_for(|open| *open) => {}
                () = aborted(abort) => return killed(),
            }
        }
        self.steps.pop_front().unwrap_or_else(StepText::stopped)
    }

    async fn cancel(self) {
        self.seen.cancels.fetch_add(1, Ordering::SeqCst);
    }
}

#[derive(Default)]
struct FakeStarter {
    scripts: Mutex<VecDeque<(StepText, Vec<StepText>)>>,
    started: Mutex<Vec<Arc<Seen>>>,
    fail: Mutex<bool>,
    /// Starts never end unless aborted.
    hang: Mutex<bool>,
}

impl Starter for Arc<FakeStarter> {
    type Exec = FakeExec;

    async fn start(
        &self,
        _m: StartRun,
        abort: Abort,
    ) -> Result<(FakeExec, StepText), NoFreeWorker> {
        if *self.fail.lock().expect("fail") {
            return Err(NoFreeWorker);
        }
        let seen = Arc::new(Seen::default());
        self.started
            .lock()
            .expect("started")
            .push(Arc::clone(&seen));
        if *self.hang.lock().expect("hang") {
            aborted(abort).await;
            return Ok((
                FakeExec {
                    steps: VecDeque::new(),
                    seen,
                },
                killed(),
            ));
        }
        let (first, steps) = self
            .scripts
            .lock()
            .expect("scripts")
            .pop_front()
            .unwrap_or_else(|| (call(1), vec![done()]));
        Ok((
            FakeExec {
                steps: steps.into(),
                seen,
            },
            first,
        ))
    }
}

type Ends = Arc<Mutex<Vec<(String, EndKind, u64)>>>;

fn table(workers: usize) -> (Arc<Runs<Arc<FakeStarter>>>, Arc<FakeStarter>, Ends) {
    let starter = Arc::new(FakeStarter::default());
    let ends: Ends = Arc::default();
    let kept = Arc::clone(&ends);
    let runs = Runs::new(
        Arc::clone(&starter),
        workers,
        Box::new(move |id, kind, ms| kept.lock().expect("ends").push((id.to_owned(), kind, ms))),
    );
    (runs, starter, ends)
}

fn ends(e: &Ends) -> Vec<(String, EndKind, u64)> {
    e.lock().expect("ends").clone()
}

fn kinds(e: &Ends) -> Vec<EndKind> {
    ends(e).into_iter().map(|(_, k, _)| k).collect()
}

fn seen(s: &FakeStarter, n: usize) -> Arc<Seen> {
    Arc::clone(&s.started.lock().expect("started")[n])
}

/// Lets every task that can go on do so, on the paused clock.
async fn settle() {
    for _ in 0..20 {
        tokio::task::yield_now().await;
    }
}

#[tokio::test(start_paused = true)]
async fn a_second_start_with_one_worker_is_busy_and_goes_once_the_first_is_done() {
    let (runs, _, e) = table(1);
    assert_eq!(runs.start(message(1)).await, Started::Step(call(1)));
    assert_eq!(runs.busy(), 1);
    assert_eq!(runs.start(message(2)).await, Started::Busy);
    tokio::time::advance(Duration::from_millis(1500)).await;
    assert_eq!(
        runs.resume(&id(1), ok(1), false).await,
        Resumed::Step(done())
    );
    assert_eq!(runs.busy(), 0);
    assert_eq!(ends(&e), [(id(1), EndKind::Done, 1500)]);
    assert_eq!(runs.start(message(2)).await, Started::Step(call(1)));
}

#[tokio::test(start_paused = true)]
async fn a_run_that_ends_at_its_first_step_frees_its_worker_at_once() {
    let (runs, s, e) = table(1);
    s.scripts
        .lock()
        .expect("scripts")
        .push_back((done(), vec![]));
    assert_eq!(runs.start(message(1)).await, Started::Step(done()));
    assert_eq!(runs.busy(), 0);
    assert_eq!(ends(&e), [(id(1), EndKind::Done, 0)]);
}

#[tokio::test(start_paused = true)]
async fn a_failure_ends_the_run_with_its_kind() {
    let (runs, s, e) = table(1);
    let failed = StepText {
        text: r#"{"type":"failed","kind":"syntax","message":"x","line":1}"#.to_owned(),
        kind: StepKind::Failed(FailKind::Syntax),
    };
    s.scripts
        .lock()
        .expect("scripts")
        .push_back((failed.clone(), vec![]));
    assert_eq!(runs.start(message(1)).await, Started::Step(failed));
    assert_eq!(kinds(&e), [EndKind::Syntax]);
}

#[tokio::test(start_paused = true)]
async fn a_start_without_a_process_is_busy_and_holds_nothing() {
    let (runs, s, e) = table(1);
    *s.fail.lock().expect("fail") = true;
    assert_eq!(runs.start(message(1)).await, Started::Busy);
    assert_eq!(runs.busy(), 0);
    assert!(ends(&e).is_empty());
    assert_eq!(runs.resume(&id(1), ok(1), false).await, Resumed::Unknown);
}

// A run id in use is found before the workers are counted.
#[tokio::test(start_paused = true)]
async fn a_run_id_already_in_use_is_refused_before_busy() {
    let (runs, _, _) = table(1);
    runs.start(message(1)).await;
    assert_eq!(runs.start(message(1)).await, Started::Exists);
    assert_eq!(runs.busy(), 1);
    assert_eq!(runs.start(message(2)).await, Started::Busy);
}

#[tokio::test(start_paused = true)]
async fn another_seq_is_a_conflict() {
    let (runs, _, _) = table(1);
    runs.start(message(1)).await;
    assert_eq!(runs.resume(&id(1), ok(2), false).await, Resumed::Conflict);
    assert_eq!(
        runs.resume(&id(1), ok(1), false).await,
        Resumed::Step(done())
    );
}

#[tokio::test(start_paused = true)]
async fn of_two_resumes_at_once_one_is_a_conflict() {
    let (runs, s, _) = table(1);
    runs.start(message(1)).await;
    let (open, gate) = watch::channel(false);
    *seen(&s, 0).gate.lock().expect("gate") = Some(gate);
    let run = id(1);
    let both = async {
        tokio::join!(runs.resume(&run, ok(1), false), async {
            let second = runs.resume(&run, ok(1), false).await;
            open.send_replace(true);
            second
        })
    };
    let (a, b) = both.await;
    assert!([&a, &b].contains(&&Resumed::Step(done())));
    assert!([&a, &b].contains(&&Resumed::Conflict));
}

#[tokio::test(start_paused = true)]
async fn a_run_that_calls_again_waits_for_the_next_seq() {
    let (runs, s, _) = table(1);
    s.scripts
        .lock()
        .expect("scripts")
        .push_back((call(1), vec![call(2), done()]));
    runs.start(message(1)).await;
    assert_eq!(
        runs.resume(&id(1), ok(1), false).await,
        Resumed::Step(call(2))
    );
    assert_eq!(runs.resume(&id(1), ok(1), false).await, Resumed::Conflict);
    assert_eq!(
        runs.resume(&id(1), ok(2), false).await,
        Resumed::Step(done())
    );
}

// A duplicate of a resume, sent while the resume is answered, is refused and never reaches the
// run's process: the run's next seq is set in the same critical section that ends its move
// (security review L3). Raced on several threads, many times over.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_duplicate_resume_is_refused_even_as_the_step_is_taken() {
    for n in 0..300 {
        let (runs, s, _) = table(1);
        s.scripts
            .lock()
            .expect("scripts")
            .push_back((call(1), vec![call(2), done(), done()]));
        runs.start(message(n)).await;
        let run = id(n);
        let first = {
            let (runs, run) = (Arc::clone(&runs), run.clone());
            tokio::spawn(async move { runs.resume(&run, ok(1), false).await })
        };
        let duplicates = {
            let (runs, run) = (Arc::clone(&runs), run.clone());
            tokio::spawn(async move {
                let mut taken = Vec::new();
                for _ in 0..2000 {
                    match runs.resume(&run, ok(1), false).await {
                        Resumed::Conflict => {}
                        other => taken.push(other),
                    }
                    tokio::task::yield_now().await;
                }
                taken
            })
        };
        let first = first.await.expect("first");
        let taken = duplicates.await.expect("duplicates");
        let steps: Vec<_> = [first]
            .into_iter()
            .chain(taken)
            .filter(|r| matches!(r, Resumed::Step(_)))
            .collect();
        assert_eq!(steps, [Resumed::Step(call(2))], "run {n}");
        assert_eq!(runs.resume(&run, ok(2), false).await, Resumed::Step(done()));
    }
}

#[tokio::test(start_paused = true)]
async fn a_claimed_run_takes_only_the_claimed_resume_and_is_free_again_once_released() {
    let (runs, _, _) = table(1);
    runs.start(message(1)).await;
    assert_eq!(runs.claim(&id(7)), Claim::Unknown);
    assert_eq!(runs.claim(&id(1)), Claim::Ok);
    assert_eq!(runs.claim(&id(1)), Claim::Conflict);
    assert_eq!(runs.resume(&id(1), ok(1), false).await, Resumed::Conflict);
    runs.release(&id(1));
    assert_eq!(runs.claim(&id(1)), Claim::Ok);
    assert_eq!(
        runs.resume(&id(1), ok(1), true).await,
        Resumed::Step(done())
    );
}

#[tokio::test(start_paused = true)]
async fn an_unknown_run_is_unknown() {
    let (runs, _, _) = table(1);
    assert_eq!(runs.resume(&id(9), ok(1), false).await, Resumed::Unknown);
}

#[tokio::test(start_paused = true)]
async fn a_run_with_no_resume_for_idle_ms_is_ended_and_forgotten() {
    let (runs, s, e) = table(1);
    runs.start(message(1)).await;
    tokio::time::sleep(Duration::from_millis(u64::from(IDLE_MS) - 1)).await;
    settle().await;
    assert_eq!(runs.busy(), 1);
    tokio::time::sleep(Duration::from_millis(1)).await;
    settle().await;
    assert_eq!(seen(&s, 0).cancels.load(Ordering::SeqCst), 1);
    assert_eq!(runs.busy(), 0);
    assert_eq!(ends(&e), [(id(1), EndKind::Expired, u64::from(IDLE_MS))]);
    assert_eq!(runs.resume(&id(1), ok(1), false).await, Resumed::Unknown);
}

#[tokio::test(start_paused = true)]
async fn a_resume_restarts_the_wait() {
    let (runs, s, _) = table(1);
    s.scripts
        .lock()
        .expect("scripts")
        .push_back((call(1), vec![call(2), done()]));
    runs.start(message(1)).await;
    tokio::time::sleep(Duration::from_millis(u64::from(IDLE_MS) - 1)).await;
    runs.resume(&id(1), ok(1), false).await;
    tokio::time::sleep(Duration::from_millis(u64::from(IDLE_MS) - 1)).await;
    settle().await;
    assert_eq!(
        runs.resume(&id(1), ok(2), false).await,
        Resumed::Step(done())
    );
}

#[tokio::test(start_paused = true)]
async fn cancel_frees_the_worker_and_an_unknown_run_is_fine() {
    let (runs, s, e) = table(1);
    runs.start(message(1)).await;
    runs.cancel(&id(1)).await;
    runs.cancel(&id(1)).await;
    runs.cancel(&id(7)).await;
    assert_eq!(runs.busy(), 0);
    assert_eq!(seen(&s, 0).cancels.load(Ordering::SeqCst), 1);
    assert_eq!(ends(&e), [(id(1), EndKind::Cancelled, 0)]);
    assert_eq!(runs.resume(&id(1), ok(1), false).await, Resumed::Unknown);
}

#[tokio::test(start_paused = true)]
async fn cancel_during_a_resume_waits_for_the_step_then_frees_the_worker_once() {
    let (runs, s, e) = table(1);
    runs.start(message(1)).await;
    let x = seen(&s, 0);
    let (open, gate) = watch::channel(false);
    *x.gate.lock().expect("gate") = Some(gate);
    let resumed = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.resume(&id(1), ok(1), false).await }
    });
    settle().await;
    let cancelled = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.cancel(&id(1)).await }
    });
    settle().await;
    // The process is still in use by the resume.
    assert_eq!(x.cancels.load(Ordering::SeqCst), 0);
    assert_eq!(runs.busy(), 1);
    assert_eq!(runs.resume(&id(1), ok(1), false).await, Resumed::Unknown);
    open.send_replace(true);
    assert_eq!(resumed.await.expect("resumed"), Resumed::Unknown);
    cancelled.await.expect("cancelled");
    assert_eq!(x.cancels.load(Ordering::SeqCst), 1);
    assert_eq!(runs.busy(), 0);
    assert_eq!(ends(&e), [(id(1), EndKind::Cancelled, 0)]);
}

// A cancel stops the run's process under the resume, whose step then fails: the resume of a
// cancelled run is unknown (404), and the run ends as cancelled.
#[tokio::test(start_paused = true)]
async fn cancel_during_a_resume_that_then_fails_answers_unknown() {
    let (runs, s, e) = table(1);
    s.scripts
        .lock()
        .expect("scripts")
        .push_back((call(1), vec![]));
    runs.start(message(1)).await;
    let x = seen(&s, 0);
    let (open, gate) = watch::channel(false);
    *x.gate.lock().expect("gate") = Some(gate);
    let resumed = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.resume(&id(1), ok(1), false).await }
    });
    settle().await;
    let cancelled = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.cancel(&id(1)).await }
    });
    settle().await;
    open.send_replace(true);
    assert_eq!(resumed.await.expect("resumed"), Resumed::Unknown);
    cancelled.await.expect("cancelled");
    assert_eq!(x.cancels.load(Ordering::SeqCst), 1);
    assert_eq!(runs.busy(), 0);
    assert_eq!(ends(&e), [(id(1), EndKind::Cancelled, 0)]);
}

#[tokio::test(start_paused = true)]
async fn drain_refuses_new_runs_lets_an_active_one_finish_and_cancels_the_rest_after_max() {
    let (runs, _, e) = table(3);
    runs.start(message(1)).await;
    runs.start(message(2)).await;
    let drained = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.drain(Duration::from_secs(60)).await }
    });
    settle().await;
    assert!(runs.draining());
    assert_eq!(runs.start(message(3)).await, Started::Draining);
    tokio::time::sleep(Duration::from_secs(1)).await;
    assert_eq!(
        runs.resume(&id(1), ok(1), false).await,
        Resumed::Step(done())
    );
    tokio::time::sleep(Duration::from_secs(58)).await;
    settle().await;
    assert!(!drained.is_finished());
    assert_eq!(runs.busy(), 1);
    tokio::time::sleep(Duration::from_secs(1)).await;
    drained.await.expect("drained");
    assert_eq!(runs.busy(), 0);
    assert_eq!(kinds(&e), [EndKind::Done, EndKind::Cancelled]);
}

#[tokio::test(start_paused = true)]
async fn drain_at_max_ends_a_resume_that_never_completes() {
    let (runs, s, e) = table(2);
    runs.start(message(1)).await;
    let x = seen(&s, 0);
    let (_never, gate) = watch::channel(false);
    *x.gate.lock().expect("gate") = Some(gate);
    let resumed = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.resume(&id(1), ok(1), false).await }
    });
    settle().await;
    let drained = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.drain(Duration::from_secs(60)).await }
    });
    tokio::time::sleep(Duration::from_millis(59_999)).await;
    settle().await;
    assert_eq!(runs.busy(), 1);
    tokio::time::sleep(Duration::from_millis(1)).await;
    drained.await.expect("drained");
    assert_eq!(resumed.await.expect("resumed"), Resumed::Unknown);
    assert_eq!(runs.busy(), 0);
    assert_eq!(ends(&e), [(id(1), EndKind::Cancelled, 60_000)]);
}

#[tokio::test(start_paused = true)]
async fn drain_at_max_ends_a_start_that_never_completes() {
    let (runs, s, e) = table(2);
    *s.hang.lock().expect("hang") = true;
    let started = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.start(message(1)).await }
    });
    settle().await;
    let drained = tokio::spawn({
        let runs = Arc::clone(&runs);
        async move { runs.drain(Duration::from_secs(60)).await }
    });
    tokio::time::sleep(Duration::from_secs(60)).await;
    drained.await.expect("drained");
    assert_eq!(
        started.await.expect("started"),
        Started::Step(StepText::cancelled())
    );
    assert_eq!(runs.busy(), 0);
    assert_eq!(kinds(&e), [EndKind::Cancelled]);
}

#[tokio::test(start_paused = true)]
async fn drain_ends_at_once_when_nothing_runs() {
    let (runs, _, _) = table(1);
    runs.drain(Duration::from_secs(130)).await;
    assert!(runs.draining());
}
