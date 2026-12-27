import type { ServerView, UserSummary } from '@mcp/contracts';
import { PlusIcon } from 'lucide-react';
import { useRef, type RefObject } from 'react';
import { CHANGE_ACTIONS } from '@/admin/audit/actions.ts';
import { serverState } from '@/admin/servers/serverList.ts';
import { useCallsSummary, useLastChanges, useUsers } from '@/api/queries.ts';
import { totals } from '@/components/calls/bar.ts';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { buttonVariants } from '@/components/ui/button';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { CompanyWeek } from './CompanyWeek.tsx';
import { LastChanges } from './LastChanges.tsx';
import { activeUsers, peopleUsing } from './people.ts';
import { ProblemList } from './ProblemList.tsx';
import { overviewView, type OverviewView } from './problems.ts';
import { MostActiveCallers, MostUsedServers } from './Ranking.tsx';
import { useProblems } from './useProblems.ts';

const t = strings.overview;

function headingOf(
  view: OverviewView,
  servers: ServerView[],
  users: UserSummary[] | undefined,
): { title: string; description?: string } {
  const h = t.headings;
  switch (view.kind) {
    case 'noServers':
      return { title: h.noServers, description: h.noServersHint };
    case 'allOff':
      return { title: h.allOff, description: h.allOffHint };
    case 'problems':
      return { title: h.problems(view.count), description: h.problemsHint };
    case 'calm': {
      const on = servers.filter((server) => serverState(server) !== 'off').length;
      const description = h.calmHint(on, servers.length - on, users && activeUsers(users));
      return { title: h.calm, description };
    }
    case 'loading':
    case 'unknown':
    default:
      return { title: t.title };
  }
}

/** What the page says first. `Overview` alone where nothing can be claimed. */
function OverviewHeader({
  view,
  servers,
  users,
  page,
}: {
  view: OverviewView;
  /** What is known of both. */
  servers: ServerView[];
  users: UserSummary[] | undefined;
  /** Takes the focus of what goes from the header. */
  page: RefObject<HTMLElement | null>;
}) {
  return (
    <PageHeader
      {...headingOf(view, servers, users)}
      actions={
        <HandOverLink
          heir={page}
          to="/admin/servers/new"
          className={buttonVariants({
            variant: view.kind === 'noServers' ? 'default' : 'outline',
          })}
        >
          <PlusIcon aria-hidden />
          {strings.servers.create}
        </HandOverLink>
      }
    />
  );
}

/** `/admin`: what is broken, how the gateway is used, what was changed lately. */
export function OverviewPage() {
  const { servers, failing, tokens, shown, known, loading } = useProblems({ enabled: true });
  const users = useLoaded(useUsers());
  const summary = useLoaded(useCallsSummary());
  const changes = useLoaded(useLastChanges(CHANGE_ACTIONS));
  const page = useRef<HTMLDivElement>(null);

  const view = overviewView({ servers: servers.known, problems: known, loading });
  // A gateway without servers has nothing to count or to rank.
  const inUse = view.kind !== 'noServers';
  const called = summary.data && totals(summary.data).calls > 0 ? summary.data : undefined;
  const coming = [servers, failing, tokens].some((part) => part.retrying);
  return (
    <div
      ref={page}
      role="group"
      aria-label={t.title}
      tabIndex={-1}
      // Not a control: it only takes the focus of what goes from the page.
      className="@container flex w-full flex-col gap-7 outline-none"
    >
      <OverviewHeader view={view} servers={servers.known ?? []} users={users.known} page={page} />
      {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
      <p role="status" className="text-sm text-muted-foreground empty:absolute">
        {coming && t.problems.coming}
      </p>
      <ProblemList
        problems={shown}
        now={new Date()}
        servers={servers}
        failing={failing}
        tokens={tokens}
        page={page}
      />
      {inUse && (
        <>
          <CompanyWeek
            summary={summary}
            people={users.known && called && peopleUsing(users.known, called.callers)}
            page={page}
          />
          {called && (
            <div className="grid gap-4 @min-[760px]:grid-cols-2">
              <MostUsedServers
                calls={called.servers}
                answeredAt={summary.updatedAt}
                servers={servers}
                page={page}
              />
              <MostActiveCallers
                callers={called.callers}
                answeredAt={summary.updatedAt}
                users={users}
                page={page}
              />
            </div>
          )}
          <LastChanges
            changes={changes}
            servers={servers}
            users={users}
            tellUsers={!called}
            page={page}
          />
        </>
      )}
    </div>
  );
}
