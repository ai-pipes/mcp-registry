// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Runs in threads of their own. Monty does work on the thread that holds a session (handing a
// huge integer over takes seconds and grows faster than its size), so each run's session lives
// in its own worker thread (thread.ts) and the main thread only routes requests and keeps the
// run table. Every step has a deadline of cpuMs + 2 s; past it the thread is ended, with its
// Monty process, and the step fails as cpu_time.
import { Worker } from 'node:worker_threads';
import { errorClass } from './engine.ts';
import type { Execution, HostOutcome } from './engine.ts';
import { parseWithRawIntegers } from './json.ts';
import { parseStep } from './protocol.ts';
import type { StartRun, Step } from './protocol.ts';
import type { Starter } from './runs.ts';

// What the main thread sends a run thread.
export type ToThread =
  | { type: 'start'; run: StartRun }
  | { type: 'resume'; seq: number; outcome: HostOutcome }
  | { type: 'close' };

// What a run thread sends the main thread.
export type FromThread =
  | { type: 'ready' }
  | { type: 'pid'; pid: number }
  | { type: 'step'; json: string }
  | { type: 'unexpected'; errorClass: string }
  | { type: 'error'; errorClass: string };

export interface ThreadsOptions {
  // Hears of a run that stopped for a reason nobody expected: its id and the error's class.
  onUnexpected?: (runId: string, errorClass: string) => void;
  // For tests: the run thread's module.
  entry?: URL;
}

// A step may take this much longer than the script's CPU time: type checking, hand-over.
const graceMs = 2000;
// How long a thread may take to get ready, and to close after its run.
const readyMs = 10_000;
const closeMs = 2000;
// A run thread's JavaScript heap: Monty's values are rebuilt there.
const heapMb = 512;

const stopped = "The script's process stopped.";
const cancelled: Step = { type: 'failed', kind: 'runtime', message: 'The run was cancelled.' };

function failed(kind: 'runtime' | 'limit', message: string): Step {
  return kind === 'limit'
    ? { type: 'failed', kind, message, limit: 'cpu_time' }
    : { type: 'failed', kind, message };
}

// threadErrorClass names an error from a thread: errors cross threads as plain Errors that keep
// their name.
function threadErrorClass(e: unknown): string {
  return e instanceof Error && e.name !== '' ? e.name : errorClass(e);
}

export class Threads implements Starter {
  readonly #entry: URL;
  readonly #onUnexpected: (runId: string, errorClass: string) => void;
  // A thread made ready ahead of the next run.
  #spare: Promise<Worker>;
  #closed = false;

  private constructor(o: ThreadsOptions) {
    this.#entry = o.entry ?? new URL('./thread.ts', import.meta.url);
    this.#onUnexpected = o.onUnexpected ?? (() => {});
    this.#spare = this.#spawn();
  }

  static async create(o: ThreadsOptions = {}): Promise<Threads> {
    const threads = new Threads(o);
    await threads.#spare;
    return threads;
  }

  // Starts a run on the spare thread and readies the next. Aborting signal ends the run at once.
  async start(m: StartRun, signal: AbortSignal): Promise<Execution> {
    let worker: Worker;
    try {
      worker = await this.#spare;
    } catch {
      worker = await this.#spawn();
    } finally {
      if (!this.#closed) {
        this.#spare = this.#spawn();
      }
    }
    const run = new ThreadRun(worker, m, signal, this.#onUnexpected);
    await run.begin(m);
    return run;
  }

  async close(): Promise<void> {
    this.#closed = true;
    try {
      await (await this.#spare).terminate();
    } catch {
      // A spare that never got ready has ended already.
    }
  }

  #spawn(): Promise<Worker> {
    const worker = new Worker(this.#entry, {
      resourceLimits: { maxOldGenerationSizeMb: heapMb },
    });
    const ready = new Promise<Worker>((resolve, reject) => {
      const timer = setTimeout(() => {
        void worker.terminate();
        reject(new Error('a run thread did not get ready'));
      }, readyMs);
      const fail = (e: unknown) => {
        clearTimeout(timer);
        reject(e instanceof Error ? e : new Error('a run thread ended before it was ready'));
      };
      worker.once('error', fail);
      worker.once('exit', fail);
      worker.on('message', function onReady(m: FromThread) {
        if (m.type === 'ready') {
          clearTimeout(timer);
          worker.off('message', onReady);
          worker.off('error', fail);
          worker.off('exit', fail);
          resolve(worker);
        }
      });
    });
    // A spare nobody takes must not count as an unhandled rejection.
    ready.catch(() => {});
    return ready;
  }
}

