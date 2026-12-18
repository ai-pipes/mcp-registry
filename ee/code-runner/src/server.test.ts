// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The HTTP service on the real engine, on a free port: tokens, licences, bodies, the protocol,
// the load header, metrics and timeouts.
import { createPrivateKey, createPublicKey, sign } from 'node:crypto';
import { readFileSync } from 'node:fs';
import http from 'node:http';
import { connect } from 'node:net';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from 'vite-plus/test';
import { Engine } from './engine.ts';
import { checkLicence } from './licence.ts';
import { Metrics } from './metrics.ts';
import type { Log } from './metrics.ts';
import type { StartRun } from './protocol.ts';
import { Runs } from './runs.ts';
import { createServer } from './server.ts';

// The test pair of ee/platform/license: its seed is committed for tests only.
const seed = Buffer.from(
  readFileSync(
    new URL('../../platform/license/testdata/test-seed.b64', import.meta.url),
    'utf8',
  ).trim(),
  'base64',
);
const privateKey = createPrivateKey({
  key: Buffer.concat([Buffer.from('302e020100300506032b657004220420', 'hex'), seed]),
  format: 'der',
  type: 'pkcs8',
});
const publicRaw = createPublicKey(privateKey).export({ format: 'der', type: 'spki' }).subarray(12);
const keys = { test: publicRaw.toString('base64') };

const now = Date.parse('2027-06-01T00:00:00Z');
const day = 86_400_000;

interface Claims {
  v?: unknown;
  kid?: string;
  features?: string[];
  exp?: number;
  trial?: boolean;
}

// licence issues a key as the issuing tool does, signed by the test pair unless by is given.
function licence(c: Claims = {}, by = privateKey): string {
  const payload = Buffer.from(
    JSON.stringify({
      v: c.v ?? 1,
      kid: c.kid ?? 'test',
      customer: 'Acme Corp',
      seats: 5,
      features: c.features ?? ['scim', 'code_mode'],
      iat: new Date(now - 365 * day).toISOString(),
      exp: new Date(c.exp ?? now + 30 * day).toISOString(),
      trial: c.trial ?? false,
    }),
  ).toString('base64url');
  const signed = `mrl1.${payload}`;
  return `${signed}.${sign(null, Buffer.from(signed), by).toString('base64url')}`;
}

const token = 'a-test-token-of-at-least-32-bytes!!';
const stubs = 'from typing import Any\ndef f(**kwargs: Any) -> Any: ...\n';
let n = 0;

function start(code: string, idleMs = 130000): StartRun {
  n++;
  return {
    protocol: 1,
    runId: `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`,
    code,
    stubs,
    functions: ['f'],
    limits: { cpuMs: 10000, memoryBytes: 64 << 20, idleMs, resultBytes: 24000 },
  };
}

interface Answer {
  status: number;
  headers: http.IncomingHttpHeaders;
  text: string;
}

let engine: Engine;
let runs: Runs;
let server: http.Server;
let port: number;
let logs: string[];

function request(
  method: string,
  path: string,
  o: { body?: string | Buffer; auth?: boolean; licence?: string } = {},
): Promise<Answer> {
  const headers: Record<string, string> = {};
  if (o.auth !== false) {
    headers['Authorization'] = `Bearer ${token}`;
  }
  if (o.licence !== undefined) {
    headers['X-MCP-Registry-Licence'] = o.licence;
  }
  return new Promise((resolve, reject) => {
    const req = http.request({ host: '127.0.0.1', port, method, path, headers }, (res) => {
      const chunks: Buffer[] = [];
      res.on('data', (c: Buffer) => chunks.push(c));
      res.on('end', () => {
        resolve({
          status: res.statusCode ?? 0,
          headers: res.headers,
          text: Buffer.concat(chunks).toString(),
        });
      });
    });
    // A refused body may be cut off: the answer still counts.
    req.on('error', reject);
    req.end(o.body);
  });
}

