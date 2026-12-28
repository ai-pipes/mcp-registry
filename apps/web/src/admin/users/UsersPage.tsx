import type { UserSummary } from '@mcp/contracts';
import { PageHeader } from '@/components/PageHeader.tsx';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDateTime, formatShortDateTime } from '@/lib/format.ts';
import { initials } from '@/lib/initials.ts';
import { strings } from '@/strings.ts';
import { AccountList, AccountRow, GroupsCell, NameCell, StateCell } from './AccountList.tsx';

const t = strings.users;

function PersonRow({ user, groupsKnown }: { user: UserSummary; groupsKnown: boolean }) {
  return (
    <AccountRow user={user}>
      <NameCell
        user={user}
        mark={
          <span
            aria-hidden
            className="grid size-9 shrink-0 place-items-center rounded-full bg-muted text-[0.8125rem] font-semibold"
          >
            {initials(user.name)}
          </span>
        }
        detail={
          user.email ? (
            <VisibleText text={user.email} />
          ) : (
            <span className="font-mono" title={t.subTitle}>
              <VisibleText text={user.sub} />
            </span>
          )
        }
      />
      <StateCell user={user} />
      <TableCell data-label={t.columns.role}>{t.roles[user.role]}</TableCell>
      <GroupsCell user={user} known={groupsKnown} />
      <TableCell data-label={t.columns.lastLogin} className="text-muted-foreground">
        {user.lastLoginAt ? (
          <time dateTime={user.lastLoginAt} title={formatDateTime(user.lastLoginAt)}>
            {formatShortDateTime(user.lastLoginAt)}
          </time>
        ) : (
          t.never
        )}
      </TableCell>
    </AccountRow>
  );
}

/** `/admin/users`: the people. The service accounts have a list of their own. */
export function UsersPage() {
  return (
    <div className="mx-auto flex w-full max-w-[1132px] flex-col gap-7">
      <PageHeader title={t.title} description={t.description} />
      <AccountList kind="person">
        {(people, groupsKnown) => (
          <div className="@container overflow-hidden rounded-xl border bg-card">
            <Table className="@min-[640px]:[--card-columns:2] @max-[1060px]:table-stacked">
              <TableHeader>
                <TableRow>
                  <TableHead>{t.columns.name}</TableHead>
                  <TableHead>{t.columns.state}</TableHead>
                  <TableHead>{t.columns.role}</TableHead>
                  <TableHead>{t.columns.groups}</TableHead>
                  <TableHead>{t.columns.lastLogin}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {people.map((user) => (
                  <PersonRow key={user.id} user={user} groupsKnown={groupsKnown} />
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </AccountList>
    </div>
  );
}
