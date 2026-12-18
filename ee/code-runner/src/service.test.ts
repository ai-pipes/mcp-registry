// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The runner as a process: stopping never waits on a stuck run.
import { execFileSync, spawn } from 'node:child_process';
import type { ChildProcess } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import http from 'node:http';
import { createServer } from 'node:net';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vite-plus/test';
import { issue } from '../test/licences.ts';
import { config } from './service.ts';

const token = 'a-test-token-of-at-least-32-bytes!!';
const entry = fileURLToPath(new URL('../test/hosts/runner.ts', import.meta.url));

async function freePort(): Promise<number> {
  const s = createServer();
  await new Promise<void>((resolve) => s.listen(0, '127.0.0.1', resolve));
  const address = s.address();
  await new Promise((resolve) => s.close(resolve));
  if (address === null || typeof address === 'string') {
    throw new Error('no port');
  }
  return address.port;
}

// hostsTagged counts the processes whose command line holds tag.
function hostsTagged(tag: string): number {
  try {
    return execFileSync('pgrep', ['-f', tag], { encoding: 'utf8' }).trim().split('\n').length;
  } catch {
    return 0;
  }
}

async function runner(): Promise<{ child: ChildProcess; port: number; tag: string }> {
  const port = await freePort();
  const tag = `code-runner-test-${randomUUID()}`;
  const child = spawn(process.execPath, [entry], {
    env: {
      ...process.env,
      PORT: String(port),
      CODE_RUNNER_TOKEN: token,
      CODE_RUNNER_WORKERS: '2',
      TEST_HOST_TAG: tag,
    },
    stdio: ['ignore', 'pipe', 'inherit'],
  });
  await new Promise<void>((resolve, reject) => {
    child.stdout?.on('data', (b: Buffer) => {
      if (b.toString().includes('"listening"')) {
        resolve();
      }
    });
    child.once('exit', () => reject(new Error('the runner exited')));
  });
  return { child, port, tag };
}

const stubs = 'from typing import Any\ndef f(**kwargs: Any) -> Any: ...\n';

function startRun(port: number, script: string): void {
  const body = JSON.stringify({
    protocol: 1,
    runId: randomUUID(),
    script,
    stubs,
    functions: ['f'],
    limits: { cpuMs: 10000, memoryBytes: 64 << 20, idleMs: 130000, resultBytes: 24000 },
  });
  const req = http.request({
    host: '127.0.0.1',
    port,
    method: 'POST',
    path: '/v1/runs',
    headers: { Authorization: `Bearer ${token}`, 'X-MCP-Registry-Licence': issue() },
  });
  req.on('error', () => {});
  req.end(body);
}

const exitOf = (child: ChildProcess) =>
  new Promise<number | null>((resolve) => child.once('exit', (code) => resolve(code)));

describe('stopping', () => {
  it('a second SIGTERM exits within 1 s while a run is stuck in Monty, and kills its host', async () => {
    const { child, port, tag } = await runner();
    startRun(port, 'f(x=2**60000000)\nresult = 1');
    // The run is now in Monty's hand-over, which takes far longer than this.
    await new Promise((resolve) => setTimeout(resolve, 1500));
    expect(hostsTagged(tag)).toBeGreaterThan(0);
    const exited = exitOf(child);
    child.kill('SIGTERM');
    await new Promise((resolve) => setTimeout(resolve, 100));
    const t0 = Date.now();
    child.kill('SIGTERM');
    expect(await exited).toBe(1);
    expect(Date.now() - t0).toBeLessThan(1000);
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(hostsTagged(tag)).toBe(0);
  }, 30000);

  it('one SIGTERM with nothing running exits 0 at once', async () => {
    const { child, tag } = await runner();
    const exited = exitOf(child);
    const t0 = Date.now();
    child.kill('SIGTERM');
    expect(await exited).toBe(0);
    expect(Date.now() - t0).toBeLessThan(2000);
    expect(hostsTagged(tag)).toBe(0);
  }, 30000);
});

describe('the token', () => {
  it('is gone from the environment once read, inline or from a file', () => {
    const dir = mkdtempSync(join(tmpdir(), 'token-'));
    const file = join(dir, 'token');
    writeFileSync(file, `${token}\n`);
    for (const env of [{ CODE_RUNNER_TOKEN: token }, { CODE_RUNNER_TOKEN_FILE: file }]) {
      const e: NodeJS.ProcessEnv = { ...env, PATH: '/bin' };
      expect(config(e).token).toBe(token);
      expect(e).toEqual({ PATH: '/bin' });
    }
  });
});
