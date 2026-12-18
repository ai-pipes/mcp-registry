// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The protocol schema, its generated types and parsers, and the generated copy of the licence keys.
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vite-plus/test';
import { generate, renderLicenceKeys } from '../scripts/protocol-gen.ts';
import {
  aBoolean,
  aRecord,
  aString,
  anArray,
  anInteger,
  anObject,
  anyJSON,
  isJSON,
  literal,
  notRequired,
  union,
} from '../scripts/protocol-runtime.ts';
import { gracePeriodMs, issuerKeys } from '../src/licence-keys.ts';
import { parseResume, parseStartRun, parseStep } from '../src/protocol.ts';

const read = (path: string): string => readFileSync(new URL(path, import.meta.url), 'utf8');

describe('generated files', () => {
  it('generated files are up to date', () => {
    const out = generate(read('../protocol.schema.json'));
    expect(out.ts).toBe(read('../src/protocol.ts'));
    expect(out.go).toBe(read('../../modules/codemode/infra/runner/protocol_gen.go'));
  });

  it('the licence keys file is as the generator writes it', () => {
    expect(renderLicenceKeys({ keys: { ...issuerKeys }, gracePeriodMs })).toBe(
      read('../src/licence-keys.ts'),
    );
    expect(gracePeriodMs).toBe(14 * 24 * 60 * 60 * 1000);
  });

  it('refuses a schema keyword it does not know', () => {
    const schema = JSON.stringify({
      $defs: { A: { description: 'is a.', type: 'string', minLength: 1 } },
    });
    expect(() => generate(schema)).toThrow(/minLength/);
  });

  it('refuses a type it does not know', () => {
    const schema = JSON.stringify({ $defs: { A: { description: 'is a.', type: 'number' } } });
    expect(() => generate(schema)).toThrow(/number/);
  });
});

// The checks protocol-gen.ts copies into src/protocol.ts, tested where they are written.
describe('protocol runtime', () => {
  it('names where a value breaks the schema, never the value', () => {
    const check = anObject({
      n: anInteger({ minimum: 1, maximum: 3 }),
      s: notRequired(aString({ maxLength: 2, pattern: '^[a-z😀]*$' })),
      list: notRequired(anArray(aBoolean, { maxItems: 1 })),
      map: notRequired(aRecord(literal('a', 'b'))),
    });
    expect(check({ n: 2 }, '')).toBeUndefined();
    expect(check({ n: 2, s: '😀😀', list: [true], map: { 'x/y~': 'a' } }, '')).toBeUndefined();
    expect(check({}, '')).toBe('/n: missing');
    expect(check({ n: 4 }, '')).toBe('/n: expected an integer from 1 to 3');
    expect(check({ n: 1, s: 'abc' }, '')).toBe(
      '/s: expected a string of at most 2 characters matching ^[a-z😀]*$',
    );
    expect(check({ n: 1, list: [true, false] }, '')).toBe(
      '/list: expected an array of at most 1 items',
    );
    expect(check({ n: 1, map: { 'x/y~': 'c' } }, '')).toBe('/map/x~1y~0: expected one of "a", "b"');
    expect(check({ n: 1, other: 1 }, '')).toBe('/other: not allowed');
    expect(check([], '')).toBe('(root): expected an object');
  });

  it('picks the variant of a union by its tag', () => {
    const check = union('type', {
      a: anObject({ type: literal('a') }),
      b: anObject({ type: literal('b'), v: anyJSON }),
    });
    expect(check({ type: 'b', v: [1, { x: null }] }, '')).toBeUndefined();
    expect(check({ type: 'c' }, '')).toBe('/type: expected one of a, b');
    expect(check({ type: 'b', v: Number.NaN }, '')).toBe('/v: expected a JSON value');
  });

  it('takes as JSON only what JSON.parse returns', () => {
    const cycle: unknown[] = [];
    cycle.push(cycle);
    expect(isJSON(JSON.parse('{"a":[1,"s",true,null,{}]}'))).toBe(true);
    expect(isJSON(Object.create(null))).toBe(true);
    for (const x of [cycle, new Date(), undefined, Infinity, 1n, () => {}]) {
      expect(isJSON(x)).toBe(false);
    }
  });
});

// The example of design section 8, with the limits of section 9.
const start = {
  protocol: 1,
  runId: '0b7e8f3a-4c2d-4e6f-9a1b-2c3d4e5f6a7b',
  script: 'result = gitea_get_me()["login"]',
  stubs: 'def gitea_get_me() -> dict[str, str]: ...',
  functions: ['gitea_get_me'],
  limits: { cpuMs: 10000, memoryBytes: 64 << 20, idleMs: 130000, resultBytes: 24000 },
};

