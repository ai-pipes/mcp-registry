import {
  CallList,
  CallOutcome,
  CallsQuery,
  type CallEntry,
  type ServerView,
  type UserSummary,
} from '@mcp/contracts';
import { useRef } from 'react';
import { api } from '@/api/client.ts';
import { queryKeys, useServers, useUsers } from '@/api/queries.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { FilterSelect } from '@/components/FilterSelect.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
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
import { put, useAddress } from '@/lib/address.ts';
import { formatDateTime, formatLogTime } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { useGone } from '@/lib/useGone.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { FilterCombobox } from '../log/FilterCombobox.tsx';
import { LogPager } from '../log/LogPager.tsx';
import { readTime, timeBounds, writeTime, type TimeChoice } from '../log/logTime.ts';
import { TimeFilter } from '../log/TimeFilter.tsx';
import { useLogPages } from '../log/useLogPages.ts';
import { duration, peopleOptions, resultTone, tellApart } from './callRows.ts';

const t = strings.calls;

/** Every call that did not work: which ones, the server knows. */
const FAILED = 'failed';
/** Any server, in older links. */
const ALL = '__all__';

const RESULTS = [
  { value: FAILED, label: t.didNotWork },
  ...CallOutcome.options.map((o) => ({ value: o, label: t.outcome[o] ?? o })),
];

/** An empty string means any. */
interface Filters {
  user: string;
  server: string;
  /** A `CallOutcome` or `FAILED`. */
  outcome: string;
  time: TimeChoice;
}
const NAMES = ['user', 'server', 'outcome'] as const;

/** What the server would refuse means any. */
function readFilters(params: URLSearchParams): Filters {
  const { user, server } = CallsQuery.shape;
  const slug = server.safeParse(params.get('server')).data ?? '';
  const outcome = params.get('outcome');
  return {
    // The server writes ids in lower case.
    user: (user.safeParse(params.get('user')).data ?? '').toLowerCase(),
    server: slug === ALL ? '' : slug,
    outcome: RESULTS.find(({ value }) => value === outcome)?.value ?? '',
    time: readTime(params),
  };
}

function fetchCalls({ user, server, outcome, time }: Filters) {
  return (cursor: CallEntry | undefined, limit: number): Promise<CallEntry[]> => {
    const query = new URLSearchParams({
      limit: String(limit),
      ...(user && { user }),
      ...(server && { server }),
      ...(outcome === FAILED ? { failed: 'true' } : outcome && { outcome }),
      ...timeBounds(time, new Date()),
      ...(cursor && { before: cursor.startedAt, beforeId: cursor.id }),
    });
    return api.get(`/api/calls?${query}`, CallList);
  };
}

/** The people for the filter and the rows, also those who are no longer there. */
function usePeople(users: Loaded<UserSummary[]>, chosen: string, calls: Loaded<CallEntry[]>) {
  const options = peopleOptions(users.data ?? []);
  const names = new Map(options.map(({ value, label }) => [value, label]));
  const missing = (id: string) => id !== '' && !names.has(id);
  const gone = useGone(users, {
    queryKey: queryKeys.users,
    answeredAt: calls.updatedAt,
    missing: missing(chosen) || (calls.data ?? []).some(({ userId }) => missing(userId)),
  });
  const nameOf = (id: string) => names.get(id) ?? (gone ? strings.overview.removedPerson : id);
  /** Tells apart those who have no name. */
  const titleOf = (id: string) => (missing(id) ? id : undefined);
  if (missing(chosen)) options.unshift({ value: chosen, label: nameOf(chosen), keywords: chosen });
  return { options, nameOf, titleOf };
}

function serverOptions(servers: ServerView[], chosen: string) {
  const options = tellApart(servers.map(({ slug, name }) => ({ value: slug, name, detail: slug })));
  // The log outlives its servers, and the list may not be here yet: the slug stands for the name.
  if (chosen !== '' && !options.some(({ value }) => value === chosen)) {
    options.push({ value: chosen, label: visibleText(chosen) });
  }
  return options;
}

/** What an agent asked for: it may be anything, also nothing. */
const asked = (text: string) => (text === '' ? strings.common.empty : <VisibleText text={text} />);

