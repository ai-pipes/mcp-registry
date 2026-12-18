// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// A run thread that is ready and then dies at the start of its run, for threads.test.ts.
import { parentPort } from 'node:worker_threads';

// Errors cross threads as plain Errors that keep their name.
class ThreadBroke extends Error {
  override name = 'ThreadBroke';
}

parentPort?.postMessage({ type: 'ready' }, []);
parentPort?.on('message', () => {
  throw new ThreadBroke('the thread broke');
});
