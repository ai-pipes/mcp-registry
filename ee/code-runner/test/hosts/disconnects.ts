// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run host that gets ready, then drops its channel to the runner and keeps running, for
// processes.test.ts: it is not running as far as the runner can tell, yet it has not exited.
process.send?.({ type: 'ready' }, () => {
  process.disconnect();
});
setInterval(() => {}, 1000);
