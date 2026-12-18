// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The runner with the test licence keys, and its run hosts tagged so a test can find them.
import { main } from '../../src/service.ts';
import { testKeys } from '../licences.ts';

await main(process.env, { keys: testKeys, hostArgs: [process.env['TEST_HOST_TAG'] ?? 'untagged'] });
