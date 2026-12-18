// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The code runner's entry point: `node src/main.ts`, configured by the environment (service.ts).
import { main } from './service.ts';

await main(process.env);
