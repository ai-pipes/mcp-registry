import { CallList, CallOutcome, CallsQuery, type CallEntry, type ServerView } from '@mcp/contracts';
import { useRef } from 'react';
import { api } from '@/api/client.ts';
import { useServers, useUsers } from '@/api/queries.ts';
import { FilterSelect } from '@/components/FilterSelect.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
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
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { FilterCombobox } from '../log/FilterCombobox.tsx';
import { LogCard } from '../log/LogCard.tsx';
import { LogResults } from '../log/LogResults.tsx';
import { readTime, timeBounds, writeTime, type TimeChoice } from '../log/logTime.ts';
import { tellApart, useLogPeople } from '../log/people.ts';
import { TimeFilter } from '../log/TimeFilter.tsx';
import { useLogPages } from '../log/useLogPages.ts';
import { duration, resultTone } from './callRows.ts';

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

function serverOptions(servers: ServerView[], chosen: string) {
  const options = tellApart(servers.map(({ slug, name }) => ({ value: slug, name, detail: slug })));
  // The log outlives its servers, and the list may not be here yet: the slug stands for the name.
  if (chosen !== '' && !options.some(({ value }) => value === chosen)) {
    options.push({ value: chosen, label: chosen });
  }
  return options;
}

/** What an agent asked for: it may be anything, also nothing. */
const asked = (text: string) => (text === '' ? strings.common.empty : <VisibleText text={text} />);

function CallTable({
  calls,
  people,
  servers,
  moving,
}: {
  calls: CallEntry[];
  people: ReturnType<typeof useLogPeople>;
  /** The names by the slug. */
  servers: Map<string, string>;
  moving: boolean;
}) {
  return (
    <LogCard moving={moving}>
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
    </LogCard>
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
  const log = useLogPages({
    // The choice of the time, not its bounds: they move with every request.
    queryKey: ['calls', filters],
    fetchPage: fetchCalls(filters),
  });
  const people = useLogPeople(users, {
    chosen: user,
    ids: (log.rows ?? []).map(({ userId }) => userId),
    answeredAt: log.loaded.updatedAt,
  });
  const serverChoices = serverOptions(servers.data ?? [], server);

  const results = useRef<HTMLDivElement>(null);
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
          any={strings.log.anyone}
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
      <LogResults log={log} results={results} active={active} onClear={clear} texts={t}>
        {(calls) => (
          <CallTable
            calls={calls}
            people={people}
            moving={log.moving}
            servers={new Map(serverChoices.map(({ value, label }) => [value, label]))}
          />
        )}
      </LogResults>
    </div>
  );
}
