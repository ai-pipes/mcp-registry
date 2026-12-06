// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
import { describe, expect, it } from 'vite-plus/test';
import * as core from '@/edition/core.ts';
import type { EditionModule } from '@/edition/types.ts';
import * as ee from './index.ts';

// Both implementations of `@edition` must have the whole interface (`pnpm check` type-checks the
// `satisfies`), and export nothing beyond it, so the one type is the module's whole surface.
describe('the edition implementations', () => {
  it('match EditionModule exactly', () => {
    const asCore = core satisfies EditionModule;
    const asEE = ee satisfies EditionModule;
    expect(Object.keys(asEE).toSorted()).toEqual(Object.keys(asCore).toSorted());
  });
});
