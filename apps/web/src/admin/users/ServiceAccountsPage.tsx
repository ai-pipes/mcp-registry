import type { ExpiringServiceTokens, UserSummary } from '@mcp/contracts';
import { BotIcon, PlusIcon } from 'lucide-react';
import { useState } from 'react';
import { useExpiringTokens } from '@/api/queries.ts';
import { PageHeader } from '@/components/PageHeader.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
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
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDay } from '@/lib/format.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { AccountList, AccountRow, GroupsCell, NameCell, StateCell } from './AccountList.tsx';
import { CreateServiceAccountDialog } from './CreateServiceAccountDialog.tsx';

const t = strings.serviceAccounts;
const columns = strings.users.columns;

/** What to know of the tokens of one account. `tokens` are the ones to look at, of all accounts. */
function TokenNotes({
  account,
  tokens,
}: {
  account: UserSummary;
  tokens: Loaded<ExpiringServiceTokens>;
}) {
  // They were revoked with it.
  if (account.disabled) return t.tokenNotes.none;
  if (tokens.loading) return <Skeleton className="h-4 w-32" />;
  const now = Date.now();
  const dates = (tokens.data ?? [])
    .filter(({ userId }) => userId === account.id)
    .map(({ expiresAt }) => expiresAt)
    .toSorted((a, b) => Date.parse(a) - Date.parse(b));
  const expiring = dates.filter((date) => Date.parse(date) > now);
  const expired = dates.length - expiring.length;
  // An earlier answer without a token of this account says nothing of now.
  if (dates.length === 0) return tokens.known ? t.tokenNotes.noneSoon : strings.common.empty;
  return (
    <span className="inline-flex flex-col items-start">
      {expired > 0 && <StatusLabel tone="destructive">{t.tokenNotes.expired(expired)}</StatusLabel>}
      {expiring[0] && (
        <StatusLabel tone="warning">
          {t.tokenNotes.expiring(expiring.length, formatDay(expiring[0]))}
        </StatusLabel>
      )}
    </span>
  );
}

/** `/admin/service-accounts`: the accounts of bots and CI jobs. */
export function ServiceAccountsPage() {
  const [creating, setCreating] = useState(false);
  const tokens = useLoaded(useExpiringTokens());
  return (
    <div className="mx-auto flex w-full max-w-[1132px] flex-col gap-7">
      <PageHeader
        title={t.title}
        description={t.description}
        actions={
          <Button onClick={() => setCreating(true)}>
            <PlusIcon aria-hidden />
            {t.create}
          </Button>
        }
      />
      <AccountList
        kind="service"
        alert={{
          part: tokens,
          failed: strings.overview.problems.tokensFailed,
          stale: strings.overview.problems.tokensStale,
        }}
      >
        {(accounts, groupsKnown) => (
          <div className="@container overflow-hidden rounded-xl border bg-card">
            <Table className="@min-[640px]:[--card-columns:2] @max-[800px]:table-stacked">
              <TableHeader>
                <TableRow>
                  <TableHead>{columns.name}</TableHead>
                  <TableHead>{columns.state}</TableHead>
                  <TableHead>{columns.groups}</TableHead>
                  <TableHead>{t.tokensColumn}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {accounts.map((account) => (
                  <AccountRow key={account.id} user={account}>
                    <NameCell
                      user={account}
                      mark={
                        <span
                          aria-hidden
                          className="grid size-9 shrink-0 place-items-center rounded-md bg-muted"
                        >
                          <BotIcon className="size-4.5" />
                        </span>
                      }
                      detail={
                        <span className="font-mono">
                          <VisibleText text={account.sub} />
                        </span>
                      }
                    />
                    <StateCell user={account} />
                    <GroupsCell user={account} known={groupsKnown} />
                    <TableCell data-label={t.tokensColumn} className="text-muted-foreground">
                      <TokenNotes account={account} tokens={tokens} />
                    </TableCell>
                  </AccountRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </AccountList>
      <CreateServiceAccountDialog open={creating} onOpenChange={setCreating} />
    </div>
  );
}
