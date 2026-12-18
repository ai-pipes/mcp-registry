// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The engine drives one script on Monty step by step: it pauses at each host call, goes on with
// the host's answer, and turns the end of the script into a result or a failure (design 7.1, 8).
import {
  FunctionSnapshot,
  Monty,
  MontyComplete,
  MontyCrashedError,
  MontyRuntimeError,
  MontySyntaxError,
  MontyTypingError,
  NameLookupSnapshot,
} from '@pydantic/monty';
import type { MontySession, Snapshot } from '@pydantic/monty';
import type { JSONValue, LimitName, Resume, StartRun, Step } from './protocol.ts';

export interface EngineOptions {
  // The runs that may go on at once: one Monty worker each.
  workers: number;
}

// Execution is one started script.
export interface Execution {
  // The step after the start.
  readonly first: Step;
  // Answers the call seq and returns the next step.
  resume(seq: number, outcome: Resume['outcome']): Promise<Step>;
  // Ends the run and frees its worker; safe to call again.
  cancel(): Promise<void>;
}

type Failed = Extract<Step, { type: 'failed' }>;

const maxMessage = 2000;
const maxSuspensions = 1000;
// Deeper values are refused as not JSON, as the gateway refuses deeper tool answers (design 9).
const maxDepth = 512;
const noResult = 'The script must assign its answer to result.';
const stopped = "The script's process stopped.";

export class Engine {
  readonly #pool: Monty;

  private constructor(pool: Monty) {
    this.#pool = pool;
  }

  static async create(o: EngineOptions): Promise<Engine> {
    // A worker serves one run and is not reused: nothing of a run outlives it.
    const pool = await Monty.create({
      maxProcesses: o.workers,
      maxCheckoutsPerWorker: 1,
      preWarm: Math.min(2, o.workers),
    });
    return new Engine(pool);
  }

  // Checks out a fresh worker and runs the script up to its first step.
  async start(m: StartRun): Promise<Execution> {
    const session = await this.#pool.checkout({
      scriptName: 'main.py',
      typeCheck: true,
      typeCheckStubs: m.stubs,
      typeCheckFormat: 'concise',
      limits: {
        // Monty's clock stands while the host answers, so this is execution without tool waits.
        maxFeedDurationSecs: m.limits.cpuMs / 1000,
        maxMemory: m.limits.memoryBytes,
        maxSuspensions,
      },
    });
    const run = new Run(session, m);
    await run.begin();
    return run;
  }

  close(): Promise<void> {
    return this.#pool.close();
  }
}

// The functions of externalLookup are never called: each call comes back as a FunctionSnapshot
// and is answered by resume. The lookup only decides which names resolve.
function answeredByResume(): never {
  throw new Error('host functions are answered by resume');
}

class Run implements Execution {
  readonly #session: MontySession;
  readonly #functions: ReadonlySet<string>;
  readonly #lookup: Record<string, unknown>;
  readonly #source: string;
  readonly #sourceBytes: Uint8Array;
  // The last line of the script and the line of the appended `result`.
  readonly #lastLine: number;
  readonly #resultLine: number;
  readonly #resultBytes: number;
  #first: Step | undefined;
  #seq = 0;
  #pending: FunctionSnapshot | undefined;
  // The message of the last resume when it failed: the one a `tool` failure carries.
  #toolError: string | undefined;
  #closed = false;

  constructor(session: MontySession, m: StartRun) {
    this.#session = session;
    this.#functions = new Set(m.functions);
    this.#lookup = Object.fromEntries(m.functions.map((name) => [name, answeredByResume]));
    this.#source = `${m.code}\nresult\n`;
    this.#sourceBytes = new TextEncoder().encode(this.#source);
    this.#lastLine = lineCount(m.code);
    this.#resultLine = this.#lastLine + 1;
    this.#resultBytes = m.limits.resultBytes;
  }

  get first(): Step {
    if (this.#first === undefined) {
      throw new Error('the run has not started');
    }
    return this.#first;
  }

