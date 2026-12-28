import { PlusIcon } from 'lucide-react';
import { useId, useMemo, useRef, useState, type FormEvent, type RefObject } from 'react';
import { isApiError } from '@/api/errors.ts';
import { useGroups, useServers, useUsers } from '@/api/queries.ts';
import { groupNames } from '@/admin/servers/serverList.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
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
import { put, useAddress } from '@/lib/address.ts';
import { focusAfterDialog } from '@/lib/focus.ts';
import { paginate, useListState } from '@/lib/listState.ts';
import { isRowClick } from '@/lib/rowClick.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { filterGroups, groupRows, type GroupRow, type Keeper } from './groupRows.ts';
import { GroupAlerts, GroupSheet, type GroupSources } from './GroupSheet.tsx';
import { useCreateGroup } from './mutations.ts';

const t = strings.groups;
const u = strings.users;

/** A refused name: invalid (422) or taken (409 `group_exists`); the server's text goes under the field. */
function refusedName(error: unknown): string | undefined {
  if (!isApiError(error)) return undefined;
  return error.status === 422 || error.code === 'group_exists' ? error.message : undefined;
}

/** "New group": a `local:` name. */
function CreateGroupDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const id = useId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const [name, setName] = useState('');
  const [empty, setEmpty] = useState(false);
  const create = useCreateGroup();
  const refused = create.isError ? refusedName(create.error) : undefined;
  const message = empty ? t.nameRequired : (refused ?? '');

  function change(next: boolean) {
    if (create.isPending) return;
    onOpenChange(next);
    if (!next) {
      setName('');
      setEmpty(false);
      create.reset();
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (name.trim() === '') {
      setEmpty(true);
      return;
    }
    setEmpty(false);
    create.mutate({ name: name.trim() }, { onSuccess: () => change(false) });
  }

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t.createTitle}</DialogTitle>
          <DialogDescription>{t.createHint}</DialogDescription>
        </DialogHeader>
        <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={id}>{t.name}</Label>
            <Input
              id={id}
              value={name}
              maxLength={100}
              autoComplete="off"
              placeholder={t.namePlaceholder}
              aria-invalid={message !== '' || undefined}
              aria-describedby={message !== '' ? `${errorId} ${hintId}` : hintId}
              onChange={(e) => setName(e.target.value)}
            />
            {message !== '' && (
              <p id={errorId} className="text-sm text-destructive">
                {message}
              </p>
            )}
            <p id={hintId} className="text-sm text-muted-foreground">
              {t.nameHint}
            </p>
          </div>
          {create.isError && refused === undefined && <ErrorAlert error={create.error} />}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={create.isPending}
              onClick={() => change(false)}
            >
              {strings.confirm.cancel}
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending ? t.submitting : t.submit}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

const KEEPER_LABELS: Record<Keeper, string> = t.keepers;
const KEEPERS = Object.entries(KEEPER_LABELS).map(([value, label]) => ({ value, label }));

/** The names of the servers in a cell, a long list cut. */
function ServersCell({ group, servers }: { group: GroupRow; servers: GroupSources['servers'] }) {
  if (servers.loading) return <Skeleton className="h-4 w-32" />;
  const known = servers.known !== undefined;
  const names = groupNames(group.servers.map(({ name }) => name)).join(' ');
  if (names === '') {
    return <span className="text-muted-foreground">{known ? t.noServer : u.groupsUnknown}</span>;
  }
  return (
    <>
      <VisibleText text={names} />
      {!known && <span className="text-muted-foreground"> {u.maybeMoreGroups}</span>}
    </>
  );
}

