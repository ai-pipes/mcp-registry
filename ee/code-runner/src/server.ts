// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The runner's HTTP service: the protocol of design 8. Only the gateway opens requests. Error
// bodies are {"error": text} and hold no value of the request; every answer carries the load.
import { createHash, timingSafeEqual } from 'node:crypto';
import http from 'node:http';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { errorClass } from './engine.ts';
import type { HostResume, HostValue } from './engine.ts';
import { parseWithBigInts } from './json.ts';
import { LicenceCache } from './licence.ts';
import { logToStdout } from './metrics.ts';
import type { Log, Metrics } from './metrics.ts';
import { parseResume, parseStartRun } from './protocol.ts';
import type { Health, ProtocolIssue } from './protocol.ts';
import type { Runs } from './runs.ts';

export interface ServerOptions {
  runs: Runs;
  token: string;
  metrics: Metrics;
  health: Health;
  // The licence issuer's public keys by kid; the built-in ones by default.
  keys?: Readonly<Record<string, string>>;
  log?: Log;
  now?: () => number;
  // For tests: how long a client may take to send its headers and its whole request.
  headersTimeoutMs?: number;
  requestTimeoutMs?: number;
}

const startLimit = 8 << 20;
// A tool answer is at most 2 MiB (MaxAnswerBytes in ee/modules/codemode/infra/validator.go). The
// gateway's encoding/json escapes U+2028 and U+2029, three bytes each, to six: the worst case is
// 4 MiB plus the envelope.
const resumeLimit = 7 << 20;
const maxSegment = 64;
const loadHeader = 'X-Code-Runner-Load';
const licenceHeader = 'x-mcp-registry-licence';
// How long an idle connection is kept. Longer than the gateway keeps its idle connections (30 s,
// idleConnTimeout in ee/modules/codemode/infra/runner/endpoints.go), so the gateway always closes
// first: a request it sends on a connection the runner has just closed fails without reaching the
// runner, and the gateway cannot tell whether a start began, or keep a run it was resuming.
// Node's default is 5 s. headersTimeout need not exceed it: Node times the headers of each request
// from its first byte, not from when the connection went idle.
const keepAliveMs = 65_000;
const runPath = /^\/v1\/runs\/([^/]+)$/;
const resumePath = /^\/v1\/runs\/([^/]+)\/resume$/;

// A body the runner does not take, and the status that says why.
class Refusal extends Error {
  readonly status: number;

  constructor(status: number, text: string) {
    super(text);
    this.status = status;
  }
}

