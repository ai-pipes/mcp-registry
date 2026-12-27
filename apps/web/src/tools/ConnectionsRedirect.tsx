import { Navigate, useSearchParams } from 'react-router';
import { useConnections } from '@/api/queries.ts';
import { signInPlace } from '@/connections/signInPlace.ts';
import { ToolsLoading } from './ToolsPage.tsx';

/**
 * `/connections`, where a service sends the browser back and agents send a person to sign in: the
 * Tools page, with the answer of the service, or with the services that wait for a sign-in. An
 * answer to a sign-in that began on Home goes there.
 */
export function ConnectionsRedirect() {
  const [params] = useSearchParams();
  const connections = useConnections();
  const search = new URLSearchParams();
  for (const name of ['connected', 'error']) {
    const value = params.get(name);
    if (value !== null) search.set(name, value);
  }
  const home = search.size > 0 && signInPlace() !== null;
  if (search.size === 0) {
    if (connections.isPending) return <ToolsLoading />;
    if (connections.data?.some((c) => c.status !== 'ready')) search.set('show', 'need');
  }
  return <Navigate to={{ pathname: home ? '/' : '/catalog', search: search.toString() }} replace />;
}