function GroupTable({
  groups,
  sources: { local, servers },
  results,
}: {
  groups: GroupRow[];
  sources: GroupSources;
  results: RefObject<HTMLElement | null>;
}) {
  const { params, change } = useAddress();
  const withGroup = (name: string) => {
    const next = new URLSearchParams(params);
    put(next, 'group', name);
    return next.toString();
  };
  return (
    <div className="@container overflow-hidden rounded-xl border bg-card">
      <Table className="@max-[700px]:table-stacked">
        <TableHeader>
          <TableRow>
            <TableHead>{t.columns.name}</TableHead>
            <TableHead>{t.columns.keptBy}</TableHead>
            <TableHead>{t.columns.members}</TableHead>
            <TableHead>{t.columns.servers}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {groups.map((group) => (
            // The link in the row is the way in for everyone; the row itself is only a larger target.
            <TableRow
              key={group.name}
              className="cursor-pointer"
              onClick={(e) => {
                if (!isRowClick(e)) return;
                change((p) => put(p, 'group', group.name), {
                  replace: false,
                  preventScrollReset: true,
                });
              }}
            >
              <TableCell className="whitespace-normal wrap-anywhere">
                <HandOverLink
                  heir={results}
                  to={{ search: withGroup(group.name) }}
                  preventScrollReset
                  data-group={group.name}
                  className="font-semibold underline-offset-4 hover:underline"
                >
                  <VisibleText text={group.name} />
                </HandOverLink>
              </TableCell>
              <TableCell data-label={t.columns.keptBy} className="text-muted-foreground">
                {KEEPER_LABELS[group.keeper]}
              </TableCell>
              <TableCell data-label={t.columns.members} className="tabular-nums">
                {group.members.length > 0 ? (
                  group.members.length
                ) : (
                  // Only a group of the gateway is there without members.
                  <span className="text-muted-foreground">
                    {local.known ? u.noGroups : u.groupsUnknown}
                  </span>
                )}
              </TableCell>
              <TableCell data-label={t.columns.servers} className="whitespace-normal wrap-anywhere">
                <ServersCell group={group} servers={servers} />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

/** `/admin/groups`: the groups of the gateway and those somebody has; `?group=` opens one. */
export function GroupsPage() {
  const users = useLoaded(useUsers());
  const local = useLoaded(useGroups());
  const servers = useLoaded(useServers());
  const sources = { users, local, servers };
  const [creating, setCreating] = useState(false);
  const results = useRef<HTMLDivElement>(null);
  const { params, change } = useAddress();
  const list = useListState({ kept: KEEPERS.map(({ value }) => value) });
  const rows = useMemo(
    () => groupRows(users.data ?? [], local.data ?? [], servers.data ?? []),
    [users.data, local.data, servers.data],
  );
  // The groups come from both. That there are none, or none such, only the latest of both can tell.
  const known = users.known !== undefined && local.known !== undefined;
  // Once an attempt has failed, the rest does not wait for the next.
  const waiting = [users, local].some((part) => part.loading && !part.retrying);
  const ready = !waiting && (users.data ?? local.data) !== undefined;
  const filled = ready && rows.length > 0;
  const { rows: page, ...paged } = paginate(
    filterGroups(rows, { q: list.q, kept: list.filters.kept }),
    list.page,
  );

  let body;
  /** What the status under the list says in place of "0 groups". */
  let nothing: string | undefined;
  if (!ready) {
    body = !(users.failure && local.failure) && (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  } else if (!filled) {
    body = known ? (
      <EmptyState title={t.empty} description={t.emptyHint} />
    ) : (
      <EmptyState title={t.partialEmpty} description={t.partialHint} />
    );
  } else if (page.length === 0) {
    const { nothingFound, nothingFoundHint } = strings.servers.list;
    if (!known) nothing = t.partialNothingFound;
    body = (
      <EmptyState
        title={nothing ?? nothingFound}
        description={known ? nothingFoundHint : t.partialHint}
        action={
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
        }
      />
    );
  } else {
    body = <GroupTable groups={page} sources={sources} results={results} />;
  }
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
      <GroupAlerts sources={sources} heir={results} />
      {filled && (
        <ListFilters
          search={{ label: t.search, value: list.q, onChange: list.setQ }}
          filters={[
            {
              name: 'kept',
              label: t.columns.keptBy,
              any: t.anyKeeper,
              value: list.filters.kept,
              options: KEEPERS,
              onChange: (v) => list.setFilter('kept', v),
            },
          ]}
          active={list.active}
          onClear={list.clear}
        />
      )}
      {/* Always there: it takes the focus of what goes from the page. */}
      <div
        ref={results}
        role="region"
        aria-label={strings.list.results}
        tabIndex={-1}
        className="flex flex-col gap-7 outline-none"
      >
        {body}
        {filled && (
          <ListPager
            {...paged}
            noun={known ? t.noun : t.nounLoaded}
            onPage={list.setPage}
            nothing={nothing}
          />
        )}
      </div>
      <CreateGroupDialog open={creating} onOpenChange={setCreating} />
      <GroupSheet
        name={params.get('group') ?? ''}
        rows={rows}
        sources={sources}
        finalFocus={(name) => {
          const links = results.current?.querySelectorAll<HTMLElement>('a[data-group]') ?? [];
          const link = Array.from(links).find((a) => a.dataset.group === name);
          return focusAfterDialog(link ?? null, results);
        }}
        onClose={(name) =>
          // An answer may close the panel late, when another group is open.
          change(
            (p) => {
              if (p.get('group') === name) p.delete('group');
            },
            { replace: true, preventScrollReset: true },
          )
        }
      />
    </div>
  );
}
