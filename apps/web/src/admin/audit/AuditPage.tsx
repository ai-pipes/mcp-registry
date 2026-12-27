import { AuditList, AuditQuery, type AuditEntry } from '@mcp/contracts';
import { useRef, useState } from 'react';
import { api } from '@/api/client.ts';
import { useServers, useUsers } from '@/api/queries.ts';
import { ListFilters } from '@/components/ListFilters.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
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
import { formatDateTime, formatLogTime } from '@/lib/format.ts';
import { isRowClick } from '@/lib/rowClick.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { FilterCombobox } from '../log/FilterCombobox.tsx';
import { LogCard } from '../log/LogCard.tsx';
import { LogResults } from '../log/LogResults.tsx';
import { readTime, timeBounds, writeTime, type TimeChoice } from '../log/logTime.ts';
import { useLogPeople } from '../log/people.ts';
import { TimeFilter } from '../log/TimeFilter.tsx';
import { useLogPages } from '../log/useLogPages.ts';
import { actionQuery, isCode, WHAT } from './actions.ts';
import { RecordDialog, type Told } from './RecordDialog.tsx';
import { actorOf, recordText } from './records.ts';

const t = strings.audit;

/** An empty string means any. */
interface Filters {
  actor: string;
  /** As `actionQuery` takes it. */
  action: string;
  time: TimeChoice;
}
const NAMES = ['actor', 'action'] as const;

/** What the server would refuse means any. */
function readFilters(params: URLSearchParams): Filters {
  const action = params.get('action') ?? '';
  return {
    // The server writes ids in lower case.
    actor: (AuditQuery.shape.actor.safeParse(params.get('actor')).data ?? '').toLowerCase(),
    action: Object.keys(actionQuery(action)).length > 0 ? action : '',
    time: readTime(params),
  };
}

function fetchRecords({ actor, action, time }: Filters) {
  return (cursor: AuditEntry | undefined, limit: number): Promise<AuditEntry[]> => {
    const query = new URLSearchParams({
      limit: String(limit),
      ...(actor && { actor }),
      ...actionQuery(action),
      ...timeBounds(time, new Date()),
      ...(cursor && { before: cursor.id }),
    });
    return api.get(`/api/audit?${query}`, AuditList);
  };
}

function RecordRow({
  entry,
  told: { what, target, who },
  onOpen,
}: {
  entry: AuditEntry;
  told: Told;
  /** `button` is what takes the focus when the record is closed. */
  onOpen: (button: HTMLElement | null) => void;
}) {
  const button = useRef<HTMLButtonElement>(null);
  const open = () => onOpen(button.current);
  const through = [entry.via && t.via[entry.via], entry.ip].filter(Boolean).join(', ');
  return (
    // The button is the way in for everyone; the row itself is only a larger target.
    <TableRow
      className="cursor-pointer"
      onClick={(e) => {
        if (isRowClick(e)) open();
      }}
    >
      <TableCell className="text-muted-foreground">
        <time dateTime={entry.at} title={formatDateTime(entry.at)}>
          {formatLogTime(entry.at)}
        </time>
      </TableCell>
      <TableCell
        title={who.id}
        className={cn(
          'whitespace-normal wrap-anywhere @min-[860px]:min-w-40',
          !who.person && 'text-muted-foreground',
        )}
      >
        <VisibleText text={who.name ?? who.id ?? ''} />
      </TableCell>
      <TableCell className="whitespace-normal wrap-anywhere @min-[860px]:min-w-72 @min-[1060px]:min-w-105">
        <button
          ref={button}
          type="button"
          aria-haspopup="dialog"
          className="text-left font-semibold underline-offset-4 hover:underline"
          onClick={open}
        >
          <VisibleText text={what} />
        </button>
        {target !== null && (
          <>
            {' '}
            <VisibleText text={target} />
          </>
        )}
      </TableCell>
      <TableCell
        data-label={t.columns.through}
        className="whitespace-normal wrap-anywhere text-muted-foreground"
      >
        {through || strings.common.empty}
      </TableCell>
    </TableRow>
  );
}

