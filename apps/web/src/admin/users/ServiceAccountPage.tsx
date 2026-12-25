import type { SetGroupsRequest, UserSummary } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { ArrowLeftIcon, PlusIcon } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';
import { Link, useParams } from 'react-router';
import { AgentStateBadge } from '@/admin/ecosystem/AgentStateBadge.tsx';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys, useUserConnections, useUsers, useUserTokens } from '@/api/queries.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import {
  ConnectionsTable,
  useConnectCallback,
  type ConnectionsTarget,
} from '@/connections/ConnectionsTable.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { CreateTokenDialog } from '@/tokens/CreateTokenDialog.tsx';
import { useTokenRotation } from '@/tokens/RotateTokenDialog.tsx';
import { TokenTable, isLive } from '@/tokens/TokenTable.tsx';
import { formatGroups, parseGroups } from './groups.ts';
import { useRevokeUserToken, useSetDisabled } from './mutations.ts';

const t = strings.serviceAccounts;

function useSetGroups(id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: SetGroupsRequest) =>
      api.put(`/api/users/${encodeURIComponent(id)}/groups`, body),
    onSuccess: () => {
      notify.success(t.groupsSavedToast);
      return client.invalidateQueries({ queryKey: queryKeys.users });
    },
  });
}

/** The groups as one comma-separated line, saved whole (`PUT /api/users/:id/groups`). */
function GroupsEditor({ account }: { account: UserSummary }) {
  const id = useId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const [text, setText] = useState(formatGroups(account.groups));
  const save = useSetGroups(account.id);
  // A refused group (422) is shown under the field; other failures above the page's sections.
  const refused = save.isError && isApiError(save.error) && save.error.status === 422;

  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate({ groups: parseGroups(text) });
  }

  return (
    <form className="flex flex-col gap-2" noValidate onSubmit={submit}>
      <Label htmlFor={id}>{t.groups}</Label>
      <div className="flex flex-wrap gap-2">
        <Input
          id={id}
          className="max-w-md"
          value={text}
          placeholder={t.groupsPlaceholder}
          aria-invalid={refused || undefined}
          aria-describedby={refused ? `${hintId} ${errorId}` : hintId}
          onChange={(e) => setText(e.target.value)}
        />
        <Button type="submit" variant="outline" disabled={save.isPending}>
          {save.isPending ? t.savingGroups : t.saveGroups}
        </Button>
      </div>
      <p id={hintId} className="text-sm text-muted-foreground">
        {t.groupsHint}
      </p>
      {refused && (
        <p id={errorId} className="text-sm text-destructive">
          {save.error.message}
        </p>
      )}
      {save.isError && !refused && <ErrorAlert error={save.error} />}
    </form>
  );
}

/** The account's tokens: the list (revocable) and "Create token", whose value is shown once. */
function ServiceAccountTokens({ account }: { account: UserSummary }) {
  const tokens = useUserTokens(account.id);
  const revoke = useRevokeUserToken(account.id);
  const now = new Date();
  const rotation = useTokenRotation(
    queryKeys.userTokens(account.id),
    (token) => !account.disabled && isLive(token, now),
  );
  const [open, setOpen] = useState(false);
  let body;
  if (tokens.isError) body = <ErrorAlert error={tokens.error} />;
  else if (tokens.data === undefined) body = <Skeleton className="h-16 w-full" />;
  else if (tokens.data.length === 0)
    body = <p className="text-muted-foreground">{strings.users.noTokens}</p>;
  else {
    body = (
      <TokenTable
        tokens={tokens.data}
        now={now}
        actions={rotation.actions}
        onRevoke={async (tokenId) => {
          await revoke.mutateAsync(tokenId);
        }}
      />
    );
  }
  return (
    <section aria-labelledby={`${account.id}-tokens`} className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id={`${account.id}-tokens`} className="text-lg font-semibold">
          {t.tokens}
        </h2>
        {!account.disabled && (
          <Button onClick={() => setOpen(true)}>
            <PlusIcon aria-hidden />
            {strings.tokens.create}
          </Button>
        )}
      </div>
      {body}
      {rotation.dialog}
      <CreateTokenDialog
        open={open}
        onOpenChange={setOpen}
        path={`/api/users/${encodeURIComponent(account.id)}/tokens`}
        listKey={queryKeys.userTokens(account.id)}
      />
    </section>
  );
}

