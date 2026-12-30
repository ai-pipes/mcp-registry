import type { AccessInput, ArtifactView, VersionView } from '@mcp/contracts';
import { Fragment, useId } from 'react';
import { Link } from 'react-router';
import { serverAudience } from '@/admin/servers/serverList.ts';
import { Facts, type Fact } from '@/components/Facts.tsx';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { folderUrl } from '@/folders/folderList.ts';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { authorOf } from './author.ts';
import { ChecksClean } from './ChecksPanel.tsx';
import { artifactUrl } from './kinds.ts';
import { useFolderRights } from './rights.ts';

const t = strings.artifacts.about;
const { canSignIn, groupsAs } = strings.artifactAccess.rules;

/** Who sees the folder, in the words of the page about it: a long list of groups is cut. */
function seenBy(access: AccessInput): string {
  if (access.kind === 'all') return canSignIn;
  const who = serverAudience(access).join(' ');
  return access.groups.length > 0 ? groupsAs(access.groups.length, who) : who;
}

function Day({ iso }: { iso: string }) {
  return (
    <time dateTime={iso} title={formatDateTime(iso)}>
      {formatShortDate(iso)}
    </time>
  );
}

/** Where the artifact was imported from, and the commit of the version if it has one. */
function Source({
  source,
  commit,
}: {
  source: NonNullable<ArtifactView['source']>;
  commit: string | null;
}) {
  return (
    <>
      <code className="font-mono text-xs">
        <VisibleText text={source.path === '' ? source.repo : `${source.repo}/${source.path}`} />
      </code>
      {commit !== null && (
        <span className="block text-muted-foreground">
          {t.commit} <code className="font-mono text-xs">{commit.slice(0, 7)}</code>
        </span>
      )}
    </>
  );
}

/** What there is to know about the shown version and the place it is kept in. */
export function AboutPanel({
  view,
  shown,
  onAccess,
}: {
  view: ArtifactView;
  /** null when nothing is published. */
  shown: VersionView | null;
  /** On the page that says who sees it, which needs no link to itself. */
  onAccess: boolean;
}) {
  const id = useId();
  const { folder, isAdmin } = useFolderRights(view.folder.slug);
  const facts: Fact[] = [
    [
      t.folder,
      <Link
        key="folder"
        to={folderUrl({ ...(folder ?? view.folder), kind: view.kind })}
        className="font-medium text-brand-text underline-offset-4 hover:underline"
      >
        <VisibleText text={view.folder.name} />
      </Link>,
    ],
  ];
  if (shown) {
    facts.push(
      [
        t.version,
        <span key="version">
          {shown.number}, <Day iso={shown.publishedAt ?? shown.createdAt} />
        </span>,
      ],
      [t.author, <VisibleText key="author" text={authorOf(shown)} />],
    );
  } else {
    facts.push([t.updated, <Day key="updated" iso={view.updatedAt} />]);
  }
  if (folder) facts.push([t.changes, folder.review === 'required' ? t.reviewed : t.atOnce]);
  if (isAdmin && folder?.policy) {
    facts.push([
      t.seenBy,
      <Fragment key="seenBy">
        <VisibleText
          text={view.version === null ? t.seenBeforePublished : seenBy(folder.policy.visibility)}
        />
        {!onAccess && (
          <Link
            to={artifactUrl(view.kind, view.slug, 'access')}
            className="block w-fit font-medium text-brand-text underline-offset-4 hover:underline"
          >
            {strings.artifactAccess.title}
          </Link>
        )}
      </Fragment>,
    ]);
  }
  if (view.source) {
    facts.push([
      t.source,
      <Source key="source" source={view.source} commit={shown?.sourceCommit ?? null} />,
    ]);
  }
  return (
    <section aria-labelledby={id} className={cn(CARD, 'flex flex-col gap-3 px-4 py-5 md:px-6')}>
      <h2 id={id} className={PANEL_TITLE}>
        {t.title}
      </h2>
      <div className="text-sm">
        <Facts facts={facts} />
      </div>
      {shown?.number != null && (
        <ChecksClean kind={view.kind} slug={view.slug} version={shown.number} />
      )}
    </section>
  );
}
