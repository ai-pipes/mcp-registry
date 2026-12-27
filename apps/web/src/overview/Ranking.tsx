import type { CallsSummary, ServerView, UserSummary } from '@mcp/contracts';
import { useRef, type ReactNode, type RefObject } from 'react';
import { queryKeys } from '@/api/queries.ts';
import { Share } from '@/components/calls/Share.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { Panel, PANEL_ALERT, PanelLoading } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatCount } from '@/lib/count.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { useGone } from '@/lib/useGone.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.overview.ranking;

const SERVERS = 6;
const CALLERS = 5;
/** Above this part of its calls the failures of a row are red. Only a colour: which server is a problem is the server's rule. */
const RED_ABOVE = 0.2;

interface Row {
  key: string;
  name: string;
  /** Undefined for what is no longer there. */
  to?: string | undefined;
  calls: number;
  failed?: number;
  note?: string | undefined;
}

// A row is a line when its card has the room, else the bar and the note go under the name.
const LINE = 'col-span-full grid grid-cols-subgrid items-center gap-y-1 py-2.75';

function RowContent({ row: { name, calls, failed = 0, note }, most }: { row: Row; most: number }) {
  return (
    <>
      <span
        title={visibleText(name)}
        className="line-clamp-2 font-medium wrap-anywhere group-hover:underline"
      >
        <VisibleText text={name} />
      </span>
      <span className="text-right tabular-nums @min-[440px]:col-start-3 @min-[440px]:row-start-1">
        {formatCount(calls)}
      </span>
      <span className="col-span-full flex @min-[440px]:col-span-1 @min-[440px]:col-start-2 @min-[440px]:row-start-1">
        <Share calls={calls} failed={failed} most={most} />
      </span>
      {note !== undefined && (
        <span
          className={cn(
            'col-span-full text-[0.8125rem] text-muted-foreground @min-[440px]:col-span-1 @min-[440px]:col-start-4 @min-[440px]:row-start-1',
            failed > calls * RED_ABOVE && 'text-destructive',
          )}
        >
          {note}
        </span>
      )}
    </>
  );
}