const post = (body: unknown, lic = licence()) =>
  request('POST', '/v1/runs', { body: JSON.stringify(body), licence: lic });
const resume = (runId: string, body: unknown) =>
  request('POST', `/v1/runs/${runId}/resume`, { body: JSON.stringify(body) });

beforeAll(async () => {
  engine = await Engine.create({ workers: 2 });
});
afterAll(async () => {
  await engine.close();
});

async function listen(o: { headersTimeoutMs?: number } = {}): Promise<void> {
  logs = [];
  const log: Log = (e) => logs.push(JSON.stringify(e));
  const metrics = new Metrics(() => ({ busy: runs.busy, workers: runs.workers }));
  runs = new Runs(engine, {
    workers: 2,
    onEnd: (_id, kind, ms) => {
      metrics.ended(kind, ms / 1000);
    },
  });
  server = createServer({
    runs,
    token,
    metrics,
    health: { protocol: 1, engine: 'monty', engineVersion: '1.7.0' },
    keys,
    log,
    now: () => now,
    ...o,
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  if (address === null || typeof address === 'string') {
    throw new Error('not listening on a port');
  }
  port = address.port;
}

beforeEach(() => listen());
afterEach(async () => {
  await runs.drain(0);
  server.closeAllConnections();
  await new Promise((resolve) => server.close(resolve));
});

describe('licence keys', () => {
  it('the test key is good, and the built-in keys do not know it', () => {
    expect(checkLicence(licence(), new Date(now), keys)).toBe('ok');
    expect(checkLicence(licence(), new Date(now))).toBe('invalid');
  });

  it.each([
    ['no key', undefined, 'missing'],
    ['an empty key', '', 'missing'],
    ['not a key', 'mrl1.e30.AAAA', 'invalid'],
    ['a foreign signature', licence({}, createPrivateKey(seedKey(7))), 'invalid'],
    ['an unknown kid', licence({ kid: 'other' }), 'invalid'],
    ['version 2', licence({ v: 2 }), 'invalid'],
    ['no code_mode', licence({ features: ['scim'] }), 'no_feature'],
    ['expired 15 days ago', licence({ exp: now - 15 * day }), 'expired'],
    ['a trial past exp', licence({ exp: now - 1000, trial: true }), 'expired'],
  ])('%s is refused with 403 and holds no worker', async (_name, key, reason) => {
    const answer = await request('POST', '/v1/runs', {
      body: JSON.stringify(start('result = 1')),
      ...(key === undefined ? {} : { licence: key }),
    });
    expect(answer.status).toBe(403);
    expect(JSON.parse(answer.text)).toEqual({ error: `licence: ${reason}` });
    expect(runs.busy).toBe(0);
    const metrics = await request('GET', '/metrics', { auth: false });
    expect(metrics.text).toContain('code_runner_runs_refused_total{reason="licence"} 1');
    if (key !== undefined && key !== '') {
      expect(answer.text).not.toContain(key.split('.')[1]);
      expect(logs.join('\n')).not.toContain(key.split('.')[1]);
      expect(logs.join('\n')).not.toContain(key.split('.')[2]);
    }
  });

  it('a key that expired 3 days ago is in its grace: the run goes', async () => {
    const answer = await post(start('result = 1'), licence({ exp: now - 3 * day }));
    expect(answer.status).toBe(200);
    expect(JSON.parse(answer.text)).toEqual({ type: 'done', result: 1 });
  });
});

function seedKey(b: number) {
  return {
    key: Buffer.concat([
      Buffer.from('302e020100300506032b657004220420', 'hex'),
      Buffer.alloc(32, b),
    ]),
    format: 'der' as const,
    type: 'pkcs8' as const,
  };
}

describe('requests', () => {
  it('no token is 401', async () => {
    const answer = await request('POST', '/v1/runs', { auth: false, body: '{}' });
    expect(answer.status).toBe(401);
    expect(answer.headers['x-code-runner-load']).toBe('0/2');
  });

  it('a wrong token is 401', async () => {
    const answer = await new Promise<number>((resolve) => {
      http
        .request(
          {
            host: '127.0.0.1',
            port,
            method: 'DELETE',
            path: '/v1/runs/x',
            headers: { Authorization: `Bearer ${token}x` },
          },
          (res) => {
            res.resume();
            resolve(res.statusCode ?? 0);
          },
        )
        .end();
    });
    expect(answer).toBe(401);
  });

  it('an invalid body is 400 with the pointer, its segments cut to 64 characters', async () => {
    const m: Record<string, unknown> = { ...start('result = 1') };
    m['x'.repeat(500)] = 1;
    const answer = await post(m);
    expect(answer.status).toBe(400);
    const error: unknown = JSON.parse(answer.text);
    expect(error).toEqual({ error: `invalid message: /${'x'.repeat(64)}…: not allowed` });

    const bad = await post({ ...start('result = 1'), limits: { cpuMs: 'many' } });
    expect(bad.status).toBe(400);
    expect(JSON.parse(bad.text)).toEqual({
      error: 'invalid message: /limits/cpuMs: expected an integer >= 1',
    });
  });

  it('a body that is not JSON is 400', async () => {
    const answer = await request('POST', '/v1/runs', { body: '{', licence: licence() });
    expect(answer.status).toBe(400);
    expect(JSON.parse(answer.text)).toEqual({ error: 'the body is not JSON' });
  });

  it('9 MiB is 413', async () => {
    const answer = await request('POST', '/v1/runs', {
      body: Buffer.alloc(9 << 20, 0x20),
      licence: licence(),
    });
    expect(answer.status).toBe(413);
    expect(runs.busy).toBe(0);
  });

  it('a resume over 3 MiB is 413', async () => {
    const m = start('result = f()');
    await post(m);
    const answer = await request('POST', `/v1/runs/${m.runId}/resume`, {
      body: JSON.stringify({ seq: 1, outcome: { ok: true, value: 'a'.repeat(3 << 20) } }),
    });
    expect(answer.status).toBe(413);
  });

  it('start, call, resume, done', async () => {
    const m = start('result = f(x=1) + 1');
    const first = await post(m);
    expect(first.status).toBe(200);
    expect(JSON.parse(first.text)).toEqual({
      type: 'call',
      seq: 1,
      function: 'f',
      arguments: { x: 1 },
      line: 1,
    });
    expect(first.headers['x-code-runner-load']).toBe('1/2');
    const other = await resume(m.runId, { seq: 2, outcome: { ok: true, value: 1 } });
    expect(other.status).toBe(409);
    const last = await resume(m.runId, { seq: 1, outcome: { ok: true, value: 41 } });
    expect(last.status).toBe(200);
    expect(JSON.parse(last.text)).toEqual({ type: 'done', result: 42 });
    expect(last.headers['x-code-runner-load']).toBe('0/2');
    const again = await post(m);
    expect(again.status).toBe(200);
  });

  it('a repeated run id is 409', async () => {
    const m = start('result = f()');
    await post(m);
    expect((await post(m)).status).toBe(409);
  });

  it('integers past 2^53 keep their digits', async () => {
    const answer = await post(start('result = [2**60, -(2**70)]'));
    expect(answer.text).toBe(
      '{"type":"done","result":[1152921504606846976,-1180591620717411303424]}',
    );
  });

  it('DELETE of an unknown run is 204, and of a paused one frees its worker', async () => {
    expect((await request('DELETE', '/v1/runs/nothing')).status).toBe(204);
    const m = start('result = f()');
    await post(m);
    expect(runs.busy).toBe(1);
    const answer = await request('DELETE', `/v1/runs/${m.runId}`);
    expect(answer.status).toBe(204);
    await expect.poll(() => runs.busy).toBe(0);
    expect((await resume(m.runId, { seq: 1, outcome: { ok: true, value: 1 } })).status).toBe(404);
  });

  it('a run left idle is gone: 404', async () => {
    const m = start('result = f()', 50);
    await post(m);
    await new Promise((resolve) => setTimeout(resolve, 150));
    const answer = await resume(m.runId, { seq: 1, outcome: { ok: true, value: 1 } });
    expect(answer.status).toBe(404);
    expect(answer.headers['x-code-runner-load']).toBe('0/2');
    const metrics = await request('GET', '/metrics', { auth: false });
    expect(metrics.text).toContain('code_runner_run_duration_seconds_count{kind="expired"} 1');
  });

  it('no free worker is 429, with the load', async () => {
    await post(start('result = f()'));
    await post(start('result = f()'));
    const answer = await post(start('result = 1'));
    expect(answer.status).toBe(429);
    expect(answer.headers['x-code-runner-load']).toBe('2/2');
    const metrics = await request('GET', '/metrics', { auth: false });
    expect(metrics.text).toContain('code_runner_runs_refused_total{reason="busy"} 1');
    expect(metrics.text).toContain('code_runner_workers_busy 2');
    expect(metrics.text).toContain('code_runner_runs_started_total 2');
  });

  it('an unknown path is 404, with the load', async () => {
    const answer = await request('GET', '/nothing', { auth: false });
    expect(answer.status).toBe(404);
    expect(answer.headers['x-code-runner-load']).toBe('0/2');
  });
});

describe('health', () => {
  it('/healthz names the protocol and the engine', async () => {
    const answer = await request('GET', '/healthz', { auth: false });
    expect(JSON.parse(answer.text)).toEqual({
      protocol: 1,
      engine: 'monty',
      engineVersion: '1.7.0',
    });
  });

  it('/metrics has every metric', async () => {
    const answer = await request('GET', '/metrics', { auth: false });
    expect(answer.status).toBe(200);
    for (const name of [
      'code_runner_workers_busy',
      'code_runner_workers_total',
      'code_runner_runs_started_total',
      'code_runner_runs_refused_total',
      'code_runner_run_duration_seconds',
    ]) {
      expect(answer.text).toContain(`# TYPE ${name} `);
    }
    expect(answer.text).toContain(
      'code_runner_run_duration_seconds_bucket{kind="done",le="130"} 0',
    );
  });

  it('/readyz is 200 with the load, and 503 while draining', async () => {
    const m = start('result = f()');
    await post(m);
    const ready = await request('GET', '/readyz', { auth: false });
    expect(ready.status).toBe(200);
    expect(JSON.parse(ready.text)).toEqual({ busy: 1, workers: 2 });
    expect(ready.headers['x-code-runner-load']).toBe('1/2');
    const drained = runs.drain(60000);
    const draining = await request('GET', '/readyz', { auth: false });
    expect(draining.status).toBe(503);
    expect(draining.headers['x-code-runner-load']).toBe('1/2');
    expect((await post(start('result = 1'))).status).toBe(429);
    await runs.cancel(m.runId);
    await drained;
  });
});

describe('timeouts', () => {
  it('are 10 s for headers and 30 s for the whole request', () => {
    expect(server.headersTimeout).toBe(10_000);
    expect(server.requestTimeout).toBe(30_000);
  });

  // Node checks these timeouts on its own monotonic clock, which no fake timer reaches: the
  // check runs with a short timeout instead.
  it('a client that does not finish its headers is cut off', async () => {
    await new Promise((resolve) => server.close(resolve));
    await listen({ headersTimeoutMs: 300 });
    const t0 = Date.now();
    const closed = await new Promise<number>((resolve) => {
      const socket = connect(port, '127.0.0.1', () => {
        socket.write('POST /v1/runs HTTP/1.1\r\nHost: x\r\n');
      });
      socket.on('data', () => {});
      socket.on('close', () => resolve(Date.now() - t0));
      socket.on('error', () => {});
    });
    expect(closed).toBeGreaterThanOrEqual(300);
    expect(closed).toBeLessThan(1300);
  });
});
