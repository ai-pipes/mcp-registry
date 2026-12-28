import type { UserSummary } from '@mcp/contracts';
import { useMemo, useRef, type ComponentProps, type ReactNode } from 'react';
import { Link, useNavigate } from 'react-router';
import { useGroups, useUsers } from '@/api/queries.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { FilterSelect } from '@/components/FilterSelect.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { StatusLabel, type StatusLabelProps } from '@/components/StatusLabel.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { TableCell, TableRow } from '@/components/ui/table';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useAddress } from '@/lib/address.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { paginate, useListState } from '@/lib/listState.ts';
import { isRowClick } from '@/lib/rowClick.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { FilterCombobox } from '../log/FilterCombobox.tsx';
import { groupNames } from '../servers/serverList.ts';
import {
  byName,
  filterPeople,
  groupOptions,
  NO_GROUP,
  personPath,
  personState,
  refusalOf,
  withAllGroups,
  type PersonState,
} from './people.ts';

const t = strings.users;

const STATE_LABELS: Record<PersonState, string> = t.states;
const TONES: Record<PersonState, StatusLabelProps['tone']> = {
  active: 'success',
  refused: 'warning',
  blocked: 'destructive',
  offByProvider: 'muted',
  off: 'muted',
};

const toOptions = (labels: Record<string, string>) =>
  Object.entries(labels).map(([value, label]) => ({ value, label }));
const values = (options: { value: string }[]) => options.map((o) => o.value);

/** What the lists of people and of service accounts differ in, besides their tables. */
const KINDS = {
  person: {
    texts: t,
    states: toOptions(t.states),
    roles: toOptions(t.roles),
    managers: toOptions(t.managers),
  },
  service: {
    texts: strings.serviceAccounts,
    // A service account never signs in, and no directory manages it.
    states: toOptions({ active: t.states.active, off: t.states.off }),
    roles: [],
    managers: [],
  },
};

export interface AccountListProps {
  kind: UserSummary['kind'];
  /** What else the table needs, for the message when it did not come. */
  alert?: Pick<ComponentProps<typeof PartAlert>, 'part' | 'failed' | 'stale'>;
  /**
   * The table of one page. The users have all of their groups in `groups`; without `groupsKnown`
   * these may be incomplete or out of date.
   */
  children: (users: UserSummary[], groupsKnown: boolean) => ReactNode;
}

