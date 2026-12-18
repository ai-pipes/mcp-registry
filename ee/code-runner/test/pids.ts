// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The run hosts a test made through test/hosts/recorded.ts, from the pids they recorded.
import { mkdtempSync, readdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

// pidDirectory is a new directory for hosts to record their pids in.
export function pidDirectory(): string {
  return mkdtempSync(join(tmpdir(), 'code-runner-hosts-'));
}

// liveHosts is the pids recorded in dir whose processes still exist.
export function liveHosts(dir: string): number[] {
  return readdirSync(dir)
    .map(Number)
    .filter((pid) => {
      try {
        process.kill(pid, 0);
        return true;
      } catch {
        return false;
      }
    });
}
