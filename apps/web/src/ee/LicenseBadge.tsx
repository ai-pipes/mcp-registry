// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
import { LicenseView } from '@mcp/contracts';
import { useQuery } from '@tanstack/react-query';
import { api } from '@/api/client.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { licenseStrings } from './strings.ts';

/** Days the grace runs beyond `expiresAt` (the server's rule; a trial has none). */
const GRACE_DAYS = 14;

function graceEnd(expiresAt: string): string {
  const d = new Date(expiresAt);
  d.setUTCDate(d.getUTCDate() + GRACE_DAYS);
  return d.toISOString().slice(0, 10);
}

function statusText(view: LicenseView): string {
  switch (view.status) {
    case 'valid':
      return licenseStrings.valid(view.customer);
    case 'grace':
      return view.expiresAt
        ? licenseStrings.grace(graceEnd(view.expiresAt))
        : licenseStrings.coreOnly;
    case 'expired':
    case 'none':
    case 'invalid':
      break;
  }
  return licenseStrings.coreOnly;
}

/**
 * The licence state for admins (`GET /api/license`). Nothing for a member, while loading or when the
 * request fails (a 403 for a non-admin, a 404 from a server without the enterprise edition).
 */
export function LicenseBadge() {
  const { me } = useAuth();
  const license = useQuery({
    queryKey: ['license'],
    queryFn: () => api.get('/api/license', LicenseView),
    enabled: me?.role === 'admin',
    retry: false,
    staleTime: 60_000,
  });
  if (me?.role !== 'admin' || !license.data) return null;
  const view = license.data;
  return (
    <div className="px-2.5 text-xs text-muted-foreground">
      <div className="font-medium">{licenseStrings.title}</div>
      <div>
        {statusText(view)}
        {view.trial && view.status === 'valid' ? ` (${licenseStrings.trial})` : ''}
      </div>
      {view.status === 'valid' && view.seats !== null && (
        <div>{licenseStrings.seats(view.seatsUsed, view.seats)}</div>
      )}
    </div>
  );
}
