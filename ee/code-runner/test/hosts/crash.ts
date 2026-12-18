// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run host that gets ready and then fails at the start of its run, for processes.test.ts.
process.send?.({ type: 'ready' });
process.on('message', (m: { runId: string }) => {
  process.send?.({ type: 'error', runId: m.runId, errorClass: 'HostBroke' }, () => {
    process.exit(1);
  });
});
