// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The engine on the real Monty: steps, host answers, errors and results as the protocol has them.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { afterAll, beforeAll, describe, expect, it } from 'vite-plus/test';
import { Engine, JSONBudget, NoFreeWorker, TooManyDigits } from './engine.ts';
import type { Execution } from './engine.ts';
import type { Limits, StartRun, Step } from './protocol.ts';

const testdata = new URL('../../modules/codemode/domain/typegen/testdata/', import.meta.url);
const paging = readFileSync(fileURLToPath(new URL('paging.golden.pyi', testdata)), 'utf8');
const pagingNames = ['gitea_list_pull_requests', 'gitea_list_pull_requests_all'];

// Stubs that let a script do what the generated ones forbid, to reach the engine's own checks.
const loose = 'from typing import Any\ndef anything(*args: Any, **kwargs: Any) -> Any: ...\n';

const defaults: Limits = {
  cpuMs: 10000,
  memoryBytes: 64 << 20,
  idleMs: 130000,
  resultBytes: 24000,
};

function message(
  script: string,
  o: { stubs?: string; functions?: string[]; limits?: Partial<Limits> } = {},
): StartRun {
  return {
    protocol: 1,
    runId: '00000000-0000-4000-8000-000000000000',
    script,
    stubs: o.stubs ?? paging,
    functions: o.functions ?? pagingNames,
    limits: { ...defaults, ...o.limits },
  };
}

let engine: Engine;
beforeAll(async () => {
  engine = await Engine.create({ workers: 2 });
});
afterAll(async () => {
  await engine.close();
});

// Runs a script that calls no host function and returns its only step.
async function run(script: string, o?: Parameters<typeof message>[1]): Promise<Step> {
  const x = await engine.start(message(script, o));
  try {
    return x.first;
  } finally {
    await x.cancel();
  }
}

// The message of a failed step.
function messageOf(step: Step): string {
  if (step.type !== 'failed') {
    throw new Error(`expected a failure, got ${JSON.stringify(step)}`);
  }
  return step.message;
}

const list = 'gitea_list_pull_requests(owner="a", repo="b")';

describe('steps', () => {
  it('ends with the result', async () => {
    expect(await run('result = 1+1')).toEqual({ type: 'done', result: 2 });
  });

  it('pauses at a host call and goes on with its value', async () => {
    const x = await engine.start(message(`result = ${list}`));
    expect(x.first).toEqual({
      type: 'call',
      seq: 1,
      function: 'gitea_list_pull_requests',
      arguments: { owner: 'a', repo: 'b' },
      line: 1,
    });
    expect(await x.resume(1, { ok: true, value: [] })).toEqual({ type: 'done', result: [] });
  });

  it('numbers the calls and finds their lines by UTF-8 offset', async () => {
    const code = `s = "é€😀"\nn = len(${list})\nresult = n + len(gitea_list_pull_requests_all(owner="c", repo="d"))`;
    const x = await engine.start(message(code));
    expect(x.first).toMatchObject({ type: 'call', seq: 1, line: 2 });
    expect(await x.resume(1, { ok: true, value: [{ number: 1, title: 't' }] })).toMatchObject({
      type: 'call',
      seq: 2,
      function: 'gitea_list_pull_requests_all',
      arguments: { owner: 'c', repo: 'd' },
      line: 3,
    });
    expect(await x.resume(2, { ok: true, value: [] })).toEqual({ type: 'done', result: 1 });
  });

  it('refuses a resume for a call that is not waiting', async () => {
    const x = await engine.start(message(`result = ${list}`));
    await expect(x.resume(2, { ok: true, value: [] })).rejects.toThrow();
    await x.cancel();
    await expect(x.resume(1, { ok: true, value: [] })).rejects.toThrow();
  });

  it('answers a name the script may not call with NameError', async () => {
    const step = await run(`result = ${list}`, { functions: ['gitea_list_pull_requests_all'] });
    expect(step).toMatchObject({ type: 'failed', kind: 'runtime', line: 1 });
    expect(messageOf(step)).toMatch(/^NameError: /);
  });
});

// failedCase is the failure of a run whose tool call failed with 'upstream said no'.
const failedCase = (kind: 'tool' | 'runtime', line: number) =>
  kind === 'tool'
    ? { type: 'failed', kind, message: 'upstream said no', line }
    : { type: 'failed', kind, message: 'RuntimeError: upstream said no', line };

