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
import type { Frame, MontySession, Snapshot } from '@pydantic/monty';
import type { JSONValue, LimitName, StartRun, Step } from './protocol.ts';

export interface EngineOptions {
  // The runs that may go on at once: one Monty worker each.
  workers: number;
  // Hears of an error the engine did not expect, which ended a run as "The script's process
  // stopped.": the run id and the error's class, never its message, code or values.
  onUnexpected?: (runId: string, errorClass: string) => void;
  // Hears the OS process id of each run's Monty worker, before the run begins.
  onWorker?: (pid: number) => void;
  // Idle workers kept ready (default: up to 2).
  preWarm?: number;
}

// NoFreeWorker is thrown by start when no worker came free in time.
export class NoFreeWorker extends Error {
  constructor() {
    super('no free worker');
  }
}

// How long start waits for a worker. Callers keep count and do not start more runs than there
// are workers: this is a backstop for a worker still being returned or replaced.
const checkoutTimeoutSecs = 1;

// HostValue is a value the host gives the script: JSON, with integers past 2^53 as BigInt.
export type HostValue =
  | null
  | boolean
  | number
  | bigint
  | string
  | HostValue[]
  | { [k: string]: HostValue };

// HostOutcome is the answer to a call: its value, or the message of its failure.
export type HostOutcome = { ok: true; value: HostValue } | { ok: false; message: string };

// HostResume is a Resume whose value keeps its integers exact.
export interface HostResume {
  seq: number;
  outcome: HostOutcome;
}

// Execution is one started script.
export interface Execution {
  // The step after the start.
  readonly first: Step;
  // Answers the call seq and returns the next step.
  resume(seq: number, outcome: HostOutcome): Promise<Step>;
  // Ends the run and frees its worker; safe to call again.
  cancel(): Promise<void>;
}

type Failed = Extract<Step, { type: 'failed' }>;

const maxMessage = 2000;
const maxSuspensions = 1000;
// Deeper values are refused as not JSON, as the gateway refuses deeper tool answers (design 9).
const maxDepth = 512;
// Call arguments, as serialized JSON, may take up to this.
const maxArgumentBytes = 2 << 20;
const noResult = 'The script must assign its answer to result.';
const stopped = "The script's process stopped.";

export class Engine {
  readonly #pool: Monty;
  readonly #onUnexpected: (runId: string, errorClass: string) => void;
  readonly #onWorker: (pid: number) => void;

  private constructor(pool: Monty, o: EngineOptions) {
    this.#pool = pool;
    this.#onUnexpected = o.onUnexpected ?? (() => {});
    this.#onWorker = o.onWorker ?? (() => {});
  }

  static async create(o: EngineOptions): Promise<Engine> {
    // A worker serves one run and is not reused: nothing of a run outlives it.
    const pool = await Monty.create({
      maxProcesses: o.workers,
      maxCheckoutsPerWorker: 1,
      preWarm: o.preWarm ?? Math.min(2, o.workers),
      checkoutTimeout: checkoutTimeoutSecs,
    });
    return new Engine(pool, o);
  }

