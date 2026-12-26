import type { ReactElement } from 'react';

/**
 * What an edition adds to the web app. `@edition` (apps/web/vite.config.ts) is `edition/core.ts` or
 * `ee/index.ts`; both are typed by this, so they cannot drift apart.
 */
export interface EditionModule {
  /** Shown at the bottom of the account panel, under the version; the core shows nothing. */
  AccountFooter: () => ReactElement | null;
}