describe('host failures', () => {
  // Probe: how Monty raises a JS error in the sandbox. FunctionSnapshot.resumeError maps the error's
  // name to the Python class of that name when Python has one, else to RuntimeError: a plain Error
  // becomes RuntimeError(message), a JS TypeError becomes TypeError(message).
  it('an Error reaches the script as RuntimeError and a TypeError as TypeError', async () => {
    const code = `try:\n    ${list}\n    result = "none"\nexcept RuntimeError as e:\n    result = "RuntimeError: " + str(e)`;
    const x = await engine.start(message(code));
    expect(await x.resume(1, { ok: false, message: 'boom' })).toEqual({
      type: 'done',
      result: 'RuntimeError: boom',
    });
    const step = await run(
      'try:\n    anything(1)\n    result = "none"\nexcept TypeError as e:\n    result = "TypeError"',
      {
        stubs: loose,
        functions: ['anything'],
      },
    );
    expect(step).toEqual({ type: 'done', result: 'TypeError' });
  });

  it('an error the script does not catch ends the run as a tool failure', async () => {
    const x = await engine.start(message(`a = 1\nresult = ${list}`));
    expect(await x.resume(1, { ok: false, message: 'upstream said no' })).toEqual({
      type: 'failed',
      kind: 'tool',
      message: 'upstream said no',
      line: 2,
    });
  });

  it('an error the script catches lets it finish', async () => {
    const code = `try:\n    result = ${list}\nexcept RuntimeError as e:\n    result = str(e)`;
    const x = await engine.start(message(code));
    expect(await x.resume(1, { ok: false, message: 'upstream said no' })).toEqual({
      type: 'done',
      result: 'upstream said no',
    });
  });

  // Only the error a failed answer raised is a tool failure (design 8: the uncaught error is the
  // one the last resume carried). One the script raises itself after catching it is its own,
  // whatever its class or message.
  it.each([
    ['raise ValueError(str(e))', 'ValueError: upstream said no'],
    ['raise ValueError("upstream said no")', 'ValueError: upstream said no'],
    ['raise RuntimeError(str(e))', 'RuntimeError: upstream said no'],
    ['raise RuntimeError("upstream said no") from e', 'RuntimeError: upstream said no'],
    ['raise RuntimeError(str(e)) from None', 'RuntimeError: upstream said no'],
    ['x = 1; raise RuntimeError(str(e))', 'RuntimeError: upstream said no'],
    ['x = "é😀"; raise RuntimeError(str(e))', 'RuntimeError: upstream said no'],
  ])('`%s` after a tool failure is a runtime failure', async (raise, text) => {
    const code = `try:\n    ${list}\nexcept RuntimeError as e:\n    ${raise}\nresult = 1`;
    const x = await engine.start(message(code));
    expect(await x.resume(1, { ok: false, message: 'upstream said no' })).toEqual({
      type: 'failed',
      kind: 'runtime',
      message: text,
      line: 4,
    });
  });

  // Monty reports a bare raise at its except clause.
  it.each([
    ['raise', 5],
    ['raise e', 6],
    ['g()', 6],
  ])('a tool failure ended by `%s` is a tool failure', async (raise, line) => {
    const code = `def g():\n    return ${list}\ntry:\n    ${list}\nexcept RuntimeError as e:\n    ${raise}\nresult = 1`;
    const x = await engine.start(message(code));
    let step = await x.resume(1, { ok: false, message: 'upstream said no' });
    if (step.type === 'call') {
      step = await x.resume(2, { ok: false, message: 'upstream said no' });
    }
    expect(step).toEqual({ type: 'failed', kind: 'tool', message: 'upstream said no', line });
  });

  // The class goes by the source of the innermost frame (Monty keeps no chain of causes).
  it.each([
    // The failed call is inside the raise's argument: its error never reached the raise.
    [
      'a tool call in the argument of a raise',
      `def f():\n    return ${list}\nraise ValueError(f())\nresult = 1`,
      failedCase('tool', 2),
    ],
    [
      'a tool call in the argument of a raise, directly',
      `raise ValueError(${list})\nresult = 1`,
      failedCase('tool', 1),
    ],
    [
      'a string with " raise " before the call',
      `result = [" raise ", ${list}]`,
      failedCase('tool', 1),
    ],
    [
      'a comment ending in raise above the call',
      `# then raise\nresult = ${list}`,
      failedCase('tool', 2),
    ],
    [
      'a raise over two lines',
      `try:\n    ${list}\nexcept RuntimeError as e:\n    raise RuntimeError(\n        str(e))\nresult = 1`,
      failedCase('runtime', 4),
    ],
    [
      'a raise continued on the next line',
      `try:\n    ${list}\nexcept RuntimeError as e:\n    raise (\n        RuntimeError(str(e)))\nresult = 1`,
      failedCase('runtime', 5),
    ],
    [
      'the caught error raised again with from None',
      `try:\n    ${list}\nexcept RuntimeError as e:\n    raise e from None\nresult = 1`,
      failedCase('tool', 4),
    ],
    // Known misclassification: an error made earlier and raised by name reads as the caught one
    // raised again.
    [
      'a new error raised by name',
      `try:\n    ${list}\nexcept RuntimeError as e:\n    err = RuntimeError(str(e)); raise err\nresult = 1`,
      failedCase('tool', 4),
    ],
  ])('%s', async (_, code, want) => {
    const x = await engine.start(message(code));
    let step = await x.resume(1, { ok: false, message: 'upstream said no' });
    if (step.type === 'call') {
      step = await x.resume(2, { ok: false, message: 'upstream said no' });
    }
    expect(step).toEqual(want);
  });

  it('a RuntimeError the script raises itself is a runtime failure', async () => {
    const step = await run('raise RuntimeError("mine")');
    expect(step).toEqual({
      type: 'failed',
      kind: 'runtime',
      message: 'RuntimeError: mine',
      line: 1,
    });
  });
});

