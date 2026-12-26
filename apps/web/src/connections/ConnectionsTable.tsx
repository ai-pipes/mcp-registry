import { ConnectCallbackError, type ConnectionSummary } from '@mcp/contracts';
import type { UseQueryResult } from '@tanstack/react-query';
import {
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type FormEvent,
  type RefObject,
} from 'react';
import { useSearchParams } from 'react-router';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { describeError, ErrorAlert } from '@/components/ErrorAlert.tsx';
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
import { useHandOverFocus } from '@/lib/focus.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { useDisconnect, useSavePat, useStartConnect, type ConnectionsTarget } from './mutations.ts';

const t = strings.connections;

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
  const [error, setError] = useState<string | null>(null);
  const save = useSavePat(target);
  function submit(e: FormEvent) {
    e.preventDefault();
    if (token === '') return;
    setError(null);
    save.mutate(
      { server: connection.server, token },
      {
        onSuccess: () => {
          setToken('');
          notify.success(t.tokenSaved(connection.name));
        },
        onError: (failure) => setError(describeError(failure)),
        onSettled: () => save.reset(), // it holds the token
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
      {error !== null && <ErrorAlert message={error} />}
    </form>
  );
}

/** Goes with the refresh after its own question: `heir` takes its focus then. */
function DisconnectButton({
  heir,
  ...props
}: ComponentProps<typeof Button> & { heir: RefObject<HTMLElement | null> }) {
  const button = useRef<HTMLButtonElement>(null);
  useHandOverFocus(button, heir);
  return <Button size="sm" variant="outline" {...props} ref={button} />;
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
  const actions = useRef<HTMLDivElement>(null);
  const { name, status } = connection;
  const oauth = connection.authKind === 'oauth_user';
  return (
    <TableRow>
      <TableCell className="font-medium">{name}</TableCell>
      <TableCell>
        <Badge variant={statusVariant(status)}>{t.status[status]}</Badge>
      </TableCell>
      <TableCell>
        <div
          ref={actions}
          tabIndex={-1}
          className="flex flex-wrap items-start justify-end gap-2 outline-none"
        >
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
                <DisconnectButton heir={actions} aria-label={t.disconnectAria(name)}>
                  {t.disconnect}
                </DisconnectButton>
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
 * once; then the two leave the address. Returns the error text to show. `texts` replaces the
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
    // Only its own two: the page may keep a search and filters there.
    setParams(
      (now) => {
        const rest = new URLSearchParams(now);
        rest.delete('connected');
        rest.delete('error');
        return rest;
      },
      { replace: true, preventScrollReset: true },
    );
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
