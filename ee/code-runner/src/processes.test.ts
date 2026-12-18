// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Runs in processes of their own: one process per run, deadlines that end the process and its
// Monty worker, slots held until a process has exited, and hosts that refuse foreign messages.
import { fork } from 'node:child_process';
import type { ChildProcess } from 'node:child_process';
import { mkdtempSync, readFileSync, readdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterAll, beforeAll, describe, expect, it } from 'vite-plus/test';
import { NoFreeWorker } from './engine.ts';
import type { Limits, StartRun } from './protocol.ts';
import { ProcessRun, Processes } from './processes.ts';
import { Runs } from './runs.ts';
import { liveHosts, pidDirectory } from '../test/pids.ts';

const stubs = 'from typing import Any\ndef f(**kwargs: Any) -> Any: ...\n';
const defaults: Limits = {
  cpuMs: 10000,
  memoryBytes: 64 << 20,
  idleMs: 130000,
  resultBytes: 24000,
};
let n = 0;

function message(script: string, limits: Partial<Limits> = {}): StartRun {
  n++;
  return {
    protocol: 1,
    runId: `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`,
    script,
    stubs,
    functions: ['f'],
    limits: { ...defaults, ...limits },
  };
}

const host = (name: string) => new URL(`../test/hosts/${name}.ts`, import.meta.url);
const never = new AbortController().signal;

// alive reports whether a process with pid exists.
function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

// groupAlive reports whether any process of the group led by pid exists.
function groupAlive(pid: number): boolean {
  try {
    process.kill(-pid, 0);
    return true;
  } catch {
    return false;
  }
}

// within waits up to ms for f to hold, looking every 20 ms.
async function within(ms: number, f: () => boolean): Promise<boolean> {
  if (f() || ms <= 0) {
    return f();
  }
  await new Promise((resolve) => setTimeout(resolve, 20));
  return within(ms - 20, f);
}

let processes: Processes;
const unexpected: [string, string][] = [];
beforeAll(async () => {
  processes = await Processes.create({ onUnexpected: (id, cls) => unexpected.push([id, cls]) });
});
afterAll(async () => {
  await processes.close();
});

describe('steps', () => {
  it('a run goes from its start through a call to its result', async () => {
    const x = await processes.start(message('result = f(x=1) + 1'), never);
    expect(x.first).toEqual({ type: 'call', seq: 1, function: 'f', arguments: { x: 1 }, line: 1 });
    expect(await x.resume(1, { ok: true, value: 41 })).toEqual({ type: 'done', result: 42 });
    await x.cancel();
    expect(alive(x.pid)).toBe(false);
  });

  it('integers past 2^53 cross the process exactly both ways', async () => {
    const x = await processes.start(message('result = [f(), 2**60]'), never);
    const step = await x.resume(1, { ok: true, value: 9007199254740993n });
    expect(JSON.stringify(step)).toBe(
      '{"type":"done","result":[9007199254740993,1152921504606846976]}',
    );
    await x.cancel();
  });

  it('starts at once, while the spare is not ready, each get a process of their own', async () => {
    const fresh = await Processes.create();
    try {
      // The first start takes the spare; the others find the next one still starting.
      const runs = await Promise.all(
        [1, 2, 3, 4].map((i) => fresh.start(message(`result = ${i} * 10`), never)),
      );
      expect(runs.map((x) => x.first)).toEqual(
        [10, 20, 30, 40].map((r) => ({ type: 'done', result: r })),
      );
      expect(new Set(runs.map((x) => x.pid)).size).toBe(4);
      await Promise.all(runs.map((x) => x.cancel()));
    } finally {
      await fresh.close();
    }
  }, 20000);
});

// Monty hands a huge integer over on the thread that holds the session, for seconds, and no
// signal short of SIGKILL interrupts it.
describe('a run past its deadline', () => {
  it.each([
    ['as its result', 'result = 2**60000000'],
    ['as a call argument', 'f(x=2**60000000)\nresult = 1'],
  ])(
    '%s: ends at its deadline with its processes, and another run goes on',
    async (_n, script) => {
      const t0 = Date.now();
      const stalled = processes.start(message(script, { cpuMs: 500 }), never);
      await new Promise((resolve) => setTimeout(resolve, 300));
      const t1 = Date.now();
      const quick = await processes.start(message('result = 1'), never);
      expect(quick.first).toEqual({ type: 'done', result: 1 });
      expect(Date.now() - t1).toBeLessThan(500);
      await quick.cancel();
      const x = await stalled;
      expect(x.first).toMatchObject({ type: 'failed', kind: 'limit', limit: 'cpu_time' });
      const ended = Date.now();
      expect(ended - t0).toBeLessThan(500 + 2000 + 1000);
      // The host and its Monty worker are gone within 1 s: nothing burns CPU afterwards.
      expect(await within(1000, () => !groupAlive(x.pid))).toBe(true);
      await x.cancel();
    },
    20000,
  );
});

