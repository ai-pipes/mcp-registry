// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Runs in processes of their own. Monty does work on the thread that holds a session (handing a
// huge integer over takes seconds, grows faster than its size, and only SIGKILL stops it), so each
// run's session lives in a run host (host.ts): a child process that leads its own process group,
// with the run's Monty worker in it. The main process only routes requests and keeps the run
// table. Every step has a deadline of cpuMs + 2 s; past it the group is killed and the step fails
// as cpu_time. A run holds its slot until its host has exited.
import { fork } from 'node:child_process';
import type { ChildProcess } from 'node:child_process';
import { writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { NoFreeWorker, errorClass } from './engine.ts';
import type { Execution, HostOutcome } from './engine.ts';
import { parseWithRawIntegers } from './json.ts';
import { parseStep } from './protocol.ts';
import type { StartRun, Step } from './protocol.ts';
import type { Starter } from './runs.ts';

// What the runner sends a run host. Every message names its run.
export type ToHost =
  | { type: 'start'; runId: string; run: StartRun }
  | { type: 'resume'; runId: string; seq: number; outcome: HostOutcome }
  | { type: 'close'; runId: string };

// What a run host sends the runner.
export type FromHost =
  | { type: 'ready' }
  | { type: 'pid'; runId: string; pid: number }
  | { type: 'step'; runId: string; json: string }
  | { type: 'busy'; runId: string }
  | { type: 'unexpected'; runId: string; errorClass: string }
  | { type: 'error'; runId: string; errorClass: string };

export interface ProcessesOptions {
  // Hears of a run that stopped for a reason nobody expected: its id and the error's class.
  onUnexpected?: (runId: string, errorClass: string) => void;
  // For tests: the run host's module, its arguments, and how long a host may take to get ready.
  entry?: URL;
  hostArgs?: string[];
  readyMs?: number;
}

// A step may take this much longer than the script's CPU time: type checking, hand-over.
const graceMs = 2000;
// How long a host may take to get ready, and to close after its run.
const readyMs = 10_000;
const closeMs = 2000;
// A host's JavaScript heap: Monty's values are rebuilt there.
const heapMb = 512;

const stopped = "The script's process stopped.";
const cancelled: Step = { type: 'failed', kind: 'runtime', message: 'The run was cancelled.' };
const pastDeadline: Step = {
  type: 'failed',
  kind: 'limit',
  message: 'The script ran past its time limit.',
  limit: 'cpu_time',
};

// killGroup ends a host and every process of its group, its Monty worker included, at once.
function killGroup(child: ChildProcess): void {
  if (child.pid !== undefined) {
    try {
      process.kill(-child.pid, 'SIGKILL');
    } catch {
      // The group has ended already.
    }
  }
  child.kill('SIGKILL');
}

// killedFirst makes the kernel's OOM killer take the host of pid, and the Monty worker it will
// start and that inherits the setting, before the runner: when the container runs out of memory,
// a run fails, not the runner. Raising a process's oom_score_adj needs no privilege. Without /proc
// (not Linux) nothing changes.
function killedFirst(pid: number | undefined): void {
  if (pid === undefined) {
    return;
  }
  try {
    writeFileSync(`/proc/${String(pid)}/oom_score_adj`, '1000');
  } catch {
    // Not Linux, or the host has ended already.
  }
}

// hostEnv is the whole environment of a run host: PATH, which Monty searches for its worker binary
// last, and TOKIO_WORKER_THREADS=1. Monty's Node addon starts a Tokio runtime with a worker thread
// per CPU otherwise, so the tasks of each run, which the container's pids limit counts, would grow
// with the node's CPU count (19 per run on 10 CPUs, over 70 on 64); one thread serves a host's one
// run. Nothing of the runner's own (its token above all) reaches the process that runs a script.
function hostEnv(): NodeJS.ProcessEnv {
  const path = process.env['PATH'];
  return { ...(path === undefined ? {} : { PATH: path }), TOKIO_WORKER_THREADS: '1' };
}

// running reports whether child has neither exited nor lost its channel.
function running(child: ChildProcess): boolean {
  return child.exitCode === null && child.signalCode === null && child.connected;
}

// exited settles once child has exited.
function exited(child: ChildProcess): Promise<void> {
  if (child.exitCode !== null || child.signalCode !== null) {
    return Promise.resolve();
  }
  return new Promise((resolve) => {
    child.once('exit', () => {
      resolve();
    });
  });
}

export class Processes implements Starter {
  readonly #entry: string;
  readonly #args: string[];
  readonly #readyMs: number;
  readonly #onUnexpected: (runId: string, errorClass: string) => void;
  // Every host that has not exited: spares and runs.
  readonly #hosts = new Set<ChildProcess>();
  // A host made ready ahead of the next run.
  #spare: Promise<ChildProcess>;
  #closed = false;

  private constructor(o: ProcessesOptions) {
    this.#entry = fileURLToPath(o.entry ?? new URL('./host.ts', import.meta.url));
    this.#args = o.hostArgs ?? [];
    this.#readyMs = o.readyMs ?? readyMs;
    this.#onUnexpected = o.onUnexpected ?? (() => {});
    this.#spare = this.#spawn();
  }

  static async create(o: ProcessesOptions = {}): Promise<Processes> {
    const processes = new Processes(o);
    await processes.#spare;
    return processes;
  }

  // Starts a run on the spare host and readies the next. The spare is taken before anything is
  // awaited, so no two runs ever share a host. Aborting signal ends the run at once.
  //
  // A spare that failed, or died or lost its channel after it got ready (the OOM killer takes
  // hosts first), is replaced by a host spawned in what is left of one readyMs from the start; the
  // spare was spawned before the start, so it is given up within that time too. Without a host in
  // time the start is NoFreeWorker, a 429: the run never began, so another runner may take it.
  async start(m: StartRun, signal: AbortSignal): Promise<ProcessRun> {
    const deadline = Date.now() + this.#readyMs;
    const taken = this.#spare;
    this.#spare = this.#spawn();
    let child: ChildProcess | undefined;
    try {
      child = await taken;
    } catch {
      child = undefined;
    }
    if (child !== undefined && !running(child)) {
      killGroup(child);
      child = undefined;
    }
    child ??= await this.#replacement(deadline);
    const run = new ProcessRun(child, m, signal, this.#onUnexpected);
    await run.begin(m);
    return run;
  }

  // Kills every host at once, with its Monty worker: for a runner that must stop now.
  kill(): void {
    this.#closed = true;
    for (const child of this.#hosts) {
      killGroup(child);
    }
  }

  async close(): Promise<void> {
    const hosts = [...this.#hosts];
    this.kill();
    await Promise.all(hosts.map((child) => exited(child)));
  }

  async #replacement(deadline: number): Promise<ChildProcess> {
    const left = deadline - Date.now();
    if (left <= 0) {
      throw new NoFreeWorker();
    }
    try {
      return await this.#spawn(left);
    } catch {
      throw new NoFreeWorker();
    }
  }

  #spawn(timeoutMs = this.#readyMs): Promise<ChildProcess> {
    if (this.#closed) {
      const refused = Promise.reject(new Error('the runner is stopping'));
      refused.catch(() => {});
      return refused;
    }
    const child = fork(this.#entry, this.#args, {
      // Its own process group, so that it and its Monty worker can be killed together.
      detached: true,
      serialization: 'advanced',
      // Nothing a host prints reaches the runner's logs: it could hold values of a run.
      stdio: ['ignore', 'ignore', 'ignore', 'ipc'],
      execArgv: [`--max-old-space-size=${heapMb}`],
      env: hostEnv(),
    });
    killedFirst(child.pid);
    this.#hosts.add(child);
    child.once('exit', () => {
      this.#hosts.delete(child);
    });
    const ready = new Promise<ChildProcess>((resolve, reject) => {
      const timer = setTimeout(() => {
        killGroup(child);
        reject(new Error('a run host did not get ready'));
      }, timeoutMs);
      const fail = () => {
        clearTimeout(timer);
        killGroup(child);
        reject(new Error('a run host ended before it was ready'));
      };
      child.once('error', fail);
      child.once('exit', fail);
      child.on('message', function onReady(m: FromHost) {
        if (m.type === 'ready') {
          clearTimeout(timer);
          child.off('message', onReady);
          child.off('error', fail);
          child.off('exit', fail);
          resolve(child);
        }
      });
    });
    // A spare nobody takes must not count as an unhandled rejection.
    ready.catch(() => {});
    return ready;
  }
}