function Rows({
  title,
  rows,
  heir,
}: {
  title: string;
  rows: Row[];
  heir: RefObject<HTMLElement | null>;
}) {
  const most = Math.max(...rows.map(({ calls }) => calls));
  return (
    <div className="@container px-4 pb-4 md:px-6">
      <ul
        role="list"
        aria-label={title}
        className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 @min-[440px]:grid-cols-[minmax(0,9.375rem)_minmax(2.5rem,1fr)_minmax(3.25rem,auto)_minmax(7rem,auto)] @min-[440px]:gap-x-3.5"
      >
        {rows.map((row) => {
          const content = <RowContent row={row} most={most} />;
          return (
            <li key={row.key} className="col-span-full grid grid-cols-subgrid not-first:border-t">
              {row.to === undefined ? (
                <div className={LINE}>
                  <span className="sr-only">
                    <VisibleText text={t.row(row.name, row.calls, row.note)} />
                  </span>
                  <div aria-hidden className="contents">
                    {content}
                  </div>
                </div>
              ) : (
                <HandOverLink
                  heir={heir}
                  to={row.to}
                  aria-label={visibleText(t.row(row.name, row.calls, row.note))}
                  className={cn(LINE, 'group rounded-sm')}
                >
                  {content}
                </HandOverLink>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

/** A sentence in place of the rows. */
function Unavailable({ children }: { children: string }) {
  return <p className="px-4 pb-5 text-[0.8125rem] text-muted-foreground md:px-6">{children}</p>;
}

function RankingPanel({
  title,
  all,
  to,
  page,
  children,
}: {
  title: string;
  all: string;
  to: string;
  page: RefObject<HTMLElement | null>;
  children: (panel: RefObject<HTMLElement | null>) => ReactNode;
}) {
  const panel = useRef<HTMLElement>(null);
  return (
    <Panel
      ref={panel}
      heir={page}
      title={title}
      action={
        <HandOverLink
          heir={panel}
          to={to}
          className={buttonVariants({ variant: 'outline', size: 'sm' })}
        >
          {all}
        </HandOverLink>
      }
    >
      {children(panel)}
    </Panel>
  );
}

function useServerRows(
  calls: CallsSummary['servers'],
  answeredAt: number,
  servers: Loaded<ServerView[]>,
): Row[] {
  const names = new Map(servers.data?.map(({ slug, name }) => [slug, name]));
  // A reference may be without a server.
  const listed = calls.filter(({ server }) => server !== '').slice(0, SERVERS);
  const gone = useGone(servers, {
    queryKey: queryKeys.servers,
    answeredAt,
    missing: listed.some(({ server }) => !names.has(server)),
  });
  return listed.map(({ server, calls: n, failed }) => {
    const name = names.get(server);
    return {
      key: server,
      // The log outlives its servers and also has names that an agent made up.
      name: name ?? (gone ? server : t.unknown),
      to: name === undefined ? undefined : `/admin/servers/${encodeURIComponent(server)}`,
      calls: n,
      failed,
      note: failed > 0 ? t.didNotWork(failed) : undefined,
    };
  });
}

/** The servers that everybody's agents called most in the last seven days. What failed to load is told beside the problems. */
export function MostUsedServers({
  calls,
  answeredAt,
  servers,
  page,
}: {
  calls: CallsSummary['servers'];
  answeredAt: number;
  servers: Loaded<ServerView[]>;
  page: RefObject<HTMLElement | null>;
}) {
  const rows = useServerRows(calls, answeredAt, servers);
  return (
    <RankingPanel
      title={t.servers}
      all={servers.known ? t.allServers(servers.known.length) : t.allServersUncounted}
      to="/admin/servers"
      page={page}
    >
      {(panel) => {
        if (servers.loading) return <PanelLoading />;
        if (!servers.data) return <Unavailable>{t.serversUnknown}</Unavailable>;
        if (rows.length === 0) return <Unavailable>{t.noServer}</Unavailable>;
        return <Rows title={t.servers} rows={rows} heir={panel} />;
      }}
    </RankingPanel>
  );
}

function useCallerRows(
  callers: CallsSummary['callers'],
  answeredAt: number,
  users: Loaded<UserSummary[]>,
): Row[] {
  const known = new Map(users.data?.map((user) => [user.id, user]));
  const listed = callers.slice(0, CALLERS);
  const gone = useGone(users, {
    queryKey: queryKeys.users,
    answeredAt,
    missing: listed.some(({ userId }) => !known.has(userId)),
  });
  return listed.map(({ userId, calls }) => {
    const user = known.get(userId);
    if (!user) {
      const name = gone ? strings.overview.removedPerson : t.unknown;
      return { key: userId, name, calls };
    }
    const service = user.kind === 'service';
    return {
      key: userId,
      name: user.name,
      // A person has no page of their own.
      to: service ? `/admin/service-accounts/${encodeURIComponent(userId)}` : '/admin/users',
      calls,
      note: service ? t.serviceAccount : undefined,
    };
  });
}

/** The people and service accounts whose agents called most in the last seven days. */
export function MostActiveCallers({
  callers,
  answeredAt,
  users,
  page,
}: {
  callers: CallsSummary['callers'];
  answeredAt: number;
  users: Loaded<UserSummary[]>;
  page: RefObject<HTMLElement | null>;
}) {
  const rows = useCallerRows(callers, answeredAt, users);
  return (
    <RankingPanel title={t.callers} all={t.allCalls} to="/admin/calls?time=7d" page={page}>
      {(panel) => (
        <>
          <PartAlert
            part={users}
            failed={strings.overview.usersFailed}
            stale={strings.overview.usersStale}
            heir={panel}
            className={PANEL_ALERT}
          />
          {users.loading && <PanelLoading />}
          {users.data && <Rows title={t.callers} rows={rows} heir={panel} />}
        </>
      )}
    </RankingPanel>
  );
}
