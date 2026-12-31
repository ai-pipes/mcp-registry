import type { ArtifactKind, ArtifactView, VersionView } from '@mcp/contracts';
import { useRef, type ReactNode, type RefObject } from 'react';
import { Link } from 'react-router';
import { useArtifact } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { BackLink } from '@/components/BackLink.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { TabLinks, type TabLink } from '@/components/TabLinks.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { InMySet } from '@/skillset/InMySet.tsx';
import { useMySet } from '@/skillset/useMySet.ts';
import { strings } from '@/strings.ts';
import { AboutPanel } from './AboutPanel.tsx';
import { ArtifactActions } from './ArtifactActions.tsx';
import { artifactErrorText } from './errors.ts';
import { artifactUrl, kindText, rejectedEditUrl } from './kinds.ts';
import { ArchiveBar, OldVersionBar } from './PageBars.tsx';
import { PendingBanner } from './PendingBanner.tsx';
import { hasNumber, isPublished } from './published.ts';
import { RejectedBar } from './RejectedBar.tsx';
import { useFolderRights } from './rights.ts';

const t = strings.artifacts.page;

const PAGE = 'flex w-full flex-col gap-7 outline-none';

type Heir = RefObject<HTMLElement | null>;

/** Whether the person's agents get the skill, and why that is not told when it is not. */
function useMine(view: ArtifactView, heir: Heir): { inMySet: ReactNode; alert: ReactNode } {
  const { mine, choices, failure, retry } = useMySet(view.kind);
  const { folder } = useFolderRights(view.folder.slug);
  const { slug, version } = view;
  // The server refuses to add one of an archived folder, should that not be known here.
  const served = view.status === 'active' && version !== null && folder?.status !== 'archived';
  const inSet = mine?.set.some((entry) => entry.slug === slug) === true;
  // Without the set there may still be what the person added.
  const told =
    served && mine && (mine.known || inSet)
      ? { mine, served }
      : choices && { mine: { set: [], choices, known: false }, served: false };
  const texts = served ? t.set : t.added;
  return {
    inMySet: told && <InMySet {...told} slug={slug} name={view.name || slug} heir={heir} onPage />,
    // What agents do not get anyway matters only to who may have added it.
    alert: failure && version !== null && (served || !choices) && (
      <ListAlert
        title={mine ? texts.stale : texts.failed}
        message={artifactErrorText(failure)}
        {...retry}
        results={heir}
      />
    ),
  };
}

/** That it is not known what the person may do here. */
export function RightsAlert({ view, heir }: { view: ArtifactView; heir: Heir }) {
  const { folder, failure, retry } = useFolderRights(view.folder.slug);
  if (!failure) return null;
  return (
    <ListAlert
      title={folder ? t.rights.stale : t.rights.failed}
      message={artifactErrorText(failure)}
      {...retry}
      results={heir}
    />
  );
}

/** Everything around the content of a skill or subagent, which its pages share. */
export function ArtifactFrame({
  view,
  known,
  shown,
  old,
  tab,
  children,
}: {
  view: ArtifactView;
  /** It is not out of date. */
  known: boolean;
  /** The version on the page; null when nothing is published. */
  shown: VersionView | null;
  /** It is not the current one: it is only read. */
  old: boolean;
  tab: 'contents' | 'history' | 'access';
  children: ReactNode;
}): ReactNode {
  const page = useRef<HTMLDivElement>(null);
  const { kind, slug } = view;
  const mine = useMine(view, page);
  const { isAdmin, canPublish, folderActive } = useFolderRights(view.folder.slug);
  const link = (name: typeof tab, sub?: 'history' | 'access'): TabLink => ({
    to: artifactUrl(kind, slug, sub),
    label: t.tabs[name],
    current: name === tab ? 'page' : undefined,
  });
  const tabs = [link('contents')];
  if (shown) tabs.push(link('history', 'history'));
  if (isAdmin) tabs.push(link('access', 'access'));
  return (
    <div ref={page} tabIndex={-1} className={PAGE}>
      <BackLink to={artifactUrl(kind)}>{kindText(kind).title}</BackLink>
      <PageHeader
        title={
          <>
            <VisibleText text={shown?.name ?? (view.name || slug)} />
            {view.status === 'archived' && (
              <>
                {' '}
                <Badge variant="secondary" className="align-middle font-normal tracking-normal">
                  {strings.artifacts.archivedBadge}
                </Badge>
              </>
            )}
          </>
        }
        description={<VisibleText text={shown?.description ?? view.description} />}
        actions={!old && mine.inMySet}
      />
      {!old && <ArtifactActions artifact={view} heir={page} />}
      {!old && <ArchiveBar view={view} />}
      {!old && mine.alert}
      <RightsAlert view={view} heir={page} />
      {!old && (
        <RejectedBar
          view={view}
          published={known}
          action={
            canPublish &&
            folderActive &&
            view.status === 'active' && (
              <HandOverLink
                heir={page}
                to={rejectedEditUrl(kind, slug)}
                className={buttonVariants({ variant: 'outline', size: 'sm' })}
              >
                {strings.artifacts.rejected.again}
              </HandOverLink>
            )
          }
        />
      )}
      {!old && <PendingBanner artifact={view} heir={page} />}
      {isPublished(view) && (
        <OldVersionBar
          view={view}
          version={old && shown && hasNumber(shown) ? shown : null}
          heir={page}
        />
      )}
      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_19.5rem]">
        <div className="flex min-w-0 flex-col gap-4">
          {!old && (shown || isAdmin) && <TabLinks label={t.tabs.label} links={tabs} />}
          {children}
        </div>
        <aside className="flex min-w-0 flex-col gap-4">
          <AboutPanel view={view} shown={shown} onAccess={tab === 'access'} />
        </aside>
      </div>
    </div>
  );
}

