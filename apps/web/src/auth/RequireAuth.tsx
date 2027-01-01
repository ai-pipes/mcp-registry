import { useEffect, useState, type ReactNode } from 'react';
import { Outlet, useLocation, useOutletContext } from 'react-router';
import { EmptyState } from '@/components/EmptyState.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { rememberRequest } from '@/oauth/pendingRequest.ts';
import { strings } from '@/strings.ts';
import { useAuth } from './AuthProvider.tsx';
import { LoginPage } from './LoginPage.tsx';

/**
 * A signed-out visitor of `/consent?request=` signs in by SSO (the request travels in `returnTo`)
 * or by link (a different page load, hence the tab's session storage).
 */
function KeepConsentRequest({ pathname, search }: { pathname: string; search: string }) {
  useEffect(() => {
    const id = pathname === '/consent' ? new URLSearchParams(search).get('request') : null;
    if (id !== null && id !== '') rememberRequest(id);
  }, [pathname, search]);
  return null;
}

/**
 * Layout route: renders its children for a signed-in user, else the login page in place. The context
 * of the outlet it is in tells whether there was a card of a sign-in link here before.
 */
export function RequireAuth() {
  const { status, sessionEnded } = useAuth();
  const { pathname, search } = useLocation();
  const hadCard = useOutletContext<boolean | undefined>() === true;
  const [wasIn, setWasIn] = useState(false);
  if (status === 'signed-in' && !wasIn) setWasIn(true);
  if (status === 'loading') {
    return (
      <div aria-busy="true" className="flex flex-col gap-3 p-6">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-8 w-48" />
        <Skeleton className="h-4 w-full max-w-md" />
      </div>
    );
  }
  if (status === 'signed-out') {
    const query = new URLSearchParams(search);
    query.delete('loginError'); // the failure of the previous attempt is not part of the target
    const rest = query.toString();
    return (
      <>
        <KeepConsentRequest pathname={pathname} search={search} />
        <LoginPage
          returnTo={rest ? `${pathname}?${rest}` : pathname}
          sessionEnded={sessionEnded}
          replaces={wasIn || hadCard}
        />
      </>
    );
  }
  return <Outlet />;
}

/** Admin-only content; members get "Access denied". Use inside `RequireAuth`. */
export function RequireAdmin({ children }: { children: ReactNode }) {
  const { me } = useAuth();
  if (me?.role !== 'admin') {
    return (
      <EmptyState title={strings.access.forbidden} description={strings.access.forbiddenHint} />
    );
  }
  return children;
}