export function createServer(o: ServerOptions): http.Server {
  const { runs, metrics, health } = o;
  const log = o.log ?? logToStdout;
  const licences = new LicenceCache(o.keys, o.now);
  const token = digest(o.token);

  // The load every answer reports: a stopping runner reports itself full, so gateways that pick
  // the less busy runner pass it by.
  const load = (): string =>
    runs.draining ? `${runs.workers}/${runs.workers}` : `${runs.busy}/${runs.workers}`;

  function send(res: ServerResponse, status: number, body: unknown): void {
    // JSON.stringify writes the raw JSON integers of a step as they are.
    const text = JSON.stringify(body);
    res.writeHead(status, {
      'Content-Type': 'application/json',
      'Content-Length': Buffer.byteLength(text),
      [loadHeader]: load(),
    });
    res.end(text);
  }

  const fail = (res: ServerResponse, status: number, text: string): void => {
    send(res, status, { error: text });
  };

  // refuse answers a request whose body is not wanted once the body is read and dropped, so the
  // client, still sending it, gets the answer and not a broken connection. The request timeout
  // bounds the wait.
  const refuse = (req: IncomingMessage, res: ServerResponse, status: number, text: string) => {
    if (req.complete) {
      fail(res, status, text);
      return;
    }
    req.on('end', () => {
      fail(res, status, text);
    });
    req.resume();
  };

  function authorized(req: IncomingMessage): boolean {
    const h = req.headers.authorization;
    if (h === undefined || !h.startsWith('Bearer ')) {
      return false;
    }
    return timingSafeEqual(digest(h.slice('Bearer '.length)), token);
  }

  async function start(req: IncomingMessage, res: ServerResponse): Promise<void> {
    const licence = req.headers[licenceHeader];
    const check = licences.check(typeof licence === 'string' ? licence : undefined);
    if (check !== 'ok') {
      metrics.refused('licence');
      log({ event: 'start refused', status: 403, reason: `licence ${check}` });
      refuse(req, res, 403, `licence: ${check}`);
      return;
    }
    if (runs.draining || runs.busy >= runs.workers) {
      metrics.refused('busy');
      refuse(req, res, 429, runs.draining ? 'the runner is stopping' : 'no free worker');
      return;
    }
    const m = parseStartRun(parseJSON(await readBody(req, startLimit)));
    if (isIssue(m)) {
      fail(res, 400, invalid(m));
      return;
    }
    let step;
    try {
      step = await runs.start(m);
    } catch (e) {
      log({ event: 'start failed', runId: m.runId, error: errorClass(e) });
      fail(res, 500, 'the run could not start');
      return;
    }
    if (step === 'busy' || step === 'draining') {
      metrics.refused('busy');
      fail(res, 429, step === 'draining' ? 'the runner is stopping' : 'no free worker');
      return;
    }
    if (step === 'exists') {
      fail(res, 409, 'the run id is in use');
      return;
    }
    metrics.started();
    send(res, 200, step);
  }

  // answerNow answers before the body is read, and drops the body as it comes without keeping it.
  const answerNow = (req: IncomingMessage, res: ServerResponse, status: number, text: string) => {
    fail(res, status, text);
    req.resume();
  };

  async function resume(req: IncomingMessage, res: ServerResponse, runId: string): Promise<void> {
    // The run is claimed before its body is read: a body is held only for a paused run, one at a
    // time, so bodies in flight stay below workers × resumeLimit.
    const claim = runs.claim(runId);
    if (claim === 'unknown') {
      answerNow(req, res, 404, 'unknown run');
      return;
    }
    if (claim === 'conflict') {
      answerNow(req, res, 409, 'another resume of the run is in progress');
      return;
    }
    let r: HostResume;
    try {
      const text = await readBody(req, resumeLimit);
      const loose = parseResume(parseJSON(text));
      if (isIssue(loose)) {
        runs.release(runId);
        fail(res, 400, invalid(loose));
        return;
      }
      // The schema is checked on plain numbers; the script gets integers past 2^53 exactly.
      r = loose.outcome.ok
        ? { seq: loose.seq, outcome: { ok: true, value: exactValue(text) } }
        : loose;
    } catch (e) {
      runs.release(runId);
      throw e;
    }
    let step;
    try {
      step = await runs.resume(runId, r, true);
    } catch (e) {
      log({ event: 'resume failed', runId, error: errorClass(e) });
      fail(res, 500, 'the run stopped');
      return;
    }
    if (step === 'unknown') {
      fail(res, 404, 'unknown run');
      return;
    }
    if (step === 'conflict') {
      fail(res, 409, 'the run waits for another seq');
      return;
    }
    send(res, 200, step);
  }

  async function route(req: IncomingMessage, res: ServerResponse): Promise<void> {
    const path = new URL(req.url ?? '/', 'http://runner').pathname;
    const method = req.method ?? '';
    if (method === 'GET' && path === '/healthz') {
      send(res, 200, health);
      return;
    }
    if (method === 'GET' && path === '/readyz') {
      if (runs.draining) {
        fail(res, 503, 'the runner is stopping');
      } else {
        send(res, 200, { busy: runs.busy, workers: runs.workers });
      }
      return;
    }
    if (method === 'GET' && path === '/metrics') {
      const text = metrics.render();
      res.writeHead(200, {
        'Content-Type': 'text/plain; version=0.0.4; charset=utf-8',
        'Content-Length': Buffer.byteLength(text),
        [loadHeader]: load(),
      });
      res.end(text);
      return;
    }
    if (!path.startsWith('/v1/')) {
      fail(res, 404, 'not found');
      return;
    }
    if (!authorized(req)) {
      refuse(req, res, 401, 'unauthorized');
      return;
    }
    if (method === 'POST' && path === '/v1/runs') {
      await start(req, res);
      return;
    }
    const resumeMatch = method === 'POST' ? resumePath.exec(path) : null;
    if (resumeMatch?.[1] !== undefined) {
      const runId = segment(resumeMatch[1]);
      if (runId === undefined) {
        refuse(req, res, 404, 'unknown run');
      } else {
        await resume(req, res, runId);
      }
      return;
    }
    const runMatch = method === 'DELETE' ? runPath.exec(path) : null;
    if (runMatch?.[1] !== undefined) {
      // The run stops in the background: a resume in flight ends first.
      runs.cancel(segment(runMatch[1]) ?? '').catch((e: unknown) => {
        log({ event: 'cancel failed', error: errorClass(e) });
      });
      res.writeHead(204, { [loadHeader]: load() });
      res.end();
      return;
    }
    fail(res, 404, 'not found');
  }

  const server = http.createServer(
    {
      headersTimeout: o.headersTimeoutMs ?? 10_000,
      requestTimeout: o.requestTimeoutMs ?? 30_000,
      // How often the timeouts above are checked.
      connectionsCheckingInterval: Math.min(1000, o.headersTimeoutMs ?? 1000),
    },
    (req, res) => {
      route(req, res).catch((e: unknown) => {
        if (e instanceof Refusal) {
          fail(res, e.status, e.message);
          return;
        }
        log({ event: 'request failed', error: errorClass(e) });
        if (!res.headersSent) {
          fail(res, 500, 'internal error');
        }
      });
    },
  );
  server.keepAliveTimeout = keepAliveMs;
  return server;
}