  // Checks out a fresh worker and runs the script up to its first step.
  async start(m: StartRun): Promise<Execution> {
    const session = await this.#checkout(m);
    const pid = session.workerPid;
    if (pid !== undefined) {
      this.#onWorker(pid);
    }
    const run = new Run(session, m, this.#onUnexpected);
    await run.begin();
    return run;
  }

  async #checkout(m: StartRun): Promise<MontySession> {
    try {
      return await this.#pool.checkout({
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
    } catch (e) {
      if (e instanceof Error && e.name === 'TimeoutError') {
        throw new NoFreeWorker();
      }
      throw e;
    }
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
  readonly #runId: string;
  readonly #onUnexpected: (runId: string, errorClass: string) => void;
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

  constructor(
    session: MontySession,
    m: StartRun,
    onUnexpected: (runId: string, errorClass: string) => void,
  ) {
    this.#session = session;
    this.#runId = m.runId;
    this.#onUnexpected = onUnexpected;
    this.#functions = new Set(m.functions);
    this.#lookup = Object.fromEntries(m.functions.map((name) => [name, answeredByResume]));
    this.#source = `${m.script}\nresult\n`;
    this.#sourceBytes = new TextEncoder().encode(this.#source);
    this.#lastLine = lineCount(m.script);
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

  resume(seq: number, outcome: HostOutcome): Promise<Step> {
    const call = this.#pending;
    if (call === undefined || seq !== this.#seq) {
      return Promise.reject(new Error(`call ${seq} is not waiting for an answer`));
    }
    this.#pending = undefined;
    if (outcome.ok) {
      this.#toolError = undefined;
      return this.#advance(() => {
        let value: unknown;
        try {
          value = toMonty(outcome.value, 0);
        } catch {
          return call.resumeError(new Error(`the answer is nested deeper than ${maxDepth} levels`));
        }
        return call.resume(value);
      });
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
  // Every error ends the run as a failed step, and the worker is freed.
  async #advance(next: () => Promise<Snapshot>): Promise<Step> {
    let step: Step;
    try {
      return await this.#drive(await next());
    } catch (e) {
      try {
        step = this.#failure(e) ?? failed('runtime', stopped);
      } catch {
        step = failed('runtime', stopped);
      }
      if (step.type === 'failed' && step.message === stopped) {
        this.#onUnexpected(this.#runId, errorClass(e));
      }
    }
    return this.#end(step);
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
    try {
      await this.cancel();
    } catch {
      // The session is closed or lost either way, and its worker goes back to the pool.
    }
    return step;
  }

  // The call step for snap, or why its arguments cannot go to the host.
  #call(snap: FunctionSnapshot): Step | string {
    const name = snap.functionName;
    if (snap.args.length > 0) {
      return `${name}() takes keyword arguments only`;
    }
    const tooLarge = `arguments of ${name} are larger than 2 MiB`;
    const budget = new JSONBudget(maxArgumentBytes);
    const args: [string, JSONValue][] = [];
    let key = '';
    try {
      for (const [k, v] of Object.entries(snap.kwargs)) {
        key = k;
        budget.key(k);
        args.push([k, budget.convert(v)]);
      }
      if (jsonBytes(Object.fromEntries(args)) > maxArgumentBytes) {
        return tooLarge;
      }
    } catch (e) {
      if (e instanceof NotJSON) {
        return `${name}() argument ${key} is not JSON: ${e.message}`;
      }
      if (e instanceof TooManyDigits) {
        return `arguments of ${name} contain an integer with more than ${maxIntDigits} digits`;
      }
      return e instanceof TooLarge ? tooLarge : `arguments of ${name} cannot be sent as JSON`;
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
    const tooLarge = failed(
      'limit',
      `result is more than ${this.#resultBytes} bytes of JSON`,
      undefined,
      'result_size',
    );
    try {
      const json = new JSONBudget(this.#resultBytes).convert(output);
      return jsonBytes(json) > this.#resultBytes ? tooLarge : { type: 'done', result: json };
    } catch (e) {
      if (e instanceof NotJSON) {
        return failed('runtime', `result is not JSON: ${e.message}`);
      }
      if (e instanceof TooManyDigits) {
        return failed('runtime', tooManyDigits);
      }
      return e instanceof TooLarge ? tooLarge : failed('runtime', 'result cannot be sent as JSON');
    }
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
      const frame = e.traceback().at(-1);
      const line = frame?.line;
      if (typeName === 'NameError' && line === this.#resultLine) {
        return failed('runtime', noResult);
      }
      const at = line === undefined ? undefined : this.#clamp(line);
      if (
        typeName === 'RuntimeError' &&
        this.#toolError !== undefined &&
        message === this.#toolError &&
        !raisedAnew(frame, this.#source.split('\n'))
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

// errorClass names what was thrown, by its constructor: never its message.
export function errorClass(e: unknown): string {
  if (typeof e === 'object' && e !== null) {
    const name: unknown = e.constructor?.name;
    return typeof name === 'string' && name !== '' ? name : 'object';
  }
  return typeof e;
}

function lineCount(script: string): number {
  let n = 1;
  for (const c of script) {
    if (c === '\n') {
      n++;
    }
  }
  return n;
}

// raisedAnew is true when the error ended the script at a raise statement that made a new error:
// `raise RuntimeError(str(e))`, `raise X from e`. The error a failed answer raised ends it at the
// call that got the answer (or at the call of the function that made it, also inside the argument
// of a raise), or, raised again as it is, at `raise e` (`from` or not) or, for a bare `raise`, at
// its except clause. Monty keeps no chain of causes, so the source just before the innermost
// frame is all that tells them apart: a new error starts right after `raise` or `from`. An error
// made earlier and raised by name (`err = RuntimeError(str(e)); raise err`) reads as one raised
// again.
function raisedAnew(frame: Frame | undefined, lines: readonly string[]): boolean {
  // The frame's line from the script: Monty's sourceLine of a frame over several lines is
  // dedented, while its columns count from the line's start (in characters).
  const line = lines[frame === undefined ? -1 : frame.line - 1];
  if (frame === undefined || line === undefined) {
    return false;
  }
  // Code points, as Monty counts columns (the test with é and an emoji checks it).
  const chars = Array.from(line);
  // The statement up to the frame, over the lines it continues (`\` or an open bracket).
  let before = chars.slice(0, frame.column - 1).join('');
  for (let n = frame.line - 1; n >= 1 && /^[\s(]*$/u.test(before); n--) {
    const previous = (lines[n - 1] ?? '').trimEnd();
    if (!previous.endsWith('\\') && !previous.endsWith('(')) {
      break;
    }
    before = `${previous.replace(/\\$/u, '')} ${before}`;
  }
  const head = before.replace(/[\s(]+$/u, '');
  const name = String.raw`[\p{L}_][\p{L}\p{N}_]*`;
  if (new RegExp(String.raw`(^|[\s;:])raise\s+${name}\s+from$`, 'u').test(head)) {
    return false; // `raise e from None`
  }
  if (/(^|[\s;:)])from$/u.test(head)) {
    return true;
  }
  if (!/(^|[\s;:])raise$/u.test(head)) {
    return false;
  }
  // `raise e`: the frame is the name alone, right after the keyword.
  const raised =
    frame.line === frame.endLine ? chars.slice(frame.column - 1, frame.endColumn - 1).join('') : '';
  return !new RegExp(String.raw`^${name}$`, 'u').test(raised);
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

class NotJSON extends Error {}
class TooLarge extends Error {}
export class TooManyDigits extends Error {}

// The most decimal digits of an integer sent as JSON (CPython's default int-to-str limit), and
// the bit length past which an integer surely has more.
const maxIntDigits = 4300;
const maxIntBits = BigInt(Math.ceil(maxIntDigits * Math.log2(10)));
const tooManyDigits = `integer has more than ${maxIntDigits} digits`;

// JSONBudget converts values Monty returns to JSON and stops, by throwing TooLarge, as soon as
// their JSON would take more than maxBytes. A value shared by several places counts at each of
// them, as in the JSON text, so a small sandbox value that is large as JSON is never built.
// The count is a lower bound (string lengths in UTF-16 units, no escapes); the caller measures
// the JSON it gets, which is at most a few times maxBytes.
export class JSONBudget {
  #left: number;

  constructor(maxBytes: number) {
    this.#left = maxBytes;
  }

  key(k: string): void {
    this.#spend(k.length + 4);
  }

  // A tuple becomes an array; an integer past 2^53 is kept as raw JSON digits. A value with no
  // JSON form throws NotJSON with its Python type.
  convert(v: unknown, depth = 0): JSONValue {
    if (v === null) {
      this.#spend(4);
      return v;
    }
    if (typeof v === 'boolean') {
      this.#spend(5);
      return v;
    }
    if (typeof v === 'string') {
      this.#spend(v.length + 2);
      return v;
    }
    if (typeof v === 'number') {
      if (!Number.isFinite(v)) {
        throw new NotJSON('float');
      }
      this.#spend(String(v).length);
      return v;
    }
    if (typeof v === 'bigint') {
      // Writing an integer in decimal takes time that grows faster than its size, on the main
      // thread: as CPython does by default, no integer of more than maxIntDigits is written, and
      // its bit length refuses a larger one before it is.
      if ((v < 0n ? -v : v) >> maxIntBits !== 0n) {
        throw new TooManyDigits();
      }
      const digits = v.toString();
      if ((v < 0n ? digits.length - 1 : digits.length) > maxIntDigits) {
        throw new TooManyDigits();
      }
      this.#spend(digits.length);
      const n = Number(v);
      return Number.isSafeInteger(n) ? n : JSON.rawJSON(digits);
    }
    if (depth >= maxDepth) {
      throw new NotJSON(`nested deeper than ${maxDepth} levels`);
    }
    if (Array.isArray(v)) {
      this.#spend(2);
      const out: JSONValue[] = [];
      for (const e of v as unknown[]) {
        this.#spend(1);
        out.push(this.convert(e, depth + 1));
      }
      return out;
    }
    if (v instanceof Map) {
      this.#spend(2);
      const out: [string, JSONValue][] = [];
      for (const [k, e] of v as Map<unknown, unknown>) {
        if (typeof k !== 'string') {
          throw new NotJSON(`dict with ${pythonType(k)} keys`);
        }
        this.key(k);
        out.push([k, this.convert(e, depth + 1)]);
      }
      // fromEntries defines each key, so "__proto__" stays a key.
      return Object.fromEntries(out);
    }
    throw new NotJSON(pythonType(v));
  }

  #spend(n: number): void {
    this.#left -= n;
    if (this.#left < 0) {
      throw new TooLarge();
    }
  }
}

function jsonBytes(v: JSONValue): number {
  return Buffer.byteLength(JSON.stringify(v));
}

// toMonty gives a tool answer to Monty with every JSON object as a Map: Monty reads a plain
// object's __monty_type__ as a marker of a Python value, but takes a Map with string keys as a
// dict, whatever its keys are. Deeper answers than maxDepth throw.
function toMonty(v: HostValue, depth: number): unknown {
  if (v === null || typeof v !== 'object') {
    return v;
  }
  if (depth >= maxDepth) {
    throw new RangeError(`nested deeper than ${maxDepth} levels`);
  }
  if (Array.isArray(v)) {
    return v.map((e) => toMonty(e, depth + 1));
  }
  return new Map(Object.entries(v).map(([k, e]) => [k, toMonty(e, depth + 1)]));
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
