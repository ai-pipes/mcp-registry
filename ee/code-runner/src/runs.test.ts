// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The run table on a fake engine and a fake clock: workers, seq, idle runs and draining.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { NoFreeWorker } from './engine.ts';
import type { Execution } from './engine.ts';
import type { EndKind } from './metrics.ts';
import type { Resume, StartRun, Step } from './protocol.ts';
import { Runs } from './runs.ts';

const idleMs = 130000;

function message(n: number): StartRun {
  return {
    protocol: 1,
    runId: `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`,
    script: 'result = f()',
    stubs: '',
    functions: ['f'],
    limits: { cpuMs: 10000, memoryBytes: 64 << 20, idleMs, resultBytes: 24000 },
  };
}

const call = (seq: number): Step => ({
  type: 'call',
  seq,
  function: 'f',
  arguments: {},
  line: 1,
});
const done: Step = { type: 'done', result: 1 };
const ok = (seq: number): Resume => ({ seq, outcome: { ok: true, value: 1 } });

const killed: Step = { type: 'failed', kind: 'runtime', message: 'killed' };

// aborted settles when signal aborts, as a run host ends when it is killed.
function aborted(signal: AbortSignal): Promise<'aborted'> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve('aborted');
    }
    signal.addEventListener('abort', () => resolve('aborted'));
  });
}

// FakeExecution answers each resume with the next step of its script, when the test lets it.
class FakeExecution implements Execution {
  readonly first: Step;
  readonly steps: Step[];
  readonly signal: AbortSignal;
  cancels = 0;
  // Resumes wait for this when set.
  gate: Promise<void> | undefined;

  constructor(first: Step, steps: Step[], signal: AbortSignal) {
    this.first = first;
    this.steps = steps;
    this.signal = signal;
  }

  async resume(): Promise<Step> {
    if ((await Promise.race([this.gate, aborted(this.signal)])) === 'aborted') {
      return killed;
    }
    const step = this.steps.shift();
    if (step === undefined) {
      throw new Error('no more steps');
    }
    return step;
  }

  cancel(): Promise<void> {
    this.cancels++;
    return Promise.resolve();
  }
}

// FakeEngine starts each run with the next script it was given.
class FakeEngine {
  readonly scripts: { first: Step; steps: Step[] }[] = [];
  readonly started: FakeExecution[] = [];
  fail: Error | undefined;
  // Starts never end unless aborted.
  hang = false;

  async start(_m: StartRun, signal: AbortSignal): Promise<Execution> {
    if (this.fail !== undefined) {
      throw this.fail;
    }
    if (this.hang) {
      await aborted(signal);
      const x = new FakeExecution(killed, [], signal);
      this.started.push(x);
      return x;
    }
    const s = this.scripts.shift() ?? { first: call(1), steps: [done] };
    const x = new FakeExecution(s.first, s.steps, signal);
    this.started.push(x);
    return Promise.resolve(x);
  }
}

let engine: FakeEngine;
let clock: number;
let ends: [string, EndKind, number][];

