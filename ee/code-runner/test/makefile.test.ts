// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// make code-runner-image against a fake docker on PATH: what the recipe does when a step fails.
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterEach, beforeEach, expect, it } from 'vite-plus/test';

const root = fileURLToPath(new URL('../../../', import.meta.url));

// A docker that passes the checks before the container's, logs every call, and fails `run -d`
// with nothing on stdout, as docker does when a container cannot be created.
const fakeDocker = `#!/bin/sh
echo "$*" >> "$DOCKER_LOG"
case "$1 $2" in
  "image inspect") echo 1000:1000 ;;
  "run --rm")
    case "$*" in
      *"--entrypoint cat"*) cat "$REPO/ee/code-runner/src/licence-keys.ts" ;;
    esac ;;
  "run -d") echo "docker: cannot create the container" >&2; exit 125 ;;
  "stop "*|"exec "*) exit 1 ;;
esac
exit 0
`;

let dir: string;
beforeEach(() => {
  dir = mkdtempSync(join(tmpdir(), 'code-runner-make-'));
  writeFileSync(join(dir, 'docker'), fakeDocker);
  chmodSync(join(dir, 'docker'), 0o755);
});
afterEach(() => {
  rmSync(dir, { recursive: true, force: true });
});

it('a container that does not start is a clear error, with no docker stop', () => {
  const log = join(dir, 'docker.log');
  const made = spawnSync('make', ['-s', 'code-runner-image'], {
    cwd: root,
    encoding: 'utf8',
    timeout: 30_000,
    env: {
      ...process.env,
      PATH: `${dir}:${process.env['PATH'] ?? ''}`,
      DOCKER_LOG: log,
      REPO: root,
    },
  });
  expect(made.status).not.toBe(0);
  expect(made.stdout + made.stderr).toContain('code-runner-image: the container did not start');
  const calls = readFileSync(log, 'utf8').trim().split('\n');
  expect(calls.filter((c) => c.startsWith('run -d'))).toHaveLength(1);
  expect(calls.filter((c) => c.startsWith('stop') || c.startsWith('exec'))).toEqual([]);
});
