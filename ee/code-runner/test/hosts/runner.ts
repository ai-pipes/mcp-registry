// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The runner with the test licence keys, and run hosts that record their pids in the directory
// of TEST_HOST_PIDS (test/hosts/recorded.ts), so a test can find them.
import { main } from '../../src/service.ts';
import { testKeys } from '../licences.ts';

await main(process.env, {
  keys: testKeys,
  hostEntry: new URL('recorded.ts', import.meta.url),
  hostArgs: [process.env['TEST_HOST_PIDS'] ?? ''],
});
