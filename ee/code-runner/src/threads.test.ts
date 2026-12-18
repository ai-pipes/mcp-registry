// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Runs in their own threads: a run that stalls its thread stalls no other run, every step has a
// deadline, and a thread that dies ends its run.
import { afterAll, beforeAll, describe, expect, it } from 'vite-plus/test';
import type { Execution } from './engine.ts';
import type { Limits, StartRun, Step } from './protocol.ts';
import { Threads } from './threads.ts';

const stubs = 'from typing import Any\ndef f(**kwargs: Any) -> Any: ...\n';
const defaults: Limits = {
  cpuMs: 10000,
  memoryBytes: 64 << 20,
  idleMs: 130000,
  resultBytes: 24000,
};
let n = 0;

function message(code: string, limits: Partial<Limits> = {}): StartRun {
  n++;
  return {
    protocol: 1,
    runId: `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`,
    code,
    stubs,
    functions: ['f'],
    limits: { ...defaults, ...limits },
  };
}

let threads: Threads;
const unexpected: [string, string][] = [];
beforeAll(async () => {
  threads = await Threads.create({ onUnexpected: (id, cls) => unexpected.push([id, cls]) });
});
afterAll(async () => {
  await threads.close();
});

const never = new AbortController().signal;

async function first(m: StartRun, signal = never): Promise<[Step, Execution]> {
  const x = await threads.start(m, signal);
  return [x.first, x];
}

describe('steps', () => {
  it('a run goes from its start through a call to its result', async () => {
    const [step, x] = await first(message('result = f(x=1) + 1'));
    expect(step).toEqual({ type: 'call', seq: 1, function: 'f', arguments: { x: 1 }, line: 1 });
    expect(await x.resume(1, { ok: true, value: 41 })).toEqual({ type: 'done', result: 42 });
    await x.cancel();
  });

  it('integers past 2^53 cross the thread exactly both ways', async () => {
    const [, x] = await first(message('result = [f(), 2**60]'));
    const step = await x.resume(1, { ok: true, value: 9007199254740993n });
    expect(JSON.stringify(step)).toBe(
      '{"type":"done","result":[9007199254740993,1152921504606846976]}',
    );
    await x.cancel();
  });
});

// Monty hands 2**20000000 over in seconds on the thread that holds the session.
describe('a run that stalls its thread', () => {
  it.each([
    ['as its result', 'result = 2**20000000'],
    ['as a call argument', 'f(x=2**20000000)\nresult = 1'],
  ])(
    '%s: another run goes on, and it ends at its deadline',
    async (_name, code) => {
      const t0 = Date.now();
      const stalled = first(message(code, { cpuMs: 500 }));
      // Let the stalled run reach Monty's hand-over.
      await new Promise((resolve) => setTimeout(resolve, 300));
      const t1 = Date.now();
      const [quick, x] = await first(message('result = 1'));
      expect(quick).toEqual({ type: 'done', result: 1 });
      expect(Date.now() - t1).toBeLessThan(500);
      await x.cancel();
      const [step, y] = await stalled;
      expect(step).toMatchObject({ type: 'failed', kind: 'limit', limit: 'cpu_time' });
      // cpuMs + 2000 ms, and the time to start a thread.
      expect(Date.now() - t0).toBeLessThan(500 + 2000 + 1000);
      await y.cancel();
    },
    20000,
  );
});

describe('ending a run', () => {
  it('aborting ends a step at once', async () => {
    const abort = new AbortController();
    const [, x] = await first(message('result = f()'), abort.signal);
    const resumed = x.resume(1, { ok: true, value: 'a' });
    abort.abort();
    expect(await resumed).toMatchObject({ type: 'failed' });
    await x.cancel();
  });

  it('a thread that dies ends its run as stopped, with the error class reported', async () => {
    const broken = await Threads.create({
      entry: new URL('../test/threads/crash.ts', import.meta.url),
      onUnexpected: (id, cls) => unexpected.push([id, cls]),
    });
    try {
      const m = message('result = 1');
      const x = await broken.start(m, never);
      expect(x.first).toEqual({
        type: 'failed',
        kind: 'runtime',
        message: "The script's process stopped.",
      });
      expect(unexpected).toContainEqual([m.runId, 'ThreadBroke']);
      await x.cancel();
    } finally {
      await broken.close();
    }
  });
});