/** The people, or the service accounts: search, filters and pages, all in the address. */
export function AccountList({ kind, alert, children }: AccountListProps) {
  const { texts, states, roles, managers } = KINDS[kind];
  const accounts = useLoaded(useUsers());
  const local = useLoaded(useGroups());
  const results = useRef<HTMLDivElement>(null);
  const { data } = accounts;
  const localGroups = local.data;
  const users = useMemo(
    () =>
      withAllGroups(
        // The server sends them in the order it first saw them.
        data?.filter((user) => user.kind === kind).toSorted(byName) ?? [],
        localGroups ?? [],
      ),
    [data, localGroups, kind],
  );
  const groups = groupOptions(users);
  const { params } = useAddress();
  const list = useListState({
    state: values(states),
    role: values(roles),
    managed: values(managers),
    // Any name: a group that nobody here has finds nobody, and must not turn into "any group".
    group: [params.get('group') ?? '', ...values(groups)],
  });
  const { group } = list.filters;
  // What the page denies rests on `known`: an earlier answer shows what it had, but says nothing of
  // what is not there now.
  const isKnown = accounts.known !== undefined;
  // A person's groups come from both lists.
  const groupsKnown = isKnown && local.known !== undefined;
  const found = filterPeople(users, { q: list.q, ...list.filters });
  // Who is in a group of the gateway, or in none at all, only the latest groups can tell.
  const cannotFilter =
    !groupsKnown && (group === NO_GROUP || (group.startsWith('local:') && found.length === 0));
  const { rows, ...paged } = paginate(cannotFilter ? [] : found, list.page);
  // The groups come with the people. Once an attempt has failed, the people do not wait for the next.
  const ready = data !== undefined && !(local.loading && !local.retrying);
  const filled = ready && users.length > 0;

  const clear = (
    <Button
      variant="outline"
      onClick={() => {
        list.clear();
        // This button disappears: the focus stays with the list.
        results.current?.focus();
      }}
    >
      {strings.log.clearFilters}
    </Button>
  );
  let body;
  /** What the status under the list says in place of "0 people". */
  let nothing: string | undefined;
  if (!ready) {
    body = !accounts.failure && (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  } else if (!filled) {
    body = isKnown ? (
      <EmptyState title={texts.empty} description={texts.emptyHint} />
    ) : (
      <EmptyState title={t.earlierEmpty} description={t.earlierHint} />
    );
  } else if (cannotFilter) {
    nothing = t.cannotFilter;
    body = <EmptyState title={nothing} description={t.cannotFilterHint} action={clear} />;
  } else if (rows.length === 0) {
    const { nothingFound, nothingFoundHint } = strings.servers.list;
    if (!isKnown) nothing = t.earlierNothingFound;
    body = (
      <EmptyState
        title={nothing ?? nothingFound}
        description={isKnown ? nothingFoundHint : t.earlierHint}
        action={clear}
      />
    );
  } else {
    body = children(rows, groupsKnown);
  }
  const roleFilter = {
    name: 'role',
    label: t.columns.role,
    any: t.anyRole,
    value: list.filters.role,
    options: roles,
    onChange: (v: string) => list.setFilter('role', v),
  };
  return (
    <>
      <PartAlert part={accounts} failed={texts.failed} stale={t.stale} heir={results} />
      {data && (
        <PartAlert
          part={local}
          failed={t.localGroupsFailed}
          stale={t.localGroupsStale}
          heir={results}
        />
      )}
      {data && alert && <PartAlert {...alert} heir={results} />}
      {filled && (
        <ListFilters
          search={{ label: texts.search, value: list.q, onChange: list.setQ }}
          filters={[
            {
              name: 'state',
              label: t.columns.state,
              any: t.anyState,
              value: list.filters.state,
              options: states,
              onChange: (v) => list.setFilter('state', v),
            },
            ...(roles.length > 0 ? [roleFilter] : []),
          ]}
          active={list.active}
          onClear={list.clear}
        >
          <FilterCombobox
            label={t.group}
            any={t.anyGroup}
            value={group}
            options={groups}
            onChange={(v) => list.setFilter('group', v)}
          />
          {managers.length > 0 && (
            <FilterSelect
              label={t.managedBy}
              any={t.managedByAnyone}
              value={list.filters.managed}
              options={managers}
              onChange={(v) => list.setFilter('managed', v)}
            />
          )}
        </ListFilters>
      )}
      {/* Always there: it takes the focus of the buttons that go with their message. */}
      <div
        ref={results}
        role="region"
        aria-label={strings.list.results}
        tabIndex={-1}
        className="flex flex-col gap-7 outline-none"
      >
        {body}
        {filled && (
          <ListPager {...paged} noun={texts.noun} onPage={list.setPage} nothing={nothing} />
        )}
      </div>
    </>
  );
}

/** A row that leads to the page of its account. */
export function AccountRow({ user, children }: { user: UserSummary; children: ReactNode }) {
  const navigate = useNavigate();
  return (
    // The link in the row is the way in for everyone; the row itself is only a larger target.
    <TableRow
      className="cursor-pointer"
      onClick={(e) => {
        if (isRowClick(e)) void navigate(personPath(user));
      }}
    >
      {children}
    </TableRow>
  );
}

export function NameCell({
  user,
  mark,
  detail,
}: {
  user: UserSummary;
  /** In place of a picture. */
  mark: ReactNode;
  detail: ReactNode;
}) {
  return (
    <TableCell className="whitespace-normal wrap-anywhere @min-[1060px]:min-w-68">
      <div className="flex items-center gap-2.5">
        {mark}
        <div className="min-w-0">
          <Link
            to={personPath(user)}
            title={visibleText(user.sub)}
            className="font-semibold underline-offset-4 hover:underline"
          >
            <VisibleText text={user.name} />
          </Link>
          <div className="text-[0.8125rem] text-muted-foreground">{detail}</div>
        </div>
      </div>
    </TableCell>
  );
}

/** The strongest thing that is true of the account. */
export function StateLabel({ user }: { user: UserSummary }) {
  const state = personState(user);
  return <StatusLabel tone={TONES[state]}>{STATE_LABELS[state]}</StatusLabel>;
}

export function StateCell({ user }: { user: UserSummary }) {
  return (
    <TableCell className="whitespace-normal">
      <span title={personState(user) === 'refused' ? refusalOf(user).short : undefined}>
        <StateLabel user={user} />
      </span>
      {user.directoryManaged === true && (
        <div className="text-[0.8125rem] text-muted-foreground" title={t.managedByIdpHint}>
          {t.managed}
        </div>
      )}
    </TableCell>
  );
}

export function GroupsCell({ user, known }: { user: UserSummary; known: boolean }) {
  const names = groupNames(user.groups).join(' ');
  return (
    <TableCell data-label={t.columns.groups} className="whitespace-normal wrap-anywhere">
      <VisibleText text={names} />
      {names === '' && (
        <span className="text-muted-foreground">{known ? t.noGroups : t.groupsUnknown}</span>
      )}
      {names !== '' && !known && (
        <span className="text-muted-foreground"> {t.maybeMoreGroups}</span>
      )}
    </TableCell>
  );
}