const issueOf = (r: object): string => {
  if ('issue' in r && typeof r.issue === 'string') {
    return r.issue;
  }
  throw new Error(`accepted: ${JSON.stringify(r)}`);
};

describe('parseStartRun', () => {
  it('accepts the example of the design', () => {
    expect(parseStartRun(start)).toEqual(start);
  });

  it.each([
    ['an extra field', { ...start, extra: 'secret-value' }, '/extra'],
    ['protocol 2', { ...start, protocol: 2 }, '/protocol'],
    ['a run id that is not a UUID', { ...start, runId: 'secret-value' }, '/runId'],
    ['a function name that is not an identifier', { ...start, functions: ['a-b'] }, '/functions/0'],
    ['cpuMs 0', { ...start, limits: { ...start.limits, cpuMs: 0 } }, '/limits/cpuMs'],
    ['a missing field', { ...start, script: undefined }, '/script'],
    ['a fraction', { ...start, limits: { ...start.limits, idleMs: 1.5 } }, '/limits/idleMs'],
    ['not an object', [start], '(root)'],
  ])('refuses %s, naming the place and not the value', (_name, message, pointer) => {
    const issue = issueOf(parseStartRun(JSON.parse(JSON.stringify(message))));
    expect(issue).toContain(pointer);
    expect(issue).not.toContain('secret-value');
    expect(issue).not.toContain('a-b');
  });

  it('refuses more than 1000 functions', () => {
    const functions = Array.from({ length: 1001 }, (_, i) => `f${i}`);
    expect(issueOf(parseStartRun({ ...start, functions }))).toContain('/functions');
  });

  it('refuses a value that is not JSON', () => {
    const r = parseStep({ type: 'done', result: { a: Number.NaN } });
    expect(issueOf(r)).toContain('/result');
  });
});

describe('parseResume', () => {
  it('accepts both outcomes', () => {
    const ok = { seq: 1, outcome: { ok: true, value: { items: [1, 'a', null, false] } } };
    const failed = { seq: 1000, outcome: { ok: false, message: 'not found' } };
    expect(parseResume(ok)).toEqual(ok);
    expect(parseResume(failed)).toEqual(failed);
  });

  it.each([
    ['seq 0', { seq: 0, outcome: { ok: false, message: 'x' } }, '/seq'],
    ['seq 1001', { seq: 1001, outcome: { ok: false, message: 'x' } }, '/seq'],
    ['a value on a failure', { seq: 1, outcome: { ok: false, value: 1 } }, '/outcome'],
    [
      'a long message',
      { seq: 1, outcome: { ok: false, message: 'é'.repeat(2001) } },
      '/outcome/message',
    ],
    ['no ok', { seq: 1, outcome: { value: 1 } }, '/outcome/ok'],
  ])('refuses %s', (_name, message, pointer) => {
    expect(issueOf(parseResume(message))).toContain(pointer);
  });

  it('counts a message in characters, not in UTF-16 units', () => {
    const message = '😀'.repeat(2000);
    expect(parseResume({ seq: 1, outcome: { ok: false, message } })).not.toHaveProperty('issue');
  });
});

describe('parseStep', () => {
  it.each([
    { type: 'call', seq: 1, function: 'gitea_get_me', arguments: {}, line: 1 },
    { type: 'call', seq: 2, function: 'f', arguments: { a: { b: [1] } }, line: 3 },
    { type: 'done', result: null },
    { type: 'failed', kind: 'syntax', message: 'invalid syntax', line: 2 },
    { type: 'failed', kind: 'limit', message: 'too long', limit: 'cpu_time' },
  ])('accepts %j', (step) => {
    expect(parseStep(step)).toEqual(step);
  });

  it.each([
    ['a call without seq', { type: 'call' }, '/seq'],
    ['an unknown type', { type: 'paused' }, '/type'],
    ['an unknown kind', { type: 'failed', kind: 'contract', message: 'x' }, '/kind'],
    ['an unknown limit', { type: 'failed', kind: 'limit', message: 'x', limit: 'x' }, '/limit'],
    ['a done without result', { type: 'done' }, '/result'],
  ])('refuses %s', (_name, step, pointer) => {
    expect(issueOf(parseStep(step))).toContain(pointer);
  });
});
