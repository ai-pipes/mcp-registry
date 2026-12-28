import type { FolderView } from '@mcp/contracts';
import { FolderIcon, PlusIcon } from 'lucide-react';
import { useRef, useState, type RefObject } from 'react';
import { Link } from 'react-router';
import { useChoices, useFolders } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { ItemRow } from '@/components/ItemRow.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD } from '@/components/Panel.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { paginate, useListState } from '@/lib/listState.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { FollowButton } from '@/skillset/FollowButton.tsx';
import { strings } from '@/strings.ts';
import { ArchiveFolderDialog } from './ArchiveFolderDialog.tsx';
import { filterFolders, folderAudience, folderUrl } from './folderList.ts';

const t = strings.folders;

/** The folder every artifact can fall back to; the server refuses to archive it. */
const GENERAL = 'general';

const FOLLOW = ['yes', 'no'] as const;

/** Edit, and Archive or Restore. */
function Manage({
  folder: { slug, name, status },
  onArchive,
  heir,
}: {
  folder: FolderView;
  onArchive: () => void;
  heir: RefObject<HTMLElement | null>;
}) {
  const shown = visibleText(name);
  const archived = status === 'archived';
  return (
    <>
      <Link
        to={`/admin/folders/${encodeURIComponent(slug)}`}
        aria-label={t.editAria(shown)}
        className={buttonVariants({ variant: 'ghost', size: 'sm' })}
      >
        {t.edit}
      </Link>
      {(archived || slug !== GENERAL) && (
        <HandOverButton
          heir={heir}
          variant={archived ? 'outline' : 'ghost'}
          className={cn(!archived && 'text-destructive hover:text-destructive')}
          aria-label={archived ? t.restoreAria(shown) : t.archiveAria(shown)}
          onClick={onArchive}
        >
          {archived ? t.restore : t.archive}
        </HandOverButton>
      )}
    </>
  );
}

function FolderRow({
  folder,
  following,
  onArchive,
  heir,
}: {
  folder: FolderView;
  /** Undefined when the page cannot tell. */
  following: boolean | undefined;
  /** Only for an administrator. */
  onArchive: (() => void) | undefined;
  heir: RefObject<HTMLElement | null>;
}) {
  const { slug, name, description, status, counts, review, canPublish } = folder;
  const active = status === 'active';
  const audience = folderAudience(folder);
  return (
    <ItemRow
      icon={FolderIcon}
      to={folderUrl(folder)}
      name={name}
      beside={
        <code className="font-mono text-[0.8125rem] text-muted-foreground">
          <VisibleText text={slug} />
        </code>
      }
      description={description}
      facts={
        <>
          <span>{t.list.counts(counts.skill[status], counts.subagent[status])}</span>
          {audience !== undefined && (
            <span>
              <VisibleText text={audience} />
            </span>
          )}
          {review === 'required' && <span>{t.list.reviewed}</span>}
          {active && canPublish && <span>{t.list.canPublish}</span>}
        </>
      }
    >
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 empty:hidden md:justify-end">
        {onArchive && <Manage folder={folder} onArchive={onArchive} heir={heir} />}
        {active && following !== undefined && (
          // Together on one line.
          <div className="flex items-center gap-x-2.5">
            {following && (
              <StatusLabel tone="success">{strings.skillSet.follow.following}</StatusLabel>
            )}
            <FollowButton slug={slug} name={name} following={following} heir={heir} />
          </div>
        )}
      </div>
    </ItemRow>
  );
}