function table(workers: number): Runs {
  return new Runs(engine, {
    workers,
    now: () => clock,
    onEnd: (id, kind, ms) => ends.push([id, kind, ms]),
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  engine = new FakeEngine();
  clock = 0;
  ends = [];
});
afterEach(() => {
  vi.useRealTimers();
});

describe('workers', () => {
  it('a second start with one worker is busy, and goes once the first is done', async () => {
    const runs = table(1);
    expect(await runs.start(message(1))).toEqual(call(1));
    expect(runs.busy).toBe(1);
    expect(await runs.start(message(2))).toBe('busy');
    clock = 1500;
    expect(await runs.resume(message(1).runId, ok(1))).toEqual(done);
    expect(runs.busy).toBe(0);
    expect(ends).toEqual([[message(1).runId, 'done', 1500]]);
    expect(await runs.start(message(2))).toEqual(call(1));
  });

  it('a run that ends at its first step frees its worker at once', async () => {
    engine.scripts.push({ first: done, steps: [] });
    const runs = table(1);
    expect(await runs.start(message(1))).toEqual(done);
    expect(runs.busy).toBe(0);
    expect(ends).toEqual([[message(1).runId, 'done', 0]]);
  });

  it('a failure ends the run with its kind', async () => {
    const failed: Step = { type: 'failed', kind: 'syntax', message: 'x', line: 1 };
    engine.scripts.push({ first: failed, steps: [] });
    const runs = table(1);
    expect(await runs.start(message(1))).toEqual(failed);
    expect(ends.map(([, kind]) => kind)).toEqual(['syntax']);
  });

  it('a start the engine refuses for want of a worker is busy and holds nothing', async () => {
    engine.fail = new NoFreeWorker();
    const runs = table(1);
    expect(await runs.start(message(1))).toBe('busy');
    expect(runs.busy).toBe(0);
    expect(ends).toEqual([]);
  });

  it('another engine error goes to the caller and holds nothing', async () => {
    engine.fail = new TypeError('boom');
    const runs = table(1);
    await expect(runs.start(message(1))).rejects.toThrow(TypeError);
    expect(runs.busy).toBe(0);
    expect(await runs.resume(message(1).runId, ok(1))).toBe('unknown');
  });

  it('a run id already in use is refused', async () => {
    const runs = table(2);
    await runs.start(message(1));
    expect(await runs.start(message(1))).toBe('exists');
    expect(runs.busy).toBe(1);
  });
});

describe('resume', () => {
  it('another seq is a conflict', async () => {
    const runs = table(1);
    await runs.start(message(1));
    expect(await runs.resume(message(1).runId, ok(2))).toBe('conflict');
    expect(await runs.resume(message(1).runId, ok(1))).toEqual(done);
  });

  it('of two resumes at once, one is a conflict', async () => {
    const runs = table(1);
    await runs.start(message(1));
    const [a, b] = await Promise.all([
      runs.resume(message(1).runId, ok(1)),
      runs.resume(message(1).runId, ok(1)),
    ]);
    expect([a, b]).toContainEqual(done);
    expect([a, b]).toContainEqual('conflict');
  });

  it('a run that calls again waits for the next seq', async () => {
    engine.scripts.push({ first: call(1), steps: [call(2), done] });
    const runs = table(1);
    await runs.start(message(1));
    expect(await runs.resume(message(1).runId, ok(1))).toEqual(call(2));
    expect(await runs.resume(message(1).runId, ok(1))).toBe('conflict');
    expect(await runs.resume(message(1).runId, ok(2))).toEqual(done);
  });

  it('a claimed run takes only the claimed resume, and is free again once released', async () => {
    const runs = table(1);
    await runs.start(message(1));
    const id = message(1).runId;
    expect(runs.claim(message(7).runId)).toBe('unknown');
    expect(runs.claim(id)).toBe('ok');
    expect(runs.claim(id)).toBe('conflict');
    expect(await runs.resume(id, ok(1))).toBe('conflict');
    runs.release(id);
    expect(runs.claim(id)).toBe('ok');
    expect(await runs.resume(id, ok(1), true)).toEqual(done);
  });

  it('an unknown run is unknown', async () => {
    expect(await table(1).resume(message(9).runId, ok(1))).toBe('unknown');
  });
});

describe('idle runs', () => {
  it('a run with no resume for idleMs is cancelled and forgotten', async () => {
    const runs = table(1);
    await runs.start(message(1));
    await vi.advanceTimersByTimeAsync(idleMs - 1);
    expect(runs.busy).toBe(1);
    clock = idleMs;
    await vi.advanceTimersByTimeAsync(1);
    expect(engine.started[0]?.cancels).toBe(1);
    expect(runs.busy).toBe(0);
    expect(ends).toEqual([[message(1).runId, 'expired', idleMs]]);
    expect(await runs.resume(message(1).runId, ok(1))).toBe('unknown');
  });

  it('a resume restarts the wait', async () => {
    engine.scripts.push({ first: call(1), steps: [call(2), done] });
    const runs = table(1);
    await runs.start(message(1));
    await vi.advanceTimersByTimeAsync(idleMs - 1);
    await runs.resume(message(1).runId, ok(1));
    await vi.advanceTimersByTimeAsync(idleMs - 1);
    expect(await runs.resume(message(1).runId, ok(2))).toEqual(done);
  });
});

describe('cancel', () => {
  it('frees the worker; an unknown run is fine', async () => {
    const runs = table(1);
    await runs.start(message(1));
    await runs.cancel(message(1).runId);
    await runs.cancel(message(1).runId);
    await runs.cancel(message(7).runId);
    expect(runs.busy).toBe(0);
    expect(engine.started[0]?.cancels).toBe(1);
    expect(ends).toEqual([[message(1).runId, 'cancelled', 0]]);
    expect(await runs.resume(message(1).runId, ok(1))).toBe('unknown');
  });

  it('during a resume waits for the step, then frees the worker once', async () => {
    const runs = table(1);
    await runs.start(message(1));
    let open!: () => void;
    const x = engine.started[0];
    if (x === undefined) {
      throw new Error('not started');
    }
    x.gate = new Promise<void>((resolve) => {
      open = resolve;
    });
    const resumed = runs.resume(message(1).runId, ok(1));
    const cancelled = runs.cancel(message(1).runId);
    await vi.advanceTimersByTimeAsync(0);
    // The worker is still in use by the resume.
    expect(x.cancels).toBe(0);
    expect(runs.busy).toBe(1);
    expect(await runs.resume(message(1).runId, ok(1))).toBe('unknown');
    open();
    expect(await resumed).toBe('unknown');
    await cancelled;
    expect(x.cancels).toBe(1);
    expect(runs.busy).toBe(0);
    expect(ends).toEqual([[message(1).runId, 'cancelled', 0]]);
  });

  // A cancel stops the run's host under the resume, which may then fail rather than come back:
  // the resume of a cancelled run is unknown (404), not an error (500).
  it('during a resume that then fails answers unknown, and ends the run as cancelled', async () => {
    const runs = table(1);
    await runs.start(message(1));
    let open!: () => void;
    const x = engine.started[0];
    if (x === undefined) {
      throw new Error('not started');
    }
    x.gate = new Promise<void>((resolve) => {
      open = resolve;
    });
    x.steps.length = 0; // the resume throws
    const resumed = runs.resume(message(1).runId, ok(1));
    const cancelled = runs.cancel(message(1).runId);
    await vi.advanceTimersByTimeAsync(0);
    open();
    expect(await resumed).toBe('unknown');
    await cancelled;
    expect(x.cancels).toBe(1);
    expect(runs.busy).toBe(0);
    expect(ends).toEqual([[message(1).runId, 'cancelled', 0]]);
  });
});

describe('drain', () => {
  it('refuses new runs, lets an active one finish, cancels the rest after maxMs', async () => {
    const runs = table(3);
    await runs.start(message(1));
    await runs.start(message(2));
    const drained = runs.drain(60000);
    expect(runs.draining).toBe(true);
    expect(await runs.start(message(3))).toBe('draining');
    await vi.advanceTimersByTimeAsync(1000);
    expect(await runs.resume(message(1).runId, ok(1))).toEqual(done);
    let over = false;
    void drained.then(() => {
      over = true;
    });
    await vi.advanceTimersByTimeAsync(58000);
    expect(over).toBe(false);
    expect(runs.busy).toBe(1);
    await vi.advanceTimersByTimeAsync(1000);
    await drained;
    expect(runs.busy).toBe(0);
    expect(ends.map(([, kind]) => kind)).toEqual(['done', 'cancelled']);
  });

  it('at maxMs ends a resume that never completes', async () => {
    const runs = table(2);
    await runs.start(message(1));
    const x = engine.started[0];
    if (x === undefined) {
      throw new Error('not started');
    }
    x.gate = new Promise<void>(() => {});
    const resumed = runs.resume(message(1).runId, ok(1));
    const drained = runs.drain(60000);
    await vi.advanceTimersByTimeAsync(59999);
    expect(runs.busy).toBe(1);
    clock = 60000;
    await vi.advanceTimersByTimeAsync(1);
    await drained;
    expect(await resumed).toBe('unknown');
    expect(runs.busy).toBe(0);
    expect(ends).toEqual([[message(1).runId, 'cancelled', 60000]]);
  });

  it('at maxMs ends a start that never completes', async () => {
    engine.hang = true;
    const runs = table(2);
    const started = runs.start(message(1));
    const drained = runs.drain(60000);
    await vi.advanceTimersByTimeAsync(60000);
    await drained;
    expect(await started).toMatchObject({ type: 'failed' });
    expect(runs.busy).toBe(0);
    expect(ends.map(([, kind]) => kind)).toEqual(['cancelled']);
  });

  it('ends at once when nothing runs', async () => {
    const runs = table(1);
    await runs.drain(130000);
    expect(runs.draining).toBe(true);
  });
});