function RecordTable({
  records,
  tell,
  moving,
  onOpen,
}: {
  records: AuditEntry[];
  tell: (entry: AuditEntry) => Told;
  moving: boolean;
  onOpen: (entry: AuditEntry, button: HTMLElement | null) => void;
}) {
  return (
    <LogCard moving={moving}>
      <Table className="@min-[640px]:[--card-columns:2] @max-[860px]:table-stacked">
        <TableHeader>
          <TableRow>
            <TableHead>{t.columns.time}</TableHead>
            <TableHead>{t.columns.who}</TableHead>
            <TableHead>{t.columns.what}</TableHead>
            <TableHead>{t.columns.through}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {records.map((entry) => (
            <RecordRow
              key={entry.id}
              entry={entry}
              told={tell(entry)}
              onOpen={(button) => onOpen(entry, button)}
            />
          ))}
        </TableBody>
      </Table>
    </LogCard>
  );
}

/**
 * `/admin/audit`: the audit log, newest first. The filters are in the address: `actor`, `action` (all
 * changes, a group of actions or the code of one) and the time.
 */
export function AuditPage() {
  const { params, change } = useAddress();
  const filters = readFilters(params);
  const { actor, action, time } = filters;
  const edit = (to: (params: URLSearchParams) => void) =>
    change(to, { replace: false, preventScrollReset: true });
  const setFilter = (name: (typeof NAMES)[number], value: string) =>
    edit((p) => put(p, name, value));
  const clear = () =>
    edit((p) => {
      for (const name of NAMES) p.delete(name);
      writeTime(p, { time: '', from: '', to: '' });
    });
  const active = [actor, action, time.time].some((value) => value !== '');

  const users = useLoaded(useUsers());
  const servers = useLoaded(useServers());
  const log = useLogPages({
    // The choice of the time, not its bounds: they move with every request.
    queryKey: ['audit', filters],
    fetchPage: fetchRecords(filters),
  });
  const people = useLogPeople(users, {
    chosen: actor,
    ids: (log.rows ?? []).flatMap(({ actorId }) => actorId ?? []),
    answeredAt: log.loaded.updatedAt,
  });
  const names = {
    servers: new Map(servers.data?.map(({ slug, name }) => [slug, name])),
    people: people.names,
  };
  const tell = (entry: AuditEntry): Told => ({
    ...recordText(entry, names),
    who: {
      ...actorOf(entry, people.names, people.gone),
      id: entry.actorId === null ? undefined : people.titleOf(entry.actorId),
    },
  });

  // The record stays while its dialog goes.
  const [record, setRecord] = useState<{
    entry: AuditEntry;
    button: HTMLElement | null;
    open: boolean;
  } | null>(null);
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
          value={actor}
          options={people.options}
          onChange={(v) => setFilter('actor', v)}
        />
        <FilterCombobox
          label={t.columns.what}
          any={t.anything}
          value={action}
          options={WHAT}
          onChange={(v) => setFilter('action', v)}
          custom={(typed) => (isCode(typed) ? { value: typed, label: typed } : null)}
        />
        <TimeFilter value={time} onChange={(choice) => edit((p) => writeTime(p, choice))} />
      </ListFilters>
      <LogResults log={log} results={results} active={active} onClear={clear} texts={t}>
        {(records) => (
          <RecordTable
            records={records}
            tell={tell}
            moving={log.moving}
            onOpen={(entry, button) => setRecord({ entry, button, open: true })}
          />
        )}
      </LogResults>
      {record && (
        <RecordDialog
          entry={record.entry}
          told={tell(record.entry)}
          open={record.open}
          onClose={() => setRecord({ ...record, open: false })}
          finalFocus={() => focusAfterDialog(record.button, results)}
        />
      )}
    </div>
  );
}
