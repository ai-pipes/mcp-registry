// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run host that gets ready only once, for processes.test.ts and server.test.ts: the first one
// (no file at its argument yet) makes the file, gets ready and ends its run as done; every later
// one never gets ready, as when the container cannot start another process.
import { existsSync, writeFileSync } from 'node:fs';

const marker = process.argv[2] ?? '';
if (marker !== '' && !existsSync(marker)) {
  writeFileSync(marker, '');
  process.send?.({ type: 'ready' });
}
process.on('message', (m: { type: string; runId: string }) => {
  if (m.type === 'start') {
    process.send?.({ type: 'step', runId: m.runId, json: '{"type":"done","result":1}' });
  } else {
    process.exit(0);
  }
});