/** The list that a page leads back to. */
interface BackTo {
  to: string;
  title: string;
  /** The words of the button. */
  browse: string;
}

const listOf = (kind: ArtifactKind): BackTo => ({
  to: artifactUrl(kind),
  title: kindText(kind).title,
  browse: kindText(kind).browse,
});

/** In place of a page whose main request has not succeeded. */
export function NotLoaded({
  kind,
  list = listOf(kind),
  request: { failure, retry },
  title,
  heir,
}: {
  kind: ArtifactKind;
  list?: BackTo;
  request: Pick<Loaded<unknown>, 'failure' | 'retry'>;
  title: string;
  heir: Heir;
}) {
  return (
    <>
      <BackLink to={list.to}>{list.title}</BackLink>
      {failure ? (
        <ListAlert title={title} message={artifactErrorText(failure)} {...retry} results={heir} />
      ) : (
        <div role="status">
          <span className="sr-only">{strings.common.loading}</span>
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      )}
    </>
  );
}

export const isMissing = (failure: Error | null) => isApiError(failure) && failure.status === 404;

interface Gate {
  /** The last request succeeded: only then may a page say that something is not there. */
  known: boolean;
  /** And it was made since the page was opened: what is shown is not left from a visit before. */
  confirmed: boolean;
  /** Takes the focus of what goes: it stays whatever is shown in it. */
  heir: Heir;
}

/** The artifact of the address, or why there is none to show; what is hidden looks like what is missing. */
export function ArtifactGate({
  kind,
  slug,
  list = listOf(kind),
  failed = kindText(kind).failed,
  children,
}: {
  kind: ArtifactKind;
  slug: string;
  /** Another one than that of its kind. */
  list?: BackTo;
  /** The title when it could not be loaded. */
  failed?: string;
  children: (view: ArtifactView, gate: Gate) => ReactNode;
}): ReactNode {
  const query = useArtifact(kind, slug);
  const artifact = useLoaded(query, `${kind}/${slug}`);
  const page = useRef<HTMLDivElement>(null);
  const { data, known, failure, retry } = artifact;
  let body: ReactNode;
  if (data) {
    body = (
      <>
        {failure && (
          <ListAlert
            title={t.stale}
            message={artifactErrorText(failure)}
            {...retry}
            results={page}
          />
        )}
        {children(data, {
          known: known !== undefined,
          confirmed: query.isSuccess && query.isFetchedAfterMount,
          heir: page,
        })}
      </>
    );
  } else if (isMissing(failure)) {
    body = (
      <EmptyState
        title={kindText(kind).notFound}
        description={t.notFoundHint}
        action={
          <Link to={list.to} className={buttonVariants({ variant: 'outline' })}>
            {list.browse}
          </Link>
        }
      />
    );
  } else {
    body = <NotLoaded kind={kind} list={list} request={artifact} title={failed} heir={page} />;
  }
  return (
    <div ref={page} tabIndex={-1} className={PAGE}>
      {body}
    </div>
  );
}
