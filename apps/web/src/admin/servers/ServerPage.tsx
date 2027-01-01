import type { ServerView } from '@mcp/contracts';
import { useRef, useState, type ReactNode, type RefObject } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';
import { isNotFound } from '@/api/errors.ts';
import { useServer, useTools } from '@/api/queries.ts';
import { BackLink } from '@/components/BackLink.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { TabLinks } from '@/components/TabLinks.tsx';
import { buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { formatCount } from '@/lib/count.ts';
import { together, useLoaded } from '@/lib/useLoaded.ts';
import { useLeaveGuard } from '@/lib/useLeaveGuard.tsx';
import { strings } from '@/strings.ts';
import { AccessTab } from './AccessTab.tsx';
import { useUpdateTools } from './serverActions.ts';
import { ServerBars } from './ServerBars.tsx';
import { ServerHead } from './ServerHead.tsx';
import { SERVER_TABS, serverPath, type ServerTab } from './serverList.ts';
import { SettingsTab } from './SettingsTab.tsx';
import { ToolsTab } from './ToolsTab.tsx';
import { useAccessEdit } from './useAccessEdit.ts';
import { useChangeTools } from './useChangeTools.ts';
import { useSettingsEdit } from './useSettingsEdit.ts';

const t = strings.servers.page;
const LIST = '/admin/servers';

type Heir = RefObject<HTMLElement | null>;

const isTab = (v: string | null): v is ServerTab => SERVER_TABS.some((tab) => tab === v);

function ExistingServer({
  server,
  known,
  updatedAt,
  tools,
  heir,
}: {
  server: ServerView;
  known: ServerView | undefined;
  /** When `server` came. */
  updatedAt: number;
  tools: ReturnType<typeof useLoadedTools>;
  heir: Heir;
}) {
  const [params] = useSearchParams();
  const asked = params.get('tab');
  const tab = isTab(asked) ? asked : 'tools';
  const { update, updating, failure } = useUpdateTools(server, updatedAt);
  // These here, not in the tabs: what is typed or selected, and a change that runs, outlive a look at another tab.
  const change = useChangeTools(server.slug);
  const access = useAccessEdit(server);
  const settings = useSettingsEdit(server);
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const names = tools.data && new Set(tools.data.map(({ name }) => name));
  // Also while another tab is open: a tool that went is not selected when it comes back.
  if (names && [...picked].some((name) => !names.has(name))) {
    setPicked(new Set([...picked].filter((name) => names.has(name))));
  }
  // The search, the filters and the page of the tools, for the way back to them.
  const [toolsQuery, setToolsQuery] = useState('');
  const query = params.toString();
  if (asked === null && query !== toolsQuery) setToolsQuery(query);
  const pathTo = (name: ServerTab) => {
    if (name !== 'tools') return serverPath(server.slug, name);
    return `${serverPath(server.slug)}${toolsQuery && `?${toolsQuery}`}`;
  };
  const unsaved = { tools: false, access: access.dirty, settings: settings.dirty };
  const guard = useLeaveGuard({
    dirty: unsaved.access || unsaved.settings,
    doneRef: useRef(false),
  });
  const count = tools.data?.length ?? 0;
  return (
    <>
      <ServerHead
        server={server}
        known={known !== undefined}
        updating={updating}
        onUpdate={update}
        heir={heir}
      />
      <ServerBars
        server={server}
        known={known}
        failure={failure}
        updating={updating}
        savingKey={settings.saving && settings.value.secret !== ''}
        inSettings={tab === 'settings'}
        onUpdate={update}
        heir={heir}
      />
      <TabLinks
        label={t.tabsLabel}
        links={SERVER_TABS.map((name) => ({
          id: name,
          to: pathTo(name),
          label:
            name === 'tools' && count > 0 ? `${t.tabs.tools} ${formatCount(count)}` : t.tabs[name],
          mark: unsaved[name] ? t.unsaved : undefined,
          current: name === tab ? 'page' : undefined,
        }))}
      />
      {tab === 'tools' && (
        <ToolsTab
          server={server}
          known={known}
          tools={tools}
          change={change}
          picked={picked}
          setPicked={setPicked}
          heir={heir}
        />
      )}
      {tab === 'access' && (
        <AccessTab server={server} edit={access} tools={tools.known} heir={heir} />
      )}
      {tab === 'settings' && <SettingsTab server={server} edit={settings} heir={heir} />}
      {guard}
    </>
  );
}

const useLoadedTools = (slug: string) => useLoaded(useTools(slug), slug);

/** The server of the address, or why there is none to show. */
function ServerGate({ slug }: { slug: string }) {
  const server = useLoaded(useServer(slug), slug);
  const tools = useLoadedTools(slug);
  const page = useRef<HTMLDivElement>(null);
  const { data, known, failure, retry } = server;
  // What is shown although its refresh failed.
  const stale = together([server, tools].filter((part) => part.data !== undefined));
  let body: ReactNode;
  if (data) {
    body = (
      <>
        {stale.failure && (
          <ListAlert title={t.stale} error={stale.failure} {...stale.retry} results={page} />
        )}
        <ExistingServer
          server={data}
          known={known}
          updatedAt={server.updatedAt}
          tools={tools}
          heir={page}
        />
      </>
    );
  } else if (isNotFound(failure)) {
    body = (
      <EmptyState
        title={t.notFound}
        description={t.notFoundHint}
        action={
          <Link to={LIST} className={buttonVariants({ variant: 'outline' })}>
            {t.all}
          </Link>
        }
      />
    );
  } else if (failure) {
    body = <ListAlert title={t.failed} error={failure} {...retry} results={page} />;
  } else {
    body = (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  }
  return (
    <div
      ref={page}
      tabIndex={-1}
      className="mx-auto flex w-full max-w-[1132px] flex-col gap-7 outline-none"
    >
      <BackLink to={LIST}>{strings.servers.title}</BackLink>
      {body}
    </div>
  );
}

/** `/admin/servers/:slug`: one server with its tools, access and settings. */
export function ServerPage() {
  const { slug = '' } = useParams();
  return <ServerGate key={slug} slug={slug} />;
}
