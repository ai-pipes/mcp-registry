// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
import type { EditionModule } from '@/edition/types.ts';
import { LicenseBadge } from './LicenseBadge.tsx';

/** The enterprise edition's additions to the web app (`@edition` when built with VITE_EDITION=ee). */
export const SidebarFooter: EditionModule['SidebarFooter'] = LicenseBadge;
export const adminNav: EditionModule['adminNav'] = [];
export const adminRoutes: EditionModule['adminRoutes'] = [];