// ProcessRun is a run in its own host, seen from the runner.
export class ProcessRun implements Execution {
  // The host's process id, which is also its process group's.
  readonly pid: number;
  readonly #child: ChildProcess;
  readonly #runId: string;
  readonly #deadlineMs: number;
  readonly #signal: AbortSignal;
  readonly #onUnexpected: (runId: string, errorClass: string) => void;
  readonly #exited: Promise<void>;
  #first: Step | undefined;
  #monty: number | undefined;
  #waiting: ((step: Step | 'busy') => void) | undefined;
  #timer: ReturnType<typeof setTimeout> | undefined;
  // Set once the host is ended or being ended.
  #gone = false;
  readonly #onAbort = () => {
    this.#kill(cancelled);
  };

  constructor(
    child: ChildProcess,
    m: StartRun,
    signal: AbortSignal,
    onUnexpected: (runId: string, errorClass: string) => void,
  ) {
    this.pid = child.pid ?? 0;
    this.#child = child;
    this.#runId = m.runId;
    this.#deadlineMs = m.limits.cpuMs + graceMs;
    this.#signal = signal;
    this.#onUnexpected = onUnexpected;
    this.#exited = exited(child);
    child.on('message', (msg: FromHost) => {
      this.#message(msg);
    });
    child.on('error', (e: unknown) => {
      this.#died(errorClass(e));
    });
    child.once('exit', () => {
      this.#died('HostExit');
    });
    if (signal.aborted) {
      this.#gone = true;
      killGroup(child);
    } else if (!running(child)) {
      // It died before the run began: its exit event has gone already.
      this.#died('HostExit');
    } else {
      signal.addEventListener('abort', this.#onAbort);
    }
  }

  get first(): Step {
    if (this.#first === undefined) {
      throw new Error('the run has not started');
    }
    return this.#first;
  }

  async begin(m: StartRun): Promise<void> {
    const first = await this.#step({ type: 'start', runId: this.#runId, run: m });
    if (first === 'busy') {
      this.#gone = true;
      this.#end();
      await this.#exited;
      throw new NoFreeWorker();
    }
    this.#first = first;
  }

  async resume(seq: number, outcome: HostOutcome): Promise<Step> {
    const step = await this.#step({ type: 'resume', runId: this.#runId, seq, outcome });
    return step === 'busy' ? failedStopped() : step;
  }

  // Ends the run and resolves once its host has exited: the host closes its session and pool, or
  // is killed when it does not in time.
  async cancel(): Promise<void> {
    if (!this.#gone) {
      this.#gone = true;
      this.#signal.removeEventListener('abort', this.#onAbort);
      if (this.#waiting === undefined) {
        this.#send({ type: 'close', runId: this.#runId });
        const timer = setTimeout(() => {
          this.#end();
        }, closeMs);
        await this.#exited;
        clearTimeout(timer);
        return;
      }
      this.#end(cancelled);
    }
    await this.#exited;
  }

  #send(msg: ToHost): void {
    if (this.#child.connected) {
      this.#child.send(msg);
    }
  }

  #step(msg: ToHost): Promise<Step | 'busy'> {
    if (this.#gone) {
      return Promise.resolve(this.#signal.aborted ? cancelled : failedStopped());
    }
    return new Promise((resolve) => {
      this.#waiting = resolve;
      this.#timer = setTimeout(() => {
        this.#kill(pastDeadline);
      }, this.#deadlineMs);
      this.#send(msg);
    });
  }

  #message(msg: FromHost): void {
    if (msg.type === 'ready') {
      return;
    }
    if (msg.runId !== this.#runId) {
      this.#died('ForeignRun');
      return;
    }
    switch (msg.type) {
      case 'pid':
        this.#monty = msg.pid;
        return;
      case 'step': {
        const step = parseStep(parseWithRawIntegers(msg.json));
        if ('issue' in step) {
          this.#died('ProtocolIssue');
          return;
        }
        if (step.type !== 'call') {
          // The run's Monty worker has ended: its id may soon name another process.
          this.#monty = undefined;
        }
        this.#settle(step);
        return;
      }
      case 'busy':
        this.#settle('busy');
        return;
      case 'unexpected':
        this.#onUnexpected(this.#runId, msg.errorClass);
        return;
      case 'error':
        this.#died(msg.errorClass);
    }
  }

  #settle(step: Step | 'busy'): void {
    clearTimeout(this.#timer);
    const waiting = this.#waiting;
    this.#waiting = undefined;
    waiting?.(step);
  }

  // The host failed or ended by itself.
  #died(cls: string): void {
    if (this.#gone) {
      return;
    }
    this.#gone = true;
    this.#onUnexpected(this.#runId, cls);
    this.#end(failedStopped());
  }

  // Ends the host at once: past a deadline, or when the run is aborted.
  #kill(step: Step): void {
    if (this.#gone && this.#waiting === undefined) {
      // cancel() may be waiting for a host that does not close.
      this.#end();
      return;
    }
    this.#gone = true;
    this.#end(step);
  }

  // Kills the host's group, and its Monty worker by its own id as well, and answers a waiting
  // step with step.
  #end(step?: Step): void {
    this.#signal.removeEventListener('abort', this.#onAbort);
    killGroup(this.#child);
    if (this.#monty !== undefined) {
      try {
        process.kill(this.#monty, 'SIGKILL');
      } catch {
        // It has ended already.
      }
      this.#monty = undefined;
    }
    if (step !== undefined) {
      this.#settle(step);
    }
  }
}

function failedStopped(): Step {
  return { type: 'failed', kind: 'runtime', message: stopped };
}