function digest(s: string): Buffer {
  return createHash('sha256').update(s).digest();
}

// readBody reads a request body of at most limit bytes. A larger body is read to its end and
// dropped, so the client gets the 413.
function readBody(req: IncomingMessage, limit: number): Promise<string> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    let size = 0;
    let over = Number(req.headers['content-length']) > limit;
    req.on('data', (b: Buffer) => {
      size += b.length;
      if (size > limit) {
        over = true;
        chunks.length = 0;
      }
      if (!over) {
        chunks.push(b);
      }
    });
    req.on('error', reject);
    // A client that went away before the end: no 'end' comes.
    req.on('close', () => {
      if (!req.complete) {
        reject(new Refusal(400, 'the body did not arrive'));
      }
    });
    req.on('end', () => {
      if (over) {
        reject(new Refusal(413, `the body is larger than ${limit} bytes`));
        return;
      }
      resolve(Buffer.concat(chunks).toString('utf8'));
    });
  });
}

function parseJSON(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    throw new Refusal(400, 'the body is not JSON');
  }
}

// exactValue is outcome.value of a valid Resume body, with integers past 2^53 as BigInt.
function exactValue(text: string): HostValue {
  const body = parseWithBigInts(text);
  return Reflect.get(Reflect.get(body, 'outcome'), 'value');
}

function isIssue(x: object): x is ProtocolIssue {
  return 'issue' in x && typeof x.issue === 'string' && Object.keys(x).length === 1;
}

// invalid is the text of a 400: the issue with each segment of its JSON pointer cut to
// maxSegment characters, as names in the pointer come from the request.
function invalid(p: ProtocolIssue): string {
  const at = /^(.*): (missing|not allowed|expected .*)$/su.exec(p.issue);
  if (at === null) {
    return 'invalid message';
  }
  const [, pointer = '', what = ''] = at;
  const cut = pointer
    .split('/')
    .map((s) => {
      const chars = Array.from(s);
      return chars.length > maxSegment ? `${chars.slice(0, maxSegment).join('')}…` : s;
    })
    .join('/');
  return `invalid message: ${cut}: ${what}`;
}

// segment decodes a path segment, or is undefined when it is not valid percent-encoding.
function segment(s: string): string | undefined {
  try {
    return decodeURIComponent(s);
  } catch {
    return undefined;
  }
}