describe('arguments that do not reach the host', () => {
  const o = { stubs: loose, functions: ['anything'] };

  it('positional arguments raise TypeError in the script', async () => {
    const step = await run('result = anything(1)', o);
    expect(step).toMatchObject({ type: 'failed', kind: 'runtime', line: 1 });
    expect(messageOf(step)).toMatch(/^TypeError: .*keyword/);
  });

  it('a value that is not JSON raises TypeError in the script', async () => {
    const step = await run('result = anything(x={1, 2})', o);
    expect(step).toMatchObject({ type: 'failed', kind: 'runtime' });
    expect(messageOf(step)).toBe('TypeError: anything() argument x is not JSON: set');
  });

  it('a tuple and a big integer go as JSON', async () => {
    const x = await engine.start(message('result = anything(t=(1, 2), n=9007199254740993)', o));
    expect(JSON.stringify(x.first)).toBe(
      '{"type":"call","seq":1,"function":"anything","arguments":{"t":[1,2],"n":9007199254740993},"line":1}',
    );
    await x.cancel();
  });
});

describe('scripts refused before they run', () => {
  it('a syntax error', async () => {
    const step = await run('a = 1\nif a\n    result = 2');
    expect(step).toMatchObject({ type: 'failed', kind: 'syntax', line: 2 });
    expect(messageOf(step)).toMatch(/^main\.py:2:\d+: /);
  });

  it('a syntax error at the end points into the script', async () => {
    expect(await run(`x = ${list}\nresult = (1 +`)).toMatchObject({
      type: 'failed',
      kind: 'syntax',
      line: 2,
    });
  });

  it('a type error', async () => {
    const step = await run(`prs = ${list}\nresult = [p["merged_by_login"] for p in prs]`);
    expect(step).toMatchObject({ type: 'failed', kind: 'type', line: 2 });
    expect(messageOf(step)).toMatch(/^main\.py:2:\d+: .*merged_by_login/);
  });

  it('no result', async () => {
    expect(await run('x = 1')).toEqual({
      type: 'failed',
      kind: 'runtime',
      message: 'The script must assign its answer to result.',
    });
  });

  it('no result on a path the checker cannot see', async () => {
    expect(await run('x = 1\nif x > 1:\n    result = 2')).toEqual({
      type: 'failed',
      kind: 'runtime',
      message: 'The script must assign its answer to result.',
    });
  });
});

describe('limits', () => {
  it('cpu time', async () => {
    const t0 = Date.now();
    const step = await run('while True:\n    pass', { limits: { cpuMs: 300 } });
    expect(Date.now() - t0).toBeLessThan(2000);
    expect(step).toMatchObject({ type: 'failed', kind: 'limit', limit: 'cpu_time' });
  });

  it('cpu time is not spent while the host answers', async () => {
    const x = await engine.start(message(`result = ${list}`, { limits: { cpuMs: 300 } }));
    await new Promise((r) => setTimeout(r, 500));
    expect(await x.resume(1, { ok: true, value: [] })).toEqual({ type: 'done', result: [] });
  });

  it('memory', async () => {
    const step = await run('x = []\nwhile True:\n    x.append("a" * 1000000)', {
      limits: { memoryBytes: 16 << 20 },
    });
    expect(step).toMatchObject({ type: 'failed', kind: 'limit', limit: 'memory' });
  });

  it('deep recursion is a runtime error', async () => {
    const step = await run('def f(n):\n    return 0 if n == 0 else f(n - 1)\nresult = f(10000)');
    expect(step).toMatchObject({ type: 'failed', kind: 'runtime', line: 2 });
    expect(messageOf(step)).toMatch(/^RecursionError: /);
  });

  it('result size', async () => {
    expect(await run('result = "x" * 30000')).toMatchObject({
      type: 'failed',
      kind: 'limit',
      limit: 'result_size',
    });
  });

  it('a long message is cut to 2000 characters', async () => {
    const step = await run('raise ValueError("é" * 5000)');
    expect(Array.from(messageOf(step))).toHaveLength(2000);
  });
});

