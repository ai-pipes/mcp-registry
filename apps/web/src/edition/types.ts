import type { LucideIcon } from 'lucide-react';
import type { ReactElement } from 'react';
import type { RouteObject } from 'react-router';

/** A menu entry an edition adds to the admin section; `to` is under `/admin/`. */
export interface EditionNavItem {
  to: string;
  label: string;
  icon: LucideIcon;
}

/**
 * What an edition adds to the web app. `@edition` (apps/web/vite.config.ts) is `edition/core.ts` or
 * `ee/index.ts`; both are typed by this, so they cannot drift apart.
 */
export interface EditionModule {
  /** Shown at the bottom of the sidebar, above the version; the core shows nothing. */
  SidebarFooter: () => ReactElement | null;
  /** Admin menu entries after the core's; shown to admins only. */
  adminNav: readonly EditionNavItem[];
  /** Routes under /admin (path relative to it), behind RequireAdmin like the core's. */
  adminRoutes: readonly RouteObject[];
}