describe('ending a run', () => {
  it('aborting ends a step at once, and its processes', async () => {
    const abort = new AbortController();
    const x = await processes.start(message('result = f()'), abort.signal);
    const resumed = x.resume(1, { ok: true, value: 'a' });
    abort.abort();
    expect(await resumed).toMatchObject({ type: 'failed' });
    await x.cancel();
    expect(groupAlive(x.pid)).toBe(false);
  });

  it('a run holds its slot until its process has exited', async () => {
    const stuck = await Processes.create({ entry: host('stuck') });
    try {
      const runs = new Runs(stuck, { workers: 1 });
      const m = message('result = f()');
      expect(await runs.start(m)).toMatchObject({ type: 'call' });
      const cancelled = runs.cancel(m.runId);
      await new Promise((resolve) => setTimeout(resolve, 500));
      // The host does not close: until it is killed, it holds the slot.
      expect(runs.busy).toBe(1);
      expect(await runs.start(message('result = 1'))).toBe('busy');
      await cancelled;
      expect(runs.busy).toBe(0);
    } finally {
      await stuck.close();
    }
  }, 20000);

  it('kill ends every process at once', async () => {
    const own = await Processes.create();
    const x = await own.start(message('result = f()'), never);
    own.kill();
    expect(await within(1000, () => !groupAlive(x.pid))).toBe(true);
    await own.close();
  });
});