  async begin(): Promise<void> {
    this.#first = await this.#advance(() =>
      this.#session.feedStart(this.#source, {
        externalLookup: this.#lookup,
        printCallback: () => {},
      }),
    );
  }

  resume(seq: number, outcome: Resume['outcome']): Promise<Step> {
    const call = this.#pending;
    if (call === undefined || seq !== this.#seq) {
      return Promise.reject(new Error(`call ${seq} is not waiting for an answer`));
    }
    this.#pending = undefined;
    if (outcome.ok) {
      this.#toolError = undefined;
      return this.#advance(() => call.resume(outcome.value));
    }
    this.#toolError = outcome.message;
    // A plain Error is raised in the script as RuntimeError(message): see engine.test.ts.
    return this.#advance(() => call.resumeError(new Error(outcome.message)));
  }

  async cancel(): Promise<void> {
    if (this.#closed) {
      return;
    }
    this.#closed = true;
    this.#pending = undefined;
    await this.#session.close();
  }

  // Goes on from next until the script needs the host or ends.
  async #advance(next: () => Promise<Snapshot>): Promise<Step> {
    try {
      return await this.#drive(await next());
    } catch (e) {
      const step = this.#failure(e);
      if (step === undefined) {
        await this.cancel();
        throw e;
      }
      return this.#end(step);
    }
  }

  // Answers what only the engine may answer and stops at a host call or at the end. Monty's
  // maxSuspensions bounds how deep this goes.
  async #drive(snap: Snapshot): Promise<Step> {
    if (snap instanceof MontyComplete) {
      return this.#end(this.#result(snap.output));
    }
    if (snap instanceof NameLookupSnapshot) {
      // Resolves the names of functions; any other name raises NameError.
      return this.#drive(await snap.resumeAuto());
    }
    if (!(snap instanceof FunctionSnapshot)) {
      // A future: none is ever made, as every call is answered at once.
      return this.#end(failed('runtime', 'The script waits for something that never comes.'));
    }
    if (snap.isOsFunction) {
      return this.#drive(await snap.resumeNotHandled());
    }
    if (snap.objectId !== null || !this.#functions.has(snap.functionName)) {
      return this.#drive(await snap.resumeNotFound());
    }
    const call = this.#call(snap);
    if (typeof call === 'string') {
      return this.#drive(await snap.resumeError(new TypeError(call)));
    }
    this.#pending = snap;
    return call;
  }

  async #end(step: Step): Promise<Step> {
    await this.cancel();
    return step;
  }

  // The call step for snap, or why its arguments cannot go to the host.
  #call(snap: FunctionSnapshot): Step | string {
    const name = snap.functionName;
    if (snap.args.length > 0) {
      return `${name}() takes keyword arguments only`;
    }
    const args: [string, JSONValue][] = [];
    for (const [k, v] of Object.entries(snap.kwargs)) {
      const j = toJSON(v, 0);
      if ('notJSON' in j) {
        return `${name}() argument ${k} is not JSON: ${j.notJSON}`;
      }
      args.push([k, j.json]);
    }
    this.#seq++;
    return {
      type: 'call',
      seq: this.#seq,
      function: name,
      arguments: Object.fromEntries(args),
      line: this.#lineAt(snap.position.start),
    };
  }

  #result(output: unknown): Step {
    const j = toJSON(output, 0);
    if ('notJSON' in j) {
      return failed('runtime', `result is not JSON: ${j.notJSON}`);
    }
    const size = Buffer.byteLength(JSON.stringify(j.json));
    if (size > this.#resultBytes) {
      return failed(
        'limit',
        `result is ${size} bytes of JSON, more than ${this.#resultBytes}`,
        undefined,
        'result_size',
      );
    }
    return { type: 'done', result: j.json };
  }

  // The failed step for an error of Monty, or undefined for any other error.
  #failure(e: unknown): Failed | undefined {
    if (e instanceof MontyTypingError) {
      return this.#typing(e.display());
    }
    if (e instanceof MontySyntaxError) {
      const at = /line (\d+)/.exec(e.display('traceback'));
      return failed(
        'syntax',
        e.display('type-msg'),
        at === null ? undefined : this.#clamp(Number(at[1])),
      );
    }
    if (e instanceof MontyRuntimeError) {
      const { typeName, message } = e.exception;
      if (typeName === 'TimeoutError') {
        return failed('limit', e.display('type-msg'), undefined, 'cpu_time');
      }
      if (typeName === 'MemoryError') {
        return failed('limit', e.display('type-msg'), undefined, 'memory');
      }
      const line = e.traceback().at(-1)?.line;
      if (typeName === 'NameError' && line === this.#resultLine) {
        return failed('runtime', noResult);
      }
      const at = line === undefined ? undefined : this.#clamp(line);
      if (
        typeName === 'RuntimeError' &&
        this.#toolError !== undefined &&
        message === this.#toolError
      ) {
        return failed('tool', message, at);
      }
      return failed('runtime', e.display('type-msg'), at);
    }
    if (e instanceof MontyCrashedError) {
      return e.timedOut
        ? failed('limit', e.message, undefined, 'cpu_time')
        : failed('runtime', stopped);
    }
    return undefined;
  }

  // The checker reports syntax errors too. A report on the appended line is about `result`.
  #typing(text: string): Failed {
    const all = text
      .split('\n')
      .filter((d) => d !== '')
      .map((d) => {
        const at = /^[^:\n]*:(\d+):\d+: /.exec(d);
        return { text: d, line: at === null ? undefined : Number(at[1]) };
      });
    const syntax = all.find((d) => d.text.includes('error[invalid-syntax]'));
    if (syntax !== undefined) {
      return failed(
        'syntax',
        syntax.text,
        syntax.line === undefined ? undefined : this.#clamp(syntax.line),
      );
    }
    const first = all.find((d) => d.line !== this.#resultLine);
    if (first === undefined) {
      return all.length > 0 ? failed('runtime', noResult) : failed('type', text);
    }
    return failed(
      'type',
      first.text,
      first.line === undefined ? undefined : this.#clamp(first.line),
    );
  }

  // The line of a UTF-8 byte offset into the source.
  #lineAt(offset: number): number {
    let line = 1;
    for (const b of this.#sourceBytes.subarray(0, offset)) {
      if (b === 0x0a) {
        line++;
      }
    }
    return this.#clamp(line);
  }

  // Keeps a line inside the script: an error at its end may point past it.
  #clamp(line: number): number {
    return Math.max(1, Math.min(line, this.#lastLine));
  }
}

