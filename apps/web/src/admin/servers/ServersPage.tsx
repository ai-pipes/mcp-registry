import type { ServerView } from '@mcp/contracts';
import { PlusIcon } from 'lucide-react';
import {
  Fragment,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type MouseEvent,
  type RefObject,
} from 'react';
import { Link, useNavigate } from 'react-router';
import { useServers } from '@/api/queries.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { StatusLabel, type StatusLabelProps } from '@/components/StatusLabel.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { formatDateTime, formatShortDateTime } from '@/lib/format.ts';
import { paginate, useListState } from '@/lib/listState.ts';
import { strings } from '@/strings.ts';
import {
  audienceOptions,
  filterServers,
  serverAudience,
  serverHost,
  serverState,
  type ServerState,
} from './serverList.ts';

const t = strings.servers.list;

const TONES: Record<ServerState, StatusLabelProps['tone']> = {
  working: 'success',
  failed: 'destructive',
  needsSignIn: 'warning',
  notUpdated: 'muted',
  off: 'muted',
};

const toOptions = (labels: Record<string, string>) =>
  Object.entries(labels).map(([value, label]) => ({ value, label }));
const STATES = toOptions(t.states);
const SIGN_INS = toOptions(t.signIn);
const values = (options: { value: string }[]) => options.map((o) => o.value);

function AddServer() {
  return (
    <Link to="/admin/servers/new" className={buttonVariants()}>
      <PlusIcon aria-hidden />
      {strings.servers.create}
    </Link>
  );
}

/** The API has the time of the last attempt only: after a failure it is not when the tools changed. */
function ToolsUpdated({ server: { lastSyncAt, lastSyncError } }: { server: ServerView }) {
  if (!lastSyncAt) return t.never;
  return (
    <>
      {lastSyncError && `${t.tried} `}
      <time dateTime={lastSyncAt} title={formatDateTime(lastSyncAt)} className="whitespace-nowrap">
        {formatShortDateTime(lastSyncAt)}
      </time>
    </>
  );
}

/** A plain click on the row itself: not on a control in it, and not the end of selecting text. */
function isRowClick(e: MouseEvent<HTMLElement>): boolean {
  return (
    e.button === 0 &&
    !(e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) &&
    !(e.target instanceof Element && e.target.closest('a, button')) &&
    window.getSelection()?.isCollapsed !== false
  );
}

function ServerRow({ server }: { server: ServerView }) {
  const navigate = useNavigate();
  const url = `/admin/servers/${encodeURIComponent(server.slug)}`;
  const state = serverState(server);
  return (
    // The link in the row is the way in for everyone; the row itself is only a larger target.
    <TableRow
      className="cursor-pointer"
      onClick={(e) => {
        if (isRowClick(e)) void navigate(url);
      }}
    >
      <TableCell className="whitespace-normal wrap-anywhere @min-[1060px]:min-w-66 @min-[1100px]:min-w-72">
        <div className="flex items-center gap-2.5">
          <span
            aria-hidden
            className="grid size-9 shrink-0 place-items-center rounded-md bg-muted text-[0.8125rem] font-medium"
          >
            {Array.from(server.name).slice(0, 2).join('').toUpperCase()}
          </span>
          <div className="min-w-0">
            <Link
              to={url}
              title={server.slug}
              className="font-semibold underline-offset-4 hover:underline"
            >
              {server.name}
            </Link>
            <div className="text-[0.8125rem] text-muted-foreground">{serverHost(server.url)}</div>
          </div>
        </div>
      </TableCell>
      <TableCell>
        <StatusLabel tone={TONES[state]}>{t.states[state]}</StatusLabel>
      </TableCell>
      <TableCell
        data-label={t.phone.access}
        className="whitespace-normal wrap-anywhere @min-[1060px]:min-w-36"
      >
        {serverAudience(server.access).map((part, i) => (
          // Moves to the next line whole; only a part longer than the column breaks inside.
          <Fragment key={i}>
            {i > 0 && ' '}
            <span className="inline-block max-w-full">{part}</span>
          </Fragment>
        ))}
      </TableCell>
      <TableCell
        data-label={t.phone.signIn}
        className="whitespace-normal @min-[1100px]:whitespace-nowrap"
      >
        {t.signIn[server.auth.kind]}
      </TableCell>
      <TableCell data-label={t.columns.tools} className="text-right tabular-nums">
        {server.toolCount}
      </TableCell>
      <TableCell data-label={t.phone.updated} className="whitespace-normal text-muted-foreground">
        <ToolsUpdated server={server} />
      </TableCell>
    </TableRow>
  );
}

