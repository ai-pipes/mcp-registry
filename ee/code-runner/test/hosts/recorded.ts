// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run host that records its pid as a file in the directory of its first argument, then runs as
// the host module of its second argument (the real host, src/host.ts, without one) with the
// arguments after them: a test finds the hosts it made without searching the process table.
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

const [dir = '', entry] = process.argv.splice(2, 2);
writeFileSync(join(dir, String(process.pid)), '');
await import(entry === undefined ? '../../src/host.ts' : pathToFileURL(entry).href);