function lineCount(code: string): number {
  let n = 1;
  for (const c of code) {
    if (c === '\n') {
      n++;
    }
  }
  return n;
}

function failed(kind: Failed['kind'], message: string, line?: number, limit?: LimitName): Failed {
  const step: Failed = { type: 'failed', kind, message: cut(message) };
  if (line !== undefined) {
    step.line = line;
  }
  if (limit !== undefined) {
    step.limit = limit;
  }
  return step;
}

// cut keeps the first maxMessage characters, counted as JSON Schema counts them.
function cut(s: string): string {
  const chars = Array.from(s);
  return chars.length > maxMessage ? chars.slice(0, maxMessage).join('') : s;
}

declare global {
  interface JSON {
    // Node 21 and later (ES2026; the TypeScript lib in use lacks it): an object that
    // JSON.stringify writes as text, unchanged.
    rawJSON(text: string): { readonly rawJSON: string };
  }
}

type Converted = { json: JSONValue } | { notJSON: string };

// toJSON converts a value Monty returns to JSON, or names the Python type that has no JSON form.
// A tuple arrives as an array; an integer past 2^53 is kept as raw JSON digits.
function toJSON(v: unknown, depth: number): Converted {
  if (v === null || typeof v === 'boolean' || typeof v === 'string') {
    return { json: v };
  }
  if (typeof v === 'number') {
    return Number.isFinite(v) ? { json: v } : { notJSON: 'float' };
  }
  if (typeof v === 'bigint') {
    const n = Number(v);
    return { json: Number.isSafeInteger(n) ? n : JSON.rawJSON(v.toString()) };
  }
  if (depth >= maxDepth) {
    return { notJSON: `nested deeper than ${maxDepth} levels` };
  }
  if (Array.isArray(v)) {
    const out: JSONValue[] = [];
    for (const e of v as unknown[]) {
      const j = toJSON(e, depth + 1);
      if ('notJSON' in j) {
        return j;
      }
      out.push(j.json);
    }
    return { json: out };
  }
  if (v instanceof Map) {
    const out: [string, JSONValue][] = [];
    for (const [k, e] of v as Map<unknown, unknown>) {
      if (typeof k !== 'string') {
        return { notJSON: `dict with ${pythonType(k)} keys` };
      }
      const j = toJSON(e, depth + 1);
      if ('notJSON' in j) {
        return j;
      }
      out.push([k, j.json]);
    }
    // fromEntries defines each key, so "__proto__" stays a key.
    return { json: Object.fromEntries(out) };
  }
  return { notJSON: pythonType(v) };
}

// The Monty markers for values with no JSON form, by Python type.
const markerKey = '__monty_type__';
const markers: ReadonlyMap<unknown, string> = new Map([
  ['Complex', 'complex'],
  ['Date', 'date'],
  ['DateTime', 'datetime'],
  ['Time', 'time'],
  ['TimeDelta', 'timedelta'],
  ['TimeZone', 'timezone'],
  ['Decimal', 'Decimal'],
  ['Exception', 'exception'],
]);

function pythonType(v: unknown): string {
  if (typeof v === 'number') {
    return Number.isInteger(v) ? 'int' : 'float';
  }
  if (typeof v === 'bigint') {
    return 'int';
  }
  if (typeof v === 'boolean') {
    return 'bool';
  }
  if (typeof v !== 'object') {
    return typeof v;
  }
  if (v === null) {
    return 'NoneType';
  }
  if (Array.isArray(v)) {
    return 'tuple';
  }
  if (v instanceof Set) {
    return 'set';
  }
  if (v instanceof Uint8Array) {
    return 'bytes';
  }
  return markers.get(Reflect.get(v, markerKey)) ?? 'object';
}
