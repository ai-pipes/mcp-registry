import { type UserSummary } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '@/api/client.ts';
import { queryKeys, useUsers, useUserTokens } from '@/api/queries.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { TokenTable } from '@/tokens/TokenTable.tsx';
import { formatDateTime } from '@/lib/format.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.users;

function useSetDisabled() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, disabled }: { id: string; disabled: boolean }) =>
      api.post(`/api/users/${encodeURIComponent(id)}/disabled`, { disabled }),
    onSuccess: (_, { disabled }) => {
      notify.success(disabled ? t.disabledToast : t.enabledToast);
      return client.invalidateQueries({ queryKey: queryKeys.users });
    },
  });
}

function useRevokeUserToken(userId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete(`/api/tokens/${encodeURIComponent(id)}`),
    onSuccess: () => {
      notify.success(strings.tokens.revokedToast);
      return client.invalidateQueries({ queryKey: queryKeys.userTokens(userId) });
    },
  });
}

/** One person's tokens for an admin; the values are never known, only the summaries. */
function UserTokens({ user }: { user: UserSummary }) {
  const tokens = useUserTokens(user.id);
  const revoke = useRevokeUserToken(user.id);
  if (tokens.isError) return <ErrorAlert error={tokens.error} />;
  if (tokens.data === undefined) return <Skeleton className="h-16 w-full" />;
  if (tokens.data.length === 0) return <p className="text-muted-foreground">{t.noTokens}</p>;
  return (
    <TokenTable
      tokens={tokens.data}
      onRevoke={async (id) => {
        await revoke.mutateAsync(id);
      }}
    />
  );
}

function UserRow({ user }: { user: UserSummary }) {
  const setDisabled = useSetDisabled();
  const [showTokens, setShowTokens] = useState(false);
  return (
    <>
      <TableRow>
        <TableCell className="font-medium">{user.name}</TableCell>
        <TableCell>{user.email ?? strings.common.empty}</TableCell>
        <TableCell>
          {user.role === 'admin' ? strings.nav.roleAdmin : strings.nav.roleMember}
        </TableCell>
        <TableCell className="whitespace-normal text-xs">{user.groups.join(', ')}</TableCell>
        <TableCell>
          {user.lastLoginAt ? (
            <time dateTime={user.lastLoginAt}>{formatDateTime(user.lastLoginAt)}</time>
          ) : (
            <span className="text-muted-foreground">{strings.common.never}</span>
          )}
        </TableCell>
        <TableCell>
          <div className="flex flex-wrap gap-1">
            <Badge variant={user.disabled ? 'secondary' : 'outline'}>
              {user.disabled ? t.disabled : t.active}
            </Badge>
            {user.accessSuspendedAt !== null && (
              <Badge variant="destructive" title={t.suspendedHint}>
                {t.suspended}
              </Badge>
            )}
          </div>
        </TableCell>
        <TableCell className="text-right">
          <Button
            size="sm"
            variant="outline"
            className="mr-2"
            aria-expanded={showTokens}
            onClick={() => setShowTokens((open) => !open)}
          >
            {showTokens ? t.hideTokens : t.showTokens}
          </Button>
          {user.disabled ? (
            <Button
              size="sm"
              variant="outline"
              disabled={setDisabled.isPending}
              onClick={() => setDisabled.mutate({ id: user.id, disabled: false })}
            >
              {t.enable}
            </Button>
          ) : (
            <ConfirmDialog
              trigger={
                <Button size="sm" variant="outline">
                  {t.disable}
                </Button>
              }
              title={t.disableTitle(user.name)}
              description={t.disableDescription}
              confirmLabel={t.disable}
              destructive
              onConfirm={() => setDisabled.mutateAsync({ id: user.id, disabled: true })}
            />
          )}
        </TableCell>
      </TableRow>
      {showTokens && (
        <TableRow>
          <TableCell colSpan={7} className="whitespace-normal">
            <p className="mb-2 text-sm font-medium">{t.tokensOf(user.name)}</p>
            <UserTokens user={user} />
          </TableCell>
        </TableRow>
      )}
    </>
  );
}

/** `/admin/users`: people who have signed in, and the switch that disables an account. */
export function UsersPage() {
  const users = useUsers();
  let body;
  if (users.isError) body = <ErrorAlert error={users.error} />;
  else if (users.data === undefined) body = <Skeleton className="h-32 w-full" />;
  else if (users.data.length === 0) body = <p className="text-muted-foreground">{t.empty}</p>;
  else {
    body = (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t.columns.name}</TableHead>
            <TableHead>{t.columns.email}</TableHead>
            <TableHead>{t.columns.role}</TableHead>
            <TableHead>{t.columns.groups}</TableHead>
            <TableHead>{t.columns.lastLogin}</TableHead>
            <TableHead>{t.columns.status}</TableHead>
            <TableHead className="text-right">
              <span className="sr-only">{t.columns.actions}</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {users.data.map((u) => (
            <UserRow key={u.id} user={u} />
          ))}
        </TableBody>
      </Table>
    );
  }
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-4">
      <h1 className="text-2xl font-semibold">{t.title}</h1>
      {body}
    </div>
  );
}
