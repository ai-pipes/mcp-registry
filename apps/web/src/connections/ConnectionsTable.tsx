import { ConnectCallbackError, StartConnectResponse, type ConnectionSummary } from '@mcp/contracts';
import { useMutation, useQueryClient, type UseQueryResult } from '@tanstack/react-query';
import { useEffect, useState, type FormEvent } from 'react';
import { useSearchParams } from 'react-router';
import { api } from '@/api/client.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { redirectTo } from '@/lib/navigate.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.connections;

/**
 * Whose connections a table manages: the REST base (`/api/connections` for the signed-in person,
 * `/api/users/:id/connections` for an admin managing a service account) and the query key of its
 * list, refreshed after every change.
 */
export interface ConnectionsTarget {
  base: string;
  listKey: readonly unknown[];
}

const serverPath = (target: ConnectionsTarget, server: string) =>
  `${target.base}/${encodeURIComponent(server)}`;

function useStartConnect(target: ConnectionsTarget) {
  return useMutation({
    mutationFn: async (server: string) => {
      const { url } = await api.post(
        `${serverPath(target, server)}/start`,
        undefined,
        StartConnectResponse,
      );
      redirectTo(url);
    },
  });
}

function useSavePat(target: ConnectionsTarget) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ server, token }: { server: string; token: string }) =>
      api.put(`${serverPath(target, server)}/pat`, { token }),
    onSuccess: () => client.invalidateQueries({ queryKey: target.listKey }),
  });
}

function useDisconnect(target: ConnectionsTarget) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (server: string) => api.delete(serverPath(target, server)),
    onSuccess: () => client.invalidateQueries({ queryKey: target.listKey }),
  });
}

function statusVariant(status: ConnectionSummary['status']) {
  if (status === 'ready') return 'default';
  return status === 'expired' ? 'destructive' : 'secondary';
}

/** Token input of a `pat_user` server. The typed value is dropped as soon as it is saved. */
function PatForm({
  connection,
  target,
}: {
  connection: ConnectionSummary;
  target: ConnectionsTarget;
}) {
  const [token, setToken] = useState('');
  const save = useSavePat(target);
  function submit(e: FormEvent) {
    e.preventDefault();
    if (token === '') return;
    save.mutate(
      { server: connection.server, token },
      {
        onSuccess: () => {
          setToken('');
          notify.success(t.tokenSaved(connection.name));
        },
      },
    );
  }
  return (
    <form className="flex flex-col gap-1" onSubmit={submit}>
      <div className="flex gap-2">
        <Input
          type="password"
          autoComplete="off"
          aria-label={t.tokenFor(connection.name)}
          placeholder={t.tokenHint}
          maxLength={4096}
          value={token}
          onChange={(e) => setToken(e.target.value)}
        />
        <Button
          type="submit"
          size="sm"
          aria-label={t.saveToken(connection.name)}
          disabled={save.isPending || token === ''}
        >
          {strings.common.save}
        </Button>
      </div>
      {save.isError && <ErrorAlert error={save.error} />}
    </form>
  );
}

function ConnectionRow({
  connection,
  target,
  onError,
}: {
  connection: ConnectionSummary;
  target: ConnectionsTarget;
  onError: (e: unknown) => void;
}) {
  const start = useStartConnect(target);
  const disconnect = useDisconnect(target);
  const { name, status } = connection;
  const oauth = connection.authKind === 'oauth_user';
  return (
    <TableRow>
      <TableCell className="font-medium">{name}</TableCell>
      <TableCell>
        <Badge variant={statusVariant(status)}>{t.status[status]}</Badge>
      </TableCell>
      <TableCell>
        <div className="flex flex-wrap items-start justify-end gap-2">
          {oauth ? (
            <Button
              size="sm"
              variant={status === 'ready' ? 'outline' : 'default'}
              aria-label={status === 'missing' ? t.connectAria(name) : t.reconnectAria(name)}
              disabled={start.isPending}
              onClick={() => start.mutate(connection.server, { onError })}
            >
              {status === 'missing' ? t.connect : t.reconnect}
            </Button>
          ) : (
            <div className="min-w-64 flex-1">
              <PatForm connection={connection} target={target} />
            </div>
          )}
          {status !== 'missing' && (
            <ConfirmDialog
              trigger={
                <Button size="sm" variant="outline" aria-label={t.disconnectAria(name)}>
                  {t.disconnect}
                </Button>
              }
              title={t.disconnectTitle(name)}
              description={t.disconnectDescription}
              confirmLabel={t.disconnect}
              destructive
              onConfirm={async () => {
                await disconnect.mutateAsync(connection.server);
                notify.success(t.disconnected(name));
              }}
            />
          )}
        </div>
      </TableCell>
    </TableRow>
  );
}

/** The rows of a non-empty list: name, status, and Connect / token field / Disconnect. */
export function ConnectionsTable({
  connections,
  target,
  onError,
}: {
  connections: ConnectionSummary[];
  target: ConnectionsTarget;
  onError: (e: unknown) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{strings.servers.columns.name}</TableHead>
          <TableHead>{strings.servers.columns.status}</TableHead>
          <TableHead className="text-right">
            <span className="sr-only">{strings.tokens.columns.actions}</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {connections.map((c) => (
          <ConnectionRow key={c.server} connection={c} target={target} onError={onError} />
        ))}
      </TableBody>
    </Table>
  );
}

const noTexts: Partial<Record<ConnectCallbackError, string>> = {};

/**
 * The OAuth callback lands on the page with `?connected=<server>` or `?error=<code>`: a toast
 * naming a server the list knows (never the raw text of the URL) or the returned error text, shown
 * once; then the query string is cleared. Returns the error text to show. `texts` replaces the
 * text of some codes on a page where they mean something else.
 */
export function useConnectCallback(
  connections: UseQueryResult<ConnectionSummary[]>,
  texts: Partial<Record<ConnectCallbackError, string>> = noTexts,
) {
  const [params, setParams] = useSearchParams();
  const [callbackError, setCallbackError] = useState<string | null>(null);
  const connectedSlug = params.get('connected');
  const errorCode = params.get('error');
  useEffect(() => {
    if (connectedSlug === null && errorCode === null) return;
    if (errorCode !== null) {
      const known = ConnectCallbackError.safeParse(errorCode);
      const code = known.success ? known.data : 'exchange_failed';
      setCallbackError(texts[code] ?? t.errors[code]);
    }
    if (connectedSlug !== null) {
      // Wait for the list to name the server, unless it is not read at all (a disabled account).
      if (connections.isPending && connections.fetchStatus !== 'idle') return;
      const name = connections.data?.find((c) => c.server === connectedSlug)?.name;
      if (name !== undefined) notify.success(t.connected(name));
    }
    setParams({}, { replace: true });
  }, [
    connectedSlug,
    errorCode,
    connections.data,
    connections.isPending,
    connections.fetchStatus,
    setParams,
    texts,
  ]);
  return callbackError;
}
