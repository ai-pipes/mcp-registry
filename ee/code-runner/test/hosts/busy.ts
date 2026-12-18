// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run host whose Monty pool has no worker free for its run, for processes.test.ts.
process.send?.({ type: 'ready' });
process.on('message', (m: { runId: string }) => {
  process.send?.({ type: 'busy', runId: m.runId });
});