// ThreadRun is a run on its own thread, seen from the main thread.
class ThreadRun implements Execution {
  readonly #worker: Worker;
  readonly #runId: string;
  readonly #deadlineMs: number;
  readonly #signal: AbortSignal;
  readonly #onUnexpected: (runId: string, errorClass: string) => void;
  #first: Step | undefined;
  #pid: number | undefined;
  #waiting: ((step: Step) => void) | undefined;
  #timer: ReturnType<typeof setTimeout> | undefined;
  // Set once the thread is ended or being ended.
  #gone = false;
  readonly #onAbort = () => {
    this.#kill(cancelled);
  };

  constructor(
    worker: Worker,
    m: StartRun,
    signal: AbortSignal,
    onUnexpected: (runId: string, errorClass: string) => void,
  ) {
    this.#worker = worker;
    this.#runId = m.runId;
    this.#deadlineMs = m.limits.cpuMs + graceMs;
    this.#signal = signal;
    this.#onUnexpected = onUnexpected;
    worker.on('message', (msg: FromThread) => {
      this.#message(msg);
    });
    worker.on('error', (e: unknown) => {
      this.#died(threadErrorClass(e));
    });
    worker.on('exit', () => {
      this.#died('ThreadExit');
    });
    signal.addEventListener('abort', this.#onAbort);
  }

  get first(): Step {
    if (this.#first === undefined) {
      throw new Error('the run has not started');
    }
    return this.#first;
  }

  async begin(m: StartRun): Promise<void> {
    this.#first = await this.#step({ type: 'start', run: m });
  }

  resume(seq: number, outcome: HostOutcome): Promise<Step> {
    return this.#step({ type: 'resume', seq, outcome });
  }

  // Ends the run: the thread closes its session and pool, or is ended when it does not in time.
  async cancel(): Promise<void> {
    if (this.#gone) {
      return;
    }
    this.#gone = true;
    this.#signal.removeEventListener('abort', this.#onAbort);
    if (this.#waiting !== undefined) {
      this.#end(cancelled);
      return;
    }
    const exited = new Promise<void>((resolve) => {
      this.#worker.once('exit', () => {
        resolve();
      });
    });
    this.#send({ type: 'close' });
    const timer = setTimeout(() => {
      this.#end();
    }, closeMs);
    await exited;
    clearTimeout(timer);
  }

  #step(msg: ToThread): Promise<Step> {
    if (this.#gone) {
      return Promise.resolve(this.#signal.aborted ? cancelled : failed('runtime', stopped));
    }
    return new Promise((resolve) => {
      this.#waiting = resolve;
      this.#timer = setTimeout(() => {
        this.#kill(failed('limit', 'The script ran past its time limit.'));
      }, this.#deadlineMs);
      this.#send(msg);
    });
  }

  // The empty transfer list is all a worker's postMessage takes besides the message.
  #send(msg: ToThread): void {
    this.#worker.postMessage(msg, []);
  }

  #message(msg: FromThread): void {
    switch (msg.type) {
      case 'pid':
        this.#pid = msg.pid;
        return;
      case 'step': {
        const step = parseStep(parseWithRawIntegers(msg.json));
        if ('issue' in step) {
          this.#died('ProtocolIssue');
          return;
        }
        if (step.type !== 'call') {
          // The run's worker process has ended: its id may soon name another process.
          this.#pid = undefined;
        }
        this.#settle(step);
        return;
      }
      case 'unexpected':
        this.#onUnexpected(this.#runId, msg.errorClass);
        return;
      case 'error':
        this.#died(msg.errorClass);
        return;
      case 'ready':
        return;
    }
  }

  #settle(step: Step): void {
    clearTimeout(this.#timer);
    const waiting = this.#waiting;
    this.#waiting = undefined;
    waiting?.(step);
  }

  // The thread failed or ended by itself.
  #died(cls: string): void {
    if (this.#gone) {
      return;
    }
    this.#gone = true;
    this.#onUnexpected(this.#runId, cls);
    this.#end(failed('runtime', stopped));
  }

  // Ends the thread at once: past a deadline, or when the run is aborted.
  #kill(step: Step): void {
    if (this.#gone) {
      // cancel() may be waiting for a thread that does not close.
      this.#end();
      return;
    }
    this.#gone = true;
    this.#end(step);
  }

  // Ends the thread and its Monty process, and answers a waiting step with step.
  #end(step?: Step): void {
    this.#signal.removeEventListener('abort', this.#onAbort);
    void this.#worker.terminate();
    if (this.#pid !== undefined) {
      try {
        // The pool lived on the thread, so nothing else ends its process.
        process.kill(this.#pid, 'SIGKILL');
      } catch {
        // It has ended already.
      }
      this.#pid = undefined;
    }
    if (step !== undefined) {
      this.#settle(step);
    }
  }
}