/** `/folders`: the folders the person can see; an administrator also creates, edits and archives them. */
export function FoldersPage() {
  const { me } = useAuth();
  const isAdmin = me?.role === 'admin';
  const choices = useLoaded(useChoices());
  // Without the choices nobody can tell what is followed: the filter goes, whatever the address says.
  const list = useListState({ follow: choices.data ? FOLLOW : [], status: ['archived'] });
  const status = list.filters.status === 'archived' ? 'archived' : 'active';
  const follow = FOLLOW.find((value) => value === list.filters.follow) ?? '';
  const folders = useLoaded(useFolders(status), status);
  const results = useRef<HTMLDivElement>(null);
  const [asked, setAsked] = useState<FolderView>();
  const [asking, setAsking] = useState(false);

  const followed = choices.data?.folders ?? [];
  /** Follow rests on the latest answer; what was followed may at least be unfollowed. */
  const following = (slug: string) =>
    followed.includes(slug) || (choices.known === undefined ? undefined : false);

  // The choices come with the folders. Once an attempt has failed, the folders do not wait for the next.
  const waiting =
    folders.loading || (folders.data !== undefined && choices.loading && !choices.retrying);
  const data = waiting ? undefined : folders.data;
  const { rows, ...paged } = paginate(
    filterFolders(data ?? [], { q: list.q, follow }, followed),
    list.page,
  );
  const none = data?.length === 0;
  const known =
    folders.known !== undefined && (follow === '' || none || choices.known !== undefined);
  const { nothingFound, nothingFoundHint } = strings.servers.list;
  const { earlierEmpty, earlierNothingFound, earlierHint } = strings.users;

  let body;
  /** What the status under the list says in place of "0 folders". */
  let nothing: string | undefined;
  if (rows.length > 0) {
    body = (
      <ul role="list" className={CARD}>
        {rows.map((folder) => (
          <FolderRow
            key={folder.slug}
            folder={folder}
            following={following(folder.slug)}
            onArchive={
              isAdmin
                ? () => {
                    setAsked(folder);
                    setAsking(true);
                  }
                : undefined
            }
            heir={results}
          />
        ))}
      </ul>
    );
  } else if (none) {
    if (!known) nothing = earlierEmpty;
    if (!known) body = <EmptyState title={earlierEmpty} description={earlierHint} />;
    else if (status === 'archived') body = <EmptyState title={t.list.emptyArchived} />;
    else body = <EmptyState title={t.list.empty} description={t.list.emptyHint} />;
  } else if (data) {
    if (!known) nothing = earlierNothingFound;
    body = (
      <EmptyState
        title={nothing ?? nothingFound}
        description={known ? nothingFoundHint : earlierHint}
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
  }

  const followFilter = {
    name: 'follow',
    label: t.list.following,
    any: t.list.anyFollowing,
    value: follow,
    options: FOLLOW.map((value) => ({ value, label: t.list.followingOptions[value] })),
    onChange: (v: string) => list.setFilter('follow', v),
  };
  return (
    <div className="flex w-full flex-col gap-7">
      <PageHeader
        title={t.title}
        description={t.list.description}
        actions={
          isAdmin && (
            <Link to="/admin/folders/new" className={buttonVariants()}>
              <PlusIcon aria-hidden />
              {t.new}
            </Link>
          )
        }
      />
      {choices.failure && (
        <ListAlert
          title={choices.data ? t.list.choicesStale : t.list.choicesFailed}
          error={choices.failure}
          {...choices.retry}
          results={results}
        />
      )}
      <ListFilters
        search={{ label: t.list.search, value: list.q, onChange: list.setQ }}
        filters={[
          ...(choices.data ? [followFilter] : []),
          {
            name: 'status',
            label: t.list.state,
            any: t.list.active,
            value: list.filters.status,
            options: [{ value: 'archived', label: t.list.archived }],
            onChange: (v) => list.setFilter('status', v),
          },
        ]}
        active={list.active}
        onClear={list.clear}
      />
      <div
        ref={results}
        role="region"
        aria-label={strings.list.results}
        tabIndex={-1}
        // Not a control: it only holds the place, and the next Tab goes to the list.
        className="flex flex-col gap-7 outline-none"
      >
        {folders.failure && (
          <ListAlert
            title={folders.data ? t.list.stale : t.list.failed}
            message={artifactErrorText(folders.failure)}
            {...folders.retry}
            results={results}
          />
        )}
        {waiting && (
          <div role="status">
            <span className="sr-only">{strings.common.loading}</span>
            <Skeleton className="h-64 w-full rounded-xl" />
          </div>
        )}
        {body}
        {data && (
          <ListPager {...paged} noun={t.list.noun} onPage={list.setPage} nothing={nothing} />
        )}
      </div>
      {asked && (
        <ArchiveFolderDialog
          key={`${asked.slug} ${asked.status}`}
          folder={asked}
          open={asking}
          onOpenChange={setAsking}
          heir={results}
        />
      )}
    </div>
  );
}
