// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run host that pauses at a call and then never closes, for processes.test.ts.
process.send?.({ type: 'ready' });
process.on('message', (m: { type: string; runId: string }) => {
  if (m.type === 'start') {
    const call = { type: 'call', seq: 1, function: 'f', arguments: {}, line: 1 };
    process.send?.({ type: 'step', runId: m.runId, json: JSON.stringify(call) });
  }
});
// The IPC channel alone would let it exit when the runner goes; this keeps it alive.
setInterval(() => {}, 1000);