describe('results as JSON', () => {
  it('a tuple is an array', async () => {
    expect(await run('result = (1, 2)')).toEqual({ type: 'done', result: [1, 2] });
  });

  it('a dict with string keys is an object', async () => {
    expect(await run('result = {"a": (1, None), "__proto__": True}')).toEqual({
      type: 'done',
      result: JSON.parse('{"a":[1,null],"__proto__":true}'),
    });
  });

  it('a big integer keeps its digits', async () => {
    const step = await run('result = 9007199254740993');
    expect(JSON.stringify(step)).toBe('{"type":"done","result":9007199254740993}');
  });

  it.each([
    ['{1, 2}', 'set'],
    ['b"ab"', 'bytes'],
    ['float("nan")', 'float'],
    ['float("inf")', 'float'],
    ['{1: 2}', 'dict with int keys'],
    ['1j', 'complex'],
  ])('%s is not JSON', async (value, type) => {
    expect(await run(`result = ${value}`)).toEqual({
      type: 'failed',
      kind: 'runtime',
      message: `result is not JSON: ${type}`,
    });
  });
});

// A list of one 1 MB string n times: 1 MB in the sandbox, n MB as JSON.
const big = (n: number) => `a = ["a" * 1000000] * ${n}\n`;

// Runs a script that must end at once, without building its whole value in the runner.
async function bounded(code: string, opts?: Parameters<typeof message>[1]): Promise<Step> {
  const rss = process.memoryUsage().rss;
  const t0 = Date.now();
  const step = await run(code, opts);
  expect(Date.now() - t0).toBeLessThan(2000);
  // Unbounded, the 1 MB string 200 times took 719 MB; 600 times did not fit at all.
  expect(process.memoryUsage().rss - rss).toBeLessThan(256 << 20);
  return step;
}

