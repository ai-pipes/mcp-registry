import { PlugIcon } from 'lucide-react';
import { useState } from 'react';
import { queryKeys, useConnections } from '@/api/queries.ts';
import { closesPage, showsError } from '@/api/queryClient.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { strings } from '@/strings.ts';
import { ConnectionsTable, useConnectCallback } from './ConnectionsTable.tsx';
import type { ConnectionsTarget } from './mutations.ts';

const t = strings.connections;

const own: ConnectionsTarget = { base: '/api/connections', listKey: queryKeys.connections };

/** `/connections`: the person's own credentials to the upstream servers that need them. */
export function ConnectionsPage() {
  const connections = useConnections();
  const [failure, setFailure] = useState<unknown>(null);
  const callbackError = useConnectCallback(connections);

  const closed = closesPage(connections);
  let body;
  if (closed) body = <ErrorAlert error={connections.error} />;
  else if (connections.data === undefined) body = <Skeleton className="h-32 w-full" />;
  else if (connections.data.length === 0) {
    body = <EmptyState icon={PlugIcon} title={t.empty} description={t.emptyHint} />;
  } else {
    body = <ConnectionsTable connections={connections.data} target={own} onError={setFailure} />;
  }

  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-4">
      <h1 className="text-2xl font-semibold">{t.title}</h1>
      <p className="text-sm text-muted-foreground">{t.hint}</p>
      {callbackError !== null && <ErrorAlert title={t.errorTitle} message={callbackError} />}
      {failure !== null && <ErrorAlert title={t.errorTitle} error={failure} />}
      {/* Above the list, not in its place: a token may be typed there. */}
      {!closed && showsError(connections) && <ErrorAlert error={connections.error} />}
      {body}
    </div>
  );
}
