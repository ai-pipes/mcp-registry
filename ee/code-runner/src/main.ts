// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The code runner's entry point: `node src/main.ts`. Configuration comes from the environment
// only; a bad value ends the process with one line on stderr and status 1.
import { readFileSync } from 'node:fs';
import { availableParallelism } from 'node:os';
import { Metrics, logToStdout } from './metrics.ts';
import { Runs } from './runs.ts';
import { createServer } from './server.ts';
import { Threads } from './threads.ts';

// How long a stopping runner waits for its runs (design 8), and how much longer it may take to
// end them before it exits regardless.
const drainMs = 130_000;
const exitAfterMs = drainMs + 5000;

interface Config {
  port: number;
  token: string;
  workers: number;
}

class ConfigError extends Error {}

function integer(name: string, value: string | undefined, min: number, max: number, def: number) {
  if (value === undefined || value === '') {
    return def;
  }
  const n = Number(value);
  if (!/^\d+$/.test(value) || n < min || n > max) {
    throw new ConfigError(`${name} must be an integer from ${min} to ${max}`);
  }
  return n;
}

function isSet(v: string | undefined): boolean {
  return v !== undefined && v !== '';
}

function readToken(env: NodeJS.ProcessEnv): string {
  const inline = env['CODE_RUNNER_TOKEN'];
  const file = env['CODE_RUNNER_TOKEN_FILE'];
  if (isSet(inline) === isSet(file)) {
    throw new ConfigError('set exactly one of CODE_RUNNER_TOKEN and CODE_RUNNER_TOKEN_FILE');
  }
  let token = inline ?? '';
  if (file !== undefined && file !== '') {
    try {
      token = readFileSync(file, 'utf8').trim();
    } catch {
      throw new ConfigError('CODE_RUNNER_TOKEN_FILE cannot be read');
    }
  }
  if (Buffer.byteLength(token) < 32) {
    throw new ConfigError('the code runner token must be at least 32 bytes');
  }
  return token;
}

function config(env: NodeJS.ProcessEnv): Config {
  return {
    port: integer('PORT', env['PORT'], 1, 65535, 8080),
    token: readToken(env),
    workers: integer(
      'CODE_RUNNER_WORKERS',
      env['CODE_RUNNER_WORKERS'],
      1,
      256,
      Math.min(availableParallelism(), 256),
    ),
  };
}

// The version of Monty in use, from its package (which does not export its package.json).
function montyVersion(): string {
  const entry = import.meta.resolve('@pydantic/monty');
  const pkg: unknown = JSON.parse(readFileSync(new URL('../package.json', entry), 'utf8'));
  const version = typeof pkg === 'object' && pkg !== null ? Reflect.get(pkg, 'version') : '';
  return typeof version === 'string' ? version : '';
}

async function main(): Promise<void> {
  let c: Config;
  try {
    c = config(process.env);
  } catch (e) {
    if (e instanceof ConfigError) {
      process.stderr.write(`code-runner: ${e.message}\n`);
      process.exit(1);
    }
    throw e;
  }
  const log = logToStdout;
  // Each run has a thread and a Monty process of its own.
  const threads = await Threads.create({
    onUnexpected: (runId, errorClass) => {
      log({ event: 'run stopped', runId, error: errorClass });
    },
  });
  const metrics = new Metrics(() => ({ busy: runs.busy, workers: c.workers }));
  const runs = new Runs(threads, {
    workers: c.workers,
    onEnd: (runId, kind, ms) => {
      metrics.ended(kind, ms / 1000);
      log({ event: 'run ended', runId, kind, ms });
    },
  });
  const server = createServer({
    runs,
    token: c.token,
    metrics,
    health: { protocol: 1, engine: 'monty', engineVersion: montyVersion() },
    log,
  });
  server.listen(c.port, () => {
    log({ event: 'listening', port: c.port, workers: c.workers });
  });

  let stopping = false;
  process.on('SIGTERM', () => {
    if (stopping) {
      process.exit(1);
    }
    stopping = true;
    log({ event: 'stopping', busy: runs.busy });
    setTimeout(() => {
      log({ event: 'stopped late' });
      process.exit(1);
    }, exitAfterMs).unref();
    void (async () => {
      await runs.drain(drainMs);
      server.close();
      server.closeAllConnections();
      await threads.close();
      log({ event: 'stopped' });
      process.exit(0);
    })();
  });
}

await main();