describe('values too large to convert', () => {
  const o = { stubs: loose, functions: ['anything'] };
  const doubled = 'a = [1]\nfor _ in range(60):\n    a = [a, a]\n';

  it.each([
    ['a shared list doubled 60 times', doubled],
    ['one 1 MB string 200 times', big(200)],
    ['one 1 MB string 600 times', big(600)],
  ])('as the result: %s', async (_name, code) => {
    expect(await bounded(`${code}result = a`)).toMatchObject({
      type: 'failed',
      kind: 'limit',
      limit: 'result_size',
    });
  });

  it.each([
    ['a shared list doubled 60 times', doubled],
    ['one 1 MB string 200 times', big(200)],
    ['one 1 MB string 600 times', big(600)],
  ])('as an argument: %s', async (_name, code) => {
    const script = `${code}try:\n    anything(x=a)\n    result = "sent"\nexcept TypeError as e:\n    result = str(e)`;
    expect(await bounded(script, o)).toEqual({
      type: 'done',
      result: 'arguments of anything are larger than 2 MiB',
    });
  });

  // Writing a huge integer in decimal takes time that grows faster than its size (1.5 s for
  // 2**20000000) on the runner's main thread, which serves every run: no integer of more than
  // 4300 digits is written, whatever the budget.
  it.each([
    ['2**20000', 2n ** 20000n],
    ['-(2**20000)', -(2n ** 20000n)],
    ['10**4300', 10n ** 4300n],
    ['-(10**4300)', -(10n ** 4300n)],
    ['2**20000000', 2n ** 20000000n],
  ])('%s is refused before it is written', (_name, n) => {
    const t0 = performance.now();
    expect(() => new JSONBudget(4 << 20).convert(n)).toThrow(TooManyDigits);
    expect(performance.now() - t0).toBeLessThan(100);
  });

  it.each([
    ['10**4299', 10n ** 4299n],
    ['-(10**4300 - 1)', -(10n ** 4300n - 1n)],
  ])('%s is kept', (_name, n) => {
    const t0 = performance.now();
    expect(JSON.stringify(new JSONBudget(4 << 20).convert(n))).toBe(n.toString());
    expect(performance.now() - t0).toBeLessThan(100);
  });

  it.each([
    ['2**20000', '2**20000'],
    ['-(2**20000)', '-(2**20000)'],
    ['10**4300', '10**4300'],
  ])('%s as the result is a runtime failure', async (_name, value) => {
    const t0 = performance.now();
    expect(await run(`result = ${value}`)).toEqual({
      type: 'failed',
      kind: 'runtime',
      message: 'integer has more than 4300 digits',
    });
    expect(performance.now() - t0).toBeLessThan(100);
  });

  it('10**4299 as the result keeps its digits', async () => {
    const step = await run('result = 10**4299');
    expect(JSON.stringify(step)).toBe(`{"type":"done","result":1${'0'.repeat(4299)}}`);
  });

  it('an argument refused 500 times does not hold the runner up', async () => {
    const script =
      'n = 0\nfor _ in range(500):\n    try:\n        anything(x=[2**20000])\n    except TypeError as e:\n        m = str(e)\n        n += 1\nresult = [n, m]';
    const t0 = performance.now();
    expect(await run(script, o)).toEqual({
      type: 'done',
      result: [500, 'arguments of anything contain an integer with more than 4300 digits'],
    });
    expect(performance.now() - t0).toBeLessThan(2000);
  });

  // Monty itself hands such an integer over slowly (seconds, on this thread): the run still ends
  // with the right failure.
  it('an integer of six million digits as the result', async () => {
    expect(await run('result = 2**20000000')).toEqual({
      type: 'failed',
      kind: 'runtime',
      message: 'integer has more than 4300 digits',
    });
  }, 30000);

  it('arguments up to 2 MiB go to the host', async () => {
    const x = await engine.start(message('result = anything(x="a" * 2000000)', o));
    expect(x.first).toMatchObject({ type: 'call', seq: 1 });
    await x.cancel();
  });
});

describe('tool answers', () => {
  const loosely = { stubs: loose, functions: ['anything'] };
  // Objects shaped as Monty's markers of Python values.
  const markerKey = '__monty_type__';
  const markers: [string, Record<string, string>][] = [
    ['Exception', { excType: 'ValueError', message: 'm' }],
    ['BuiltinFunction', { name: 'len' }],
    ['NoSuchMarker', {}],
  ];

  it.each(markers)('an object marked %s stays a dict', async (name, fields) => {
    const marker = { [markerKey]: name, ...fields };
    const code = [
      'x = anything()',
      'y = x[0]["inner"]',
      'result = [type(x[0]) is dict, x[0]["__monty_type__"], type(y) is dict, y["__monty_type__"]]',
    ].join('\n');
    const x = await engine.start(message(code, loosely));
    expect(await x.resume(1, { ok: true, value: [{ ...marker, inner: marker }] })).toEqual({
      type: 'done',
      result: [true, name, true, name],
    });
  });

  it.each(markers)('a top-level object marked %s stays a dict', async (name, fields) => {
    const marker = { [markerKey]: name, ...fields };
    const code = 'x = anything()\nresult = [type(x) is dict, x["__monty_type__"]]';
    const x = await engine.start(message(code, loosely));
    expect(await x.resume(1, { ok: true, value: marker })).toEqual({
      type: 'done',
      result: [true, name],
    });
  });
});

describe('workers', () => {
  it('cancel twice is fine and frees the worker', async () => {
    const one = await Engine.create({ workers: 1 });
    try {
      const x: Execution = await one.start(message(`result = ${list}`));
      await x.cancel();
      await x.cancel();
      const y = await one.start(message('result = 3'));
      expect(y.first).toEqual({ type: 'done', result: 3 });
      await y.cancel();
    } finally {
      await one.close();
    }
  });

  it('a start with every worker in use gives up with NoFreeWorker', async () => {
    const one = await Engine.create({ workers: 1 });
    try {
      const x = await one.start(message(`result = ${list}`));
      const t0 = Date.now();
      await expect(one.start(message('result = 3'))).rejects.toThrow(NoFreeWorker);
      expect(Date.now() - t0).toBeLessThan(3000);
      await x.cancel();
      const y = await one.start(message('result = 3'));
      expect(y.first).toEqual({ type: 'done', result: 3 });
    } finally {
      await one.close();
    }
  });
});
