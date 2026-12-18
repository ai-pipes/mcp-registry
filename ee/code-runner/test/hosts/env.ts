// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run host that ends its run with the names of its environment variables, for processes.test.ts.
process.send?.({ type: 'ready' });
process.on('message', (m: { type: string; runId: string }) => {
  if (m.type === 'start') {
    const step = { type: 'done', result: Object.keys(process.env).toSorted() };
    process.send?.({ type: 'step', runId: m.runId, json: JSON.stringify(step) });
  } else {
    process.exit(0);
  }
});
