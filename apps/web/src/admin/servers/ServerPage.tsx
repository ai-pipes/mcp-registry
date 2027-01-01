import type { ServerView } from '@mcp/contracts';
import { useRef, useState, type ReactNode, type RefObject } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { isApiError } from '@/api/errors.ts';
import { useServer, useTools } from '@/api/queries.ts';
import { BackLink } from '@/components/BackLink.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { TabLinks } from '@/components/TabLinks.tsx';
import { buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { formatCount } from '@/lib/count.ts';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { together, useLoaded } from '@/lib/useLoaded.ts';
import { useLeaveGuard } from '@/lib/useLeaveGuard.tsx';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { AccessTab } from './AccessTab.tsx';
import { useSetStatus, useUpdateTools } from './serverActions.ts';
import { ServerBars } from './ServerBars.tsx';
import { ServerForm } from './ServerForm.tsx';
import { ServerHead } from './ServerHead.tsx';
import { SERVER_TABS, serverPath, type ServerTab } from './serverList.ts';
import { ToolsTab } from './ToolsTab.tsx';
import { useAccessEdit } from './useAccessEdit.ts';
import { useChangeTools } from './useChangeTools.ts';

const t = strings.servers.page;
const LIST = '/admin/servers';

type Heir = RefObject<HTMLElement | null>;

const SECTION = cn(CARD, 'flex max-w-[760px] flex-col gap-4 px-4 py-5 md:px-6');

function TurnOff({ server: { slug, name, status }, heir }: { server: ServerView; heir: Heir }) {
  const { mutateAsync } = useSetStatus(slug);
  const [asking, setAsking] = useState(false);
  const finalFocus = useReturnFocus(asking, heir);
  return (
    <>
      {status === 'active' && (
        <section className={SECTION}>
          <div>
            <h2 className={PANEL_TITLE}>{t.turnOffTitle}</h2>
            <p className="mt-1 text-muted-foreground">{t.turnOffHint}</p>
          </div>
          <HandOverButton
            heir={heir}
            size="default"
            variant="outline"
            className="self-start text-destructive"
            onClick={() => setAsking(true)}
          >
            {t.turnOff}
          </HandOverButton>
        </section>
      )}
      {/* Outside the section, which goes with the refresh before the question has closed. */}
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={visibleText(t.turnOffQuestion(name))}
        description={t.turnOffDescription}
        confirmLabel={t.turnOff}
        destructive
        finalFocus={finalFocus}
        onConfirm={() => mutateAsync('disabled')}
      />
    </>
  );
}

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
  const asked = useSearchParams()[0].get('tab');
  const tab = isTab(asked) ? asked : 'tools';
  const { update, updating, failure } = useUpdateTools(server, updatedAt);
  // Here, not in the tab: a change goes on, and may fail, while another tab is open.
  const change = useChangeTools(server.slug);
  const access = useAccessEdit(server);
  const guard = useLeaveGuard({ dirty: access.dirty, doneRef: useRef(false) });
  // The form stays once it was opened: what is typed in it must outlive a look at another tab.
  const [formOpened, setFormOpened] = useState(tab === 'settings');
  if (tab === 'settings' && !formOpened) setFormOpened(true);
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
        onUpdate={update}
        heir={heir}
      />
      <TabLinks
        label={t.tabsLabel}
        links={SERVER_TABS.map((name) => ({
          to: serverPath(server.slug, name === 'tools' ? undefined : name),
          label:
            name === 'tools' && count > 0 ? `${t.tabs.tools} ${formatCount(count)}` : t.tabs[name],
          mark: name === 'access' && access.dirty ? t.unsaved : undefined,
          current: name === tab ? 'page' : undefined,
        }))}
      />
      {tab === 'tools' && (
        <ToolsTab server={server} known={known} tools={tools} change={change} heir={heir} />
      )}
      {tab === 'access' && (
        <AccessTab server={server} edit={access} tools={tools.known} heir={heir} />
      )}
      {formOpened && (
        <div hidden={tab !== 'settings'} className={SECTION}>
          <ServerForm server={server} onSaved={() => undefined} />
        </div>
      )}
      {tab === 'settings' && <TurnOff server={server} heir={heir} />}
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
  } else if (isApiError(failure) && failure.status === 404) {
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

function NewServer() {
  const navigate = useNavigate();
  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-4">
      <Link to={LIST} className="text-sm text-muted-foreground hover:underline">
        ← {strings.servers.back}
      </Link>
      <h1 className="text-2xl font-semibold">{strings.servers.createTitle}</h1>
      <ServerForm onSaved={(created) => void navigate(serverPath(created.slug))} />
    </div>
  );
}

/** `/admin/servers/:slug` (one server: its tools, access and settings) and `/admin/servers/new`. */
export function ServerPage() {
  const { slug } = useParams();
  return slug === undefined ? <NewServer /> : <ServerGate key={slug} slug={slug} />;
}