function ServerTable({ servers }: { servers: ServerView[] }) {
  return (
    // A container: the room for the table decides whether it is one or a list of cards, and how much
    // of a cell stays on one line. In a wide card the name and the state are side by side on top.
    <div className="@container overflow-hidden rounded-xl border bg-card">
      <Table className="@min-[640px]:[--card-columns:2] @max-[1060px]:table-stacked">
        <TableHeader>
          <TableRow>
            <TableHead>{t.columns.server}</TableHead>
            <TableHead>{t.columns.state}</TableHead>
            <TableHead>{t.columns.access}</TableHead>
            <TableHead className="whitespace-normal @min-[1100px]:whitespace-nowrap">
              {t.columns.signIn}
            </TableHead>
            <TableHead className="text-right">{t.columns.tools}</TableHead>
            <TableHead>{t.columns.updated}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {servers.map((s) => (
            <ServerRow key={s.slug} server={s} />
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

type Results = RefObject<HTMLDivElement | null>;

/** Above the last list there is, when a refresh failed. Its button may go with the focus on it. */
function StaleAlert({
  results,
  ...alert
}: ComponentProps<typeof ErrorAlert> & { results: Results }) {
  const root = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const node = root.current;
    // Runs while the button is still on the page.
    return () => {
      if (node?.contains(document.activeElement)) results.current?.focus({ preventScroll: true });
    };
  }, [results]);
  return (
    <div ref={root}>
      <ErrorAlert title={t.stale} {...alert} />
    </div>
  );
}

/** The region of the results is there without servers too: it takes the focus of `StaleAlert`. */
function ServerList({ servers, results }: { servers: ServerView[]; results: Results }) {
  const empty = servers.length === 0;
  const access = audienceOptions(servers);
  const list = useListState({
    state: values(STATES),
    access: values(access),
    auth: values(SIGN_INS),
  });
  const { rows, ...paged } = paginate(
    filterServers(servers, { q: list.q, ...list.filters }),
    list.page,
  );
  return (
    <>
      {!empty && (
        <ListFilters
          search={{ label: t.search, value: list.q, onChange: list.setQ }}
          filters={[
            {
              name: 'state',
              label: t.columns.state,
              any: t.anyState,
              value: list.filters.state,
              options: STATES,
              onChange: (v) => list.setFilter('state', v),
            },
            {
              name: 'access',
              label: t.columns.access,
              any: t.anyAccess,
              value: list.filters.access,
              options: access,
              onChange: (v) => list.setFilter('access', v),
            },
            {
              name: 'auth',
              label: t.signInFilter,
              any: t.anySignIn,
              value: list.filters.auth,
              options: SIGN_INS,
              onChange: (v) => list.setFilter('auth', v),
            },
          ]}
          active={list.active}
          onClear={list.clear}
        />
      )}
      <div
        ref={results}
        role="region"
        aria-label={strings.list.results}
        tabIndex={-1}
        // Not a control: it only holds the place, and the next Tab goes to the first server.
        className="flex flex-col gap-7 outline-none"
      >
        {empty ? (
          <EmptyState
            title={strings.servers.empty}
            description={strings.servers.emptyHint}
            action={<AddServer />}
          />
        ) : rows.length > 0 ? (
          <ServerTable servers={rows} />
        ) : (
          <EmptyState
            title={t.nothingFound}
            description={t.nothingFoundHint}
            action={
              <Button
                variant="outline"
                onClick={() => {
                  list.clear();
                  // This button disappears: the focus stays with the list.
                  results.current?.focus();
                }}
              >
                {t.clearFilters}
              </Button>
            }
          />
        )}
        {!empty && <ListPager {...paged} noun={t.noun} onPage={list.setPage} />}
      </div>
    </>
  );
}

/** `/admin/servers`: all upstream servers. */
export function ServersPage() {
  const { data, error, errorUpdateCount, isFetching, refetch } = useServers();
  // A new attempt forgets the error at once; the message and its button stay until it ends.
  const [lastError, setLastError] = useState(error);
  if (error && error !== lastError) setLastError(error);

  const results = useRef<HTMLDivElement>(null);
  const alert = {
    onRetry: () => void refetch(),
    retrying: isFetching,
    failures: errorUpdateCount,
  };

  let body;
  // First what is loaded: a refresh that fails must not take the list away.
  if (data) {
    body = <ServerList servers={data} results={results} />;
  } else if (lastError) {
    body = <ErrorAlert error={lastError} {...alert} />;
  } else {
    body = (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  }
  return (
    <div className="mx-auto flex w-full max-w-[1132px] flex-col gap-7">
      <PageHeader
        title={strings.servers.title}
        description={t.description}
        // The empty state has the same link.
        actions={data?.length !== 0 && <AddServer />}
      />
      {data && error && <StaleAlert error={error} results={results} {...alert} />}
      {body}
    </div>
  );
}