/**
 * The account's connections (`/api/users/:id/connections`): the same table as `/connections`,
 * managed by the admin. The OAuth callback returns here with `?connected=` or `?error=`; for a
 * disabled account (which has no connections to list) only that error is shown.
 */
function ServiceAccountConnections({ account }: { account: UserSummary }) {
  const connections = useUserConnections(account.id, { enabled: !account.disabled });
  const [failure, setFailure] = useState<unknown>(null);
  const callbackError = useConnectCallback(connections, t.connectErrors);
  const callbackAlert = callbackError !== null && (
    <ErrorAlert title={strings.connections.errorTitle} message={callbackError} />
  );
  if (account.disabled) return callbackAlert;
  const target: ConnectionsTarget = {
    base: `/api/users/${encodeURIComponent(account.id)}/connections`,
    listKey: queryKeys.userConnections(account.id),
  };
  let body;
  if (connections.isError) body = <ErrorAlert error={connections.error} />;
  else if (connections.data === undefined) body = <Skeleton className="h-16 w-full" />;
  else if (connections.data.length === 0)
    body = <p className="text-muted-foreground">{t.noConnections}</p>;
  else
    body = <ConnectionsTable connections={connections.data} target={target} onError={setFailure} />;
  return (
    <section aria-labelledby={`${account.id}-connections`} className="flex flex-col gap-2">
      <h2 id={`${account.id}-connections`} className="text-lg font-semibold">
        {t.connections}
      </h2>
      <p className="text-sm text-muted-foreground">{t.connectionsHint}</p>
      {callbackAlert}
      {failure !== null && <ErrorAlert title={strings.connections.errorTitle} error={failure} />}
      {body}
    </section>
  );
}

function DisableSwitch({ account }: { account: UserSummary }) {
  const setDisabled = useSetDisabled({ disabled: t.disabledToast, enabled: t.enabledToast });
  if (account.disabled) {
    return (
      <Button
        variant="outline"
        disabled={setDisabled.isPending}
        onClick={() => setDisabled.mutate({ id: account.id, disabled: false })}
      >
        {strings.users.enable}
      </Button>
    );
  }
  return (
    <ConfirmDialog
      trigger={<Button variant="outline">{strings.users.disable}</Button>}
      title={t.disableTitle(account.name)}
      description={t.disableDescription}
      confirmLabel={strings.users.disable}
      destructive
      onConfirm={() => setDisabled.mutateAsync({ id: account.id, disabled: true })}
    />
  );
}

/**
 * `/admin/service-accounts/:id`: one service account (read from `GET /api/users`): its groups,
 * its tokens and the switch that disables it.
 */
export function ServiceAccountPage() {
  const { id = '' } = useParams();
  const users = useUsers();
  const back = (
    <Link
      to="/admin/users"
      className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:underline"
    >
      <ArrowLeftIcon aria-hidden className="size-4" />
      {t.back}
    </Link>
  );
  let body;
  if (users.isError) body = <ErrorAlert error={users.error} />;
  else if (users.data === undefined) body = <Skeleton className="h-32 w-full" />;
  else {
    const account = users.data.find((u) => u.id === id && u.kind === 'service');
    if (account === undefined) body = <EmptyState title={t.notFound} />;
    else {
      body = (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h1 className="text-2xl font-semibold">{account.name}</h1>
            <DisableSwitch account={account} />
          </div>
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
            <dt className="text-muted-foreground">{t.sub}</dt>
            <dd className="font-mono">{account.sub}</dd>
            <dt className="text-muted-foreground">{t.status}</dt>
            <dd className="flex flex-wrap gap-1">
              <Badge variant={account.disabled ? 'secondary' : 'outline'}>
                {account.disabled ? strings.users.disabled : strings.users.active}
              </Badge>
              {account.ecosystemManaged === true && (
                <Badge variant="outline">{t.ecosystemManagedBadge}</Badge>
              )}
              <AgentStateBadge state={account.ecosystemState} />
            </dd>
            {account.ecosystemManaged === true && (
              <>
                <dt className="text-muted-foreground">{t.ecosystemGroupsLabel}</dt>
                <dd>{account.ecosystemGroups?.join(', ') || t.noGroups}</dd>
              </>
            )}
          </dl>
          <GroupsEditor key={formatGroups(account.groups)} account={account} />
          <ServiceAccountTokens account={account} />
          <ServiceAccountConnections account={account} />
        </>
      );
    }
  }
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-4">
      {back}
      {body}
    </div>
  );
}
