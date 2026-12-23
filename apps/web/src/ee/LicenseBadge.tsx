// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
import { LicenseView } from '@mcp/contracts';
import { useQuery } from '@tanstack/react-query';
import { api } from '@/api/client.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { licenseStrings } from './strings.ts';

function statusText(view: LicenseView): string {
  switch (view.status) {
    case 'valid':
      return licenseStrings.valid(view.customer);
    case 'grace':
      return view.graceEndsAt
        ? licenseStrings.grace(view.graceEndsAt.slice(0, 10))
        : licenseStrings.coreOnly;
    case 'expired':
      return view.trial ? licenseStrings.coreOnly : licenseStrings.lapsed;
    case 'none':
    case 'invalid':
      break;
  }
  return licenseStrings.coreOnly;
}

/** What the administrator should know next to the status: the end coming near, or audit export stopping. */
function noticeText(view: LicenseView): string | null {
  const exportsAudit = view.features.includes('audit_export');
  if (view.expiresSoon && view.expiresAt) {
    const day = view.expiresAt.slice(0, 10);
    return view.trial ? licenseStrings.trialEnds(day) : licenseStrings.renewBefore(day);
  }
  if (view.status === 'grace' && exportsAudit) return licenseStrings.graceAudit;
  if (view.status === 'expired' && !view.trial && exportsAudit) return licenseStrings.lapsedAudit;
  return null;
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
  const notice = noticeText(view);
  return (
    <div className="px-2.5 text-xs text-muted-foreground">
      <div className="font-medium">{licenseStrings.title}</div>
      <div>
        {statusText(view)}
        {view.trial && view.status === 'valid' ? ` (${licenseStrings.trial})` : ''}
      </div>
      {notice && <div className="font-medium text-foreground">{notice}</div>}
    </div>
  );
}
