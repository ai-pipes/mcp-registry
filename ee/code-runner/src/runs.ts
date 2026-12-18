// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The runs a runner holds (design 8): each holds a worker from its start until it ends, paused
// runs included. A paused run waits for the resume of its call, at most idleMs. Nothing is
// shared between runs or between runners.
import { NoFreeWorker } from './engine.ts';
import type { Execution, HostResume } from './engine.ts';
import type { EndKind } from './metrics.ts';
import type { StartRun, Step } from './protocol.ts';

// Starter starts runs. Aborting signal ends the run at once, even in the middle of a step: its
// step then comes back failed.
export interface Starter {
  start(m: StartRun, signal: AbortSignal): Promise<Execution>;
}

export interface RunsOptions {
  // The runs that may hold a worker at once.
  workers: number;
  now?: () => number;
  // Hears of the end of every started run: how it ended and how long it took, in ms.
  onEnd?: (runId: string, kind: EndKind, ms: number) => void;
}

// Run is one started run.
interface Run {
  readonly id: string;
  readonly startedAt: number;
  readonly idleMs: number;
  // Undefined until the engine has started it.
  exec: Execution | undefined;
  // The seq of the call that waits for a resume.
  waiting: number;
  // A start or a resume is going on.
  moving: boolean;
  // The body of a resume is arriving (claim): no other resume is taken meanwhile.
  receiving: boolean;
  idle: ReturnType<typeof setTimeout> | undefined;
  // Set when the run is cancelled while it moves: it ends as this once it stops.
  stopAs: 'cancelled' | 'expired' | undefined;
  // Ends the run at once, even in the middle of a step.
  readonly abort: AbortController;
  // Settled once the run holds no worker.
  readonly freed: Promise<void>;
  free: () => void;
  released: boolean;
}

const cancelledStep: Step = { type: 'failed', kind: 'runtime', message: 'The run was cancelled.' };

export class Runs {
  readonly #engine: Starter;
  readonly #workers: number;
  readonly #now: () => number;
  readonly #onEnd: (runId: string, kind: EndKind, ms: number) => void;
  // The runs a gateway may still reach, by id.
  readonly #runs = new Map<string, Run>();
  // The runs that hold a worker, including those no longer reachable that still stop.
  readonly #holding = new Set<Run>();
  #draining = false;

  constructor(engine: Starter, o: RunsOptions) {
    this.#engine = engine;
    this.#workers = o.workers;
    this.#now = o.now ?? Date.now;
    this.#onEnd = o.onEnd ?? (() => {});
  }

  // Runs started and not ended, paused ones included.
  get busy(): number {
    return this.#holding.size;
  }

  get workers(): number {
    return this.#workers;
  }

  get draining(): boolean {
    return this.#draining;
  }

  async start(m: StartRun): Promise<Step | 'busy' | 'draining' | 'exists'> {
    if (this.#draining) {
      return 'draining';
    }
    if (this.#runs.has(m.runId)) {
      return 'exists';
    }
    if (this.#holding.size >= this.#workers) {
      return 'busy';
    }
    let free!: () => void;
    const freed = new Promise<void>((resolve) => {
      free = resolve;
    });
    const run: Run = {
      id: m.runId,
      startedAt: this.#now(),
      idleMs: m.limits.idleMs,
      exec: undefined,
      waiting: 0,
      moving: true,
      receiving: false,
      idle: undefined,
      stopAs: undefined,
      abort: new AbortController(),
      freed,
      free,
      released: false,
    };
    this.#runs.set(run.id, run);
    this.#holding.add(run);
    let exec: Execution;
    try {
      exec = await this.#engine.start(m, run.abort.signal);
    } catch (e) {
      // Not started: the run never was, and no end is reported.
      this.#runs.delete(run.id);
      this.#holding.delete(run);
      run.released = true;
      run.free();
      if (e instanceof NoFreeWorker) {
        return 'busy';
      }
      throw e;
    }
    run.exec = exec;
    run.moving = false;
    if (run.stopAs !== undefined) {
      await this.#close(run, run.stopAs);
      return cancelledStep;
    }
    return this.#after(run, exec.first);
  }