function CallTable({
  calls,
  people,
  servers,
}: {
  calls: CallEntry[];
  people: ReturnType<typeof usePeople>;
  /** The names by the slug. */
  servers: Map<string, string>;
}) {
  return (
    // A container: the room for the table decides whether it is one or a list of cards.
    <div className="@container overflow-hidden rounded-xl border bg-card">
      <Table className="@min-[640px]:[--card-columns:2] @max-[1060px]:table-stacked">
        <TableHeader>
          <TableRow>
            <TableHead>{t.columns.time}</TableHead>
            <TableHead>{t.columns.who}</TableHead>
            <TableHead>{t.columns.server}</TableHead>
            <TableHead>{t.columns.tool}</TableHead>
            <TableHead>{t.columns.result}</TableHead>
            <TableHead className="text-right">{t.columns.took}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {calls.map((call) => (
            <TableRow key={call.id}>
              <TableCell className="text-muted-foreground">
                <time dateTime={call.startedAt} title={formatDateTime(call.startedAt)}>
                  {formatLogTime(call.startedAt)}
                </time>
              </TableCell>
              <TableCell
                title={people.titleOf(call.userId)}
                className="whitespace-normal wrap-anywhere @min-[1060px]:min-w-40"
              >
                <VisibleText text={people.nameOf(call.userId)} />
              </TableCell>
              <TableCell
                title={visibleText(call.server)}
                className="font-semibold whitespace-normal wrap-anywhere @min-[1060px]:min-w-36"
              >
                {asked(servers.get(call.server) ?? call.server)}
              </TableCell>
              <TableCell className="font-mono text-[0.8125rem] whitespace-normal wrap-anywhere @min-[1100px]:min-w-55">
                {asked(call.tool)}
              </TableCell>
              <TableCell>
                <StatusLabel tone={resultTone(call.outcome)}>
                  {t.outcome[call.outcome] ?? call.outcome}
                </StatusLabel>
              </TableCell>
              <TableCell
                data-label={t.columns.took}
                className="text-right text-muted-foreground tabular-nums"
              >
                {duration(call.durationMs)}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

/**
 * `/admin/calls`: the call log, newest first. The filters are in the address: `user`, `server`,
 * `outcome` (one, or `failed` for all that did not work) and the time.
 */
export function CallsPage() {
  const { params, change } = useAddress();
  const filters = readFilters(params);
  const { user, server, outcome, time } = filters;
  const edit = (to: (params: URLSearchParams) => void) =>
    change(to, { replace: false, preventScrollReset: true });
  const setFilter = (name: (typeof NAMES)[number], value: string) =>
    edit((p) => put(p, name, value));
  const clear = () =>
    edit((p) => {
      for (const name of NAMES) p.delete(name);
      writeTime(p, { time: '', from: '', to: '' });
    });
  const active = [user, server, outcome, time.time].some((value) => value !== '');

  const users = useLoaded(useUsers());
  const servers = useLoaded(useServers());
  const { loaded, rows, stuck, ...pages } = useLogPages({
    // The choice of the time, not its bounds: they move with every request.
    queryKey: ['calls', filters],
    fetchPage: fetchCalls(filters),
  });
  const people = usePeople(users, user, loaded);
  const serverChoices = serverOptions(servers.data ?? [], server);

  const results = useRef<HTMLDivElement>(null);
  // An earlier answer without calls says nothing of now.
  const empty = loaded.known?.length === 0;
  return (
    <div className="mx-auto flex w-full max-w-[1132px] flex-col gap-7">
      <PageHeader title={t.title} description={t.hint} />
      <PartAlert
        part={users}
        failed={strings.overview.usersFailed}
        stale={strings.overview.usersStale}
        heir={results}
      />
      <PartAlert
        part={servers}
        failed={strings.overview.problems.serversFailed}
        stale={strings.overview.problems.serversStale}
        heir={results}
      />
      <ListFilters filters={[]} active={active} onClear={clear}>
        <FilterCombobox
          label={t.columns.who}
          any={t.anyone}
          value={user}
          options={people.options}
          onChange={(v) => setFilter('user', v)}
        />
        <FilterSelect
          label={t.columns.server}
          any={t.anyServer}
          value={server}
          options={serverChoices}
          onChange={(v) => setFilter('server', v)}
        />
        <FilterSelect
          label={t.columns.result}
          any={t.anyResult}
          value={outcome}
          options={RESULTS}
          onChange={(v) => setFilter('outcome', v)}
        />
        <TimeFilter value={time} onChange={(choice) => edit((p) => writeTime(p, choice))} />
      </ListFilters>
      <div
        ref={results}
        role="region"
        aria-label={strings.list.results}
        tabIndex={-1}
        // Not a control: it only holds the place, and the next Tab goes to the list.
        className="flex flex-col gap-7 outline-none"
      >
        {!stuck && <PartAlert part={loaded} failed={t.failed} stale={t.stale} heir={results} />}
        {loaded.loading && (
          <div role="status">
            <span className="sr-only">{strings.common.loading}</span>
            <Skeleton className="h-64 w-full rounded-xl" />
          </div>
        )}
        {rows && rows.length > 0 && (
          <CallTable
            calls={rows}
            people={people}
            servers={new Map(serverChoices.map(({ value, label }) => [value, label]))}
          />
        )}
        {empty &&
          (active ? (
            <EmptyState
              title={t.nothingFound}
              description={t.nothingFoundHint}
              action={
                <Button
                  variant="outline"
                  onClick={() => {
                    clear();
                    // This button disappears: the focus stays with the list.
                    results.current?.focus();
                  }}
                >
                  {t.clearFilters}
                </Button>
              }
            />
          ) : (
            <EmptyState title={t.empty} description={t.emptyHint} />
          ))}
        {/* By the buttons that turn the page: above the list nobody would see it. */}
        {stuck && <PartAlert part={loaded} failed={t.failed} stale={t.pageFailed} heir={results} />}
        <LogPager
          page={pages.page}
          count={empty ? 0 : rows?.length || undefined}
          hasOlder={pages.hasOlder}
          onNewer={pages.newer}
          onOlder={pages.older}
        />
      </div>
    </div>
  );
}