describe('hosts that fail', () => {
  it('a host that fails ends its run as stopped, with the error class reported', async () => {
    const broken = await Processes.create({
      entry: host('crash'),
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
      expect(unexpected).toContainEqual([m.runId, 'HostBroke']);
      await x.cancel();
    } finally {
      await broken.close();
    }
  });

  it('a host with no free Monty worker gives NoFreeWorker, so the start is a 429', async () => {
    const busy = await Processes.create({ entry: host('busy') });
    try {
      await expect(busy.start(message('result = 1'), never)).rejects.toThrow(NoFreeWorker);
      const runs = new Runs(busy, { workers: 2 });
      expect(await runs.start(message('result = 1'))).toBe('busy');
      expect(runs.busy).toBe(0);
    } finally {
      await busy.close();
    }
  });
});

// ready forks a bare run host and waits until it is ready.
async function ready(): Promise<ChildProcess> {
  const child = fork(fileURLToPath(new URL('./host.ts', import.meta.url)), [], {
    serialization: 'advanced',
    stdio: ['ignore', 'ignore', 'ignore', 'ipc'],
  });
  await new Promise((resolve) => child.once('message', resolve));
  return child;
}

const exitCode = (child: ChildProcess) =>
  new Promise<number | null>((resolve) => child.once('exit', (code) => resolve(code)));

// The OOM killer of a container that runs out of memory takes a run host or its worker first;
// a spare host can die so after it got ready.
describe('a spare host that died', () => {
  it('is replaced: the next run gets a live host, not its deadline', async () => {
    const pids = pidDirectory();
    const own = await Processes.create({ entry: host('recorded'), hostArgs: [pids] });
    try {
      const [spare] = liveHosts(pids);
      expect(spare).toBeDefined();
      process.kill(spare ?? 0, 'SIGKILL');
      expect(await within(1000, () => !alive(spare ?? 0))).toBe(true);
      const t0 = Date.now();
      const x = await own.start(message('result = 1', { cpuMs: 1000 }), never);
      expect(x.first).toEqual({ type: 'done', result: 1 });
      expect(x.pid).not.toBe(spare);
      expect(Date.now() - t0).toBeLessThan(1000);
      await x.cancel();
    } finally {
      await own.close();
    }
  }, 20000);

  it('a host that lost its channel but runs on is killed before it is replaced', async () => {
    const pids = pidDirectory();
    const own = await Processes.create({
      entry: host('recorded'),
      hostArgs: [pids, fileURLToPath(host('disconnects'))],
    });
    try {
      const [spare] = liveHosts(pids);
      expect(spare).toBeDefined();
      // Let the runner hear of the dropped channel.
      await new Promise((resolve) => setTimeout(resolve, 200));
      const x = await own.start(message('result = 1'), never);
      expect(x.pid).not.toBe(spare);
      expect(await within(1000, () => !alive(spare ?? 0))).toBe(true);
      await x.cancel();
    } finally {
      await own.close();
    }
  }, 20000);

  it('a run on a host that has died ends as stopped at once', async () => {
    const child = await ready();
    const gone = exitCode(child);
    child.kill('SIGKILL');
    await gone;
    const m = message('result = 1', { cpuMs: 60000 });
    const seen: [string, string][] = [];
    const x = new ProcessRun(child, m, never, (id, cls) => seen.push([id, cls]));
    await x.begin(m);
    expect(x.first).toEqual({
      type: 'failed',
      kind: 'runtime',
      message: "The script's process stopped.",
    });
    expect(seen).toEqual([[m.runId, 'HostExit']]);
    await x.cancel();
  });

  it.skipIf(process.platform !== 'linux')(
    'every host is the first the OOM killer takes',
    async () => {
      const own = readFileSync('/proc/self/oom_score_adj', 'utf8').trim();
      const x = await processes.start(message('result = f()'), never);
      try {
        expect(readFileSync(`/proc/${String(x.pid)}/oom_score_adj`, 'utf8').trim()).toBe('1000');
        expect(readFileSync('/proc/self/oom_score_adj', 'utf8').trim()).toBe(own);
      } finally {
        await x.cancel();
      }
    },
  );
});

// Monty's Node addon starts a Tokio runtime with a worker thread per CPU unless
// TOKIO_WORKER_THREADS says otherwise: a host on a 64-CPU node would take over 70 tasks of the
// container's pids limit, which is sized per worker, not per CPU.
describe('the threads of a run host', () => {
  it.skipIf(process.platform !== 'linux')(
    'are one Tokio worker, whatever the CPU count',
    async () => {
      const x = await processes.start(message('result = f()'), never);
      try {
        const task = `/proc/${String(x.pid)}/task`;
        const names = readdirSync(task).map((t) =>
          readFileSync(`${task}/${t}/comm`, 'utf8').trim(),
        );
        expect(names.filter((name) => name === 'tokio-rt-worker')).toHaveLength(1);
      } finally {
        await x.cancel();
      }
    },
  );
});

describe('the environment of a run host', () => {
  it("holds PATH, one Tokio worker thread and nothing of the runner's own, the token least of all", async () => {
    const saved = { ...process.env };
    process.env['CODE_RUNNER_TOKEN'] = 'a-test-token-of-at-least-32-bytes!!';
    process.env['CODE_RUNNER_TOKEN_FILE'] = '/run/secrets/token';
    process.env['SOMETHING_ELSE'] = 'x';
    const own = await Processes.create({ entry: host('env') });
    try {
      const run = await own.start(message('result = 1'), never);
      expect(run.first.type).toBe('done');
      const result = run.first.type === 'done' ? run.first.result : undefined;
      // macOS adds __CF_USER_TEXT_ENCODING to every process it starts.
      const env = Object.fromEntries(
        Object.entries(result ?? {}).filter(([k]) => k !== '__CF_USER_TEXT_ENCODING'),
      );
      expect(env).toEqual({ PATH: process.env['PATH'], TOKIO_WORKER_THREADS: '1' });
      await run.cancel();
    } finally {
      await own.close();
      process.env = saved;
    }
  });
});

// A container out of processes starts no host: the run is refused as busy (a 429), within one
// readyMs of the start.
describe('no host to be had', () => {
  it('a spare that never gets ready is NoFreeWorker, without a second full wait', async () => {
    const marker = join(mkdtempSync(join(tmpdir(), 'ready-once-')), 'ready');
    const own = await Processes.create({
      entry: host('ready-once'),
      hostArgs: [marker],
      readyMs: 500,
    });
    try {
      const first = await own.start(message('result = 1'), never);
      expect(first.first).toEqual({ type: 'done', result: 1 });
      await first.cancel();
      const t0 = Date.now();
      await expect(own.start(message('result = 1'), never)).rejects.toThrow(NoFreeWorker);
      expect(Date.now() - t0).toBeLessThan(500 + 200);
    } finally {
      await own.close();
    }
  });

  it('a dead spare whose replacement never gets ready is NoFreeWorker within readyMs', async () => {
    const marker = join(mkdtempSync(join(tmpdir(), 'ready-once-')), 'ready');
    const pids = pidDirectory();
    const own = await Processes.create({
      entry: host('recorded'),
      hostArgs: [pids, fileURLToPath(host('ready-once')), marker],
      readyMs: 500,
    });
    try {
      for (const pid of liveHosts(pids)) {
        process.kill(pid, 'SIGKILL');
      }
      await new Promise((resolve) => setTimeout(resolve, 100));
      const t0 = Date.now();
      await expect(own.start(message('result = 1'), never)).rejects.toThrow(NoFreeWorker);
      expect(Date.now() - t0).toBeLessThan(500 + 200);
    } finally {
      await own.close();
    }
  });
});

describe('the run host', () => {
  it('refuses a second start', async () => {
    const child = await ready();
    const m = message('result = f()');
    child.send({ type: 'start', runId: m.runId, run: m });
    await new Promise((resolve) => child.once('message', resolve));
    const exited = exitCode(child);
    child.send({ type: 'start', runId: m.runId, run: m });
    expect(await exited).not.toBe(0);
  });

  it('refuses a message for another run', async () => {
    const child = await ready();
    const m = message('result = f()');
    child.send({ type: 'start', runId: m.runId, run: m });
    await new Promise((resolve) => child.once('message', resolve));
    const exited = exitCode(child);
    child.send({
      type: 'resume',
      runId: message('x').runId,
      seq: 1,
      outcome: { ok: true, value: 1 },
    });
    expect(await exited).not.toBe(0);
  });
});
