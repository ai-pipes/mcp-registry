import { type UserSummary } from '@mcp/contracts';
import { useState } from 'react';
import { useUsers, useUserTokens } from '@/api/queries.ts';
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
import { strings } from '@/strings.ts';
import { useRevokeUserToken, useSetDisabled, useUnlink } from './mutations.ts';
import { ServiceAccountsSection } from './ServiceAccountsSection.tsx';

const t = strings.users;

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

/**
 * Disable and Enable of a person the gateway keeps; for a person the identity provider keeps
 * (SCIM) they are the admin's Block and Unblock, a lock the provider cannot lift.
 */
function AccessButton({ user }: { user: UserSummary }) {
  const managed = user.directoryManaged === true;
  const setDisabled = useSetDisabled(
    managed
      ? { disabled: t.blockedToast, enabled: t.unblockedToast }
      : { disabled: t.disabledToast, enabled: t.enabledToast },
  );
  const lifts = managed ? user.blocked === true : user.disabled;
  if (lifts) {
    return (
      <Button
        size="sm"
        variant="outline"
        disabled={setDisabled.isPending}
        onClick={() => setDisabled.mutate({ id: user.id, disabled: false })}
      >
        {managed ? t.unblock : t.enable}
      </Button>
    );
  }
  const label = managed ? t.block : t.disable;
  return (
    <ConfirmDialog
      trigger={
        <Button size="sm" variant="outline">
          {label}
        </Button>
      }
      title={managed ? t.blockTitle(user.name) : t.disableTitle(user.name)}
      description={managed ? t.blockDescription : t.disableDescription}
      confirmLabel={label}
      destructive
      onConfirm={() => setDisabled.mutateAsync({ id: user.id, disabled: true })}
    />
  );
}

/**
 * Unlink of a person linked to the identity provider (SCIM): from then on the gateway manages
 * them; the provider links them again when it provisions them again.
 */
function UnlinkButton({ user }: { user: UserSummary }) {
  const unlink = useUnlink();
  return (
    <ConfirmDialog
      trigger={
        <Button size="sm" variant="outline" className="mr-2">
          {t.unlink}
        </Button>
      }
      title={t.unlinkTitle(user.name)}
      description={t.unlinkDescription}
      confirmLabel={t.unlinkConfirm}
      onConfirm={() => unlink.mutateAsync(user.id)}
    />
  );
}

function UserRow({ user }: { user: UserSummary }) {
  const [showTokens, setShowTokens] = useState(false);
  return (
    <>
      <TableRow>
        <TableCell>
          <div className="font-medium">{user.name}</div>
          <div className="font-mono text-xs text-muted-foreground" title={t.subTitle}>
            {user.sub}
          </div>
        </TableCell>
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
            {user.directoryManaged === true && user.blocked === true && (
              <Badge variant="destructive">{t.blocked}</Badge>
            )}
            {user.directoryManaged === true && (
              <Badge variant="outline" title={t.managedByIdpHint}>
                {t.managedByIdp}
              </Badge>
            )}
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
          {user.linked === true && <UnlinkButton user={user} />}
          <AccessButton user={user} />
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

/**
 * `/admin/users`: people who have signed in, and the switch that disables an account (blocks one
 * the identity provider keeps); below them
 * the service accounts (`kind: service`), which have their own page.
 */
export function UsersPage() {
  const users = useUsers();
  const people = users.data?.filter((u) => u.kind !== 'service');
  const accounts = users.data?.filter((u) => u.kind === 'service');
  let body;
  if (users.isError) body = <ErrorAlert error={users.error} />;
  else if (people === undefined) body = <Skeleton className="h-32 w-full" />;
  else if (people.length === 0) body = <p className="text-muted-foreground">{t.empty}</p>;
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
          {people.map((u) => (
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
      {accounts !== undefined && <ServiceAccountsSection accounts={accounts} />}
    </div>
  );
}