  // Claims a paused run for a resume whose body is still to be read, so that a body is read only
  // for a run that can take it and at most one per run at once. 'ok' is followed by resume(...,
  // true) or by release.
  claim(runId: string): 'ok' | 'unknown' | 'conflict' {
    const run = this.#runs.get(runId);
    if (run === undefined) {
      return 'unknown';
    }
    if (run.moving || run.receiving || run.exec === undefined) {
      return 'conflict';
    }
    run.receiving = true;
    return 'ok';
  }

  // Gives up a claim whose resume will not come (its body was refused or never arrived).
  release(runId: string): void {
    const run = this.#runs.get(runId);
    if (run !== undefined) {
      run.receiving = false;
    }
  }

  async resume(
    runId: string,
    r: HostResume,
    claimed = false,
  ): Promise<Step | 'unknown' | 'conflict'> {
    const run = this.#runs.get(runId);
    if (run === undefined) {
      return 'unknown';
    }
    if (claimed) {
      run.receiving = false;
    }
    const exec = run.exec;
    if (run.moving || run.receiving || exec === undefined || r.seq !== run.waiting) {
      return 'conflict';
    }
    run.moving = true;
    clearTimeout(run.idle);
    let step: Step;
    try {
      step = await exec.resume(r.seq, r.outcome);
    } catch (e) {
      run.moving = false;
      this.#runs.delete(run.id);
      const stopAs = run.stopAs;
      await this.#close(run, stopAs ?? 'runtime');
      if (stopAs !== undefined) {
        // Cancelled or expired meanwhile: its host was stopped under the resume.
        return 'unknown';
      }
      throw e;
    }
    run.moving = false;
    if (run.stopAs !== undefined) {
      await this.#close(run, run.stopAs);
      return 'unknown';
    }
    return this.#after(run, step);
  }

  // Ends a run; an unknown or ended run is fine. A run that moves stops once its step is made,
  // so its worker is never taken from under it.
  async cancel(runId: string): Promise<void> {
    const run = this.#runs.get(runId);
    if (run !== undefined) {
      await this.#stop(run, 'cancelled');
    }
  }

  // Refuses new runs, waits up to maxMs for the runs held to end, then ends the rest at once,
  // those in the middle of a step included.
  async drain(maxMs: number): Promise<void> {
    this.#draining = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const late = new Promise<void>((resolve) => {
      timer = setTimeout(resolve, maxMs);
    });
    await Promise.race([this.#allFreed(), late]);
    clearTimeout(timer);
    const stopped = [...this.#runs.values()].map((run) => this.#stop(run, 'cancelled'));
    for (const run of this.#holding) {
      run.stopAs ??= 'cancelled';
      run.abort.abort();
    }
    await Promise.all(stopped);
    await this.#allFreed();
  }

  async #allFreed(): Promise<void> {
    if (this.#holding.size === 0) {
      return;
    }
    await Promise.all([...this.#holding].map((run) => run.freed));
    // A run may have started meanwhile, before draining began.
    await this.#allFreed();
  }

  // Takes the step a run made: a call waits for its resume, anything else ends the run, whose
  // worker the engine has freed already.
  async #after(run: Run, step: Step): Promise<Step> {
    if (step.type === 'call') {
      run.waiting = step.seq;
      run.idle = setTimeout(() => {
        void this.#stop(run, 'expired');
      }, run.idleMs);
      return step;
    }
    this.#runs.delete(run.id);
    await this.#close(run, step.type === 'done' ? 'done' : step.kind);
    return step;
  }

  async #stop(run: Run, kind: 'cancelled' | 'expired'): Promise<void> {
    this.#runs.delete(run.id);
    clearTimeout(run.idle);
    if (run.moving) {
      run.stopAs ??= kind;
    } else {
      await this.#close(run, kind);
    }
    await run.freed;
  }

  // Frees the run's worker and reports its end, once.
  async #close(run: Run, kind: EndKind): Promise<void> {
    if (run.released) {
      return;
    }
    run.released = true;
    try {
      await run.exec?.cancel();
    } catch {
      // The session is closed or lost either way, and its worker goes back to the pool.
    }
    this.#holding.delete(run);
    this.#onEnd(run.id, kind, this.#now() - run.startedAt);
    run.free();
  }
}
