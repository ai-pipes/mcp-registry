import type { ArtifactKind, ArtifactView } from '@mcp/contracts';
import { useRef } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';
import { useVersion } from '@/api/artifacts.ts';
import { BackLink } from '@/components/BackLink.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { buttonVariants } from '@/components/ui/button';
import { useLoaded } from '@/lib/useLoaded.ts';
import { SkillFiles } from '@/skills/SkillFiles.tsx';
import { strings } from '@/strings.ts';
import { SubagentBody } from '@/subagents/SubagentBody.tsx';
import { ArtifactFrame, ArtifactGate, isMissing, NotLoaded } from './ArtifactFrame.tsx';
import { ChecksPanel } from './ChecksPanel.tsx';
import { artifactUrl, kindText, rejectedEditUrl } from './kinds.ts';
import { hasNumber, type Numbered } from './published.ts';
import { useFolderRights } from './rights.ts';
import { parseVersionParam } from './versionParam.ts';

const t = strings.artifacts.page;

/** What is in a version, under what the checks found in it. */
function Contents({ view, version, old }: { view: ArtifactView; version: Numbered; old: boolean }) {
  const { kind, slug } = view;
  const { folder } = useFolderRights(view.folder.slug);
  const files = {
    kind,
    slug,
    version: version.number,
    files: version.files,
    entry: old ? null : view.entry,
    old,
  };
  const pin = old ? `&version=${version.number}` : '';
  return (
    <>
      <ChecksPanel
        kind={kind}
        slug={slug}
        version={version.number}
        // A subagent has one file, which is on the page.
        {...(kind === 'skill' && {
          fileHref: (path: string) => `?file=${encodeURIComponent(path)}${pin}`,
        })}
      />
      {kind === 'skill' ? (
        <SkillFiles {...files} />
      ) : (
        <SubagentBody
          {...files}
          fields={version.fields}
          // The installer takes the current version only, and none of an archive.
          installable={!old && view.status === 'active' && folder?.status !== 'archived'}
        />
      )}
    </>
  );
}

function NothingPublished({ view }: { view: ArtifactView }) {
  const { canPublish, folderActive } = useFolderRights(view.folder.slug);
  const mayEdit = canPublish && folderActive && view.status === 'active';
  if (view.rejected) {
    const says = [mayEdit && t.sendAgain, view.pending && t.firstWaits].filter(Boolean).join(' ');
    return (
      <EmptyState
        title={t.textKept}
        description={says}
        {...(mayEdit && {
          action: (
            <Link to={rejectedEditUrl(view.kind, view.slug)} className={buttonVariants()}>
              {strings.artifacts.actions.edit}
            </Link>
          ),
        })}
      />
    );
  }
  return (
    <EmptyState
      title={t.notPublished}
      description={view.pending ? t.firstWaits : t.nothingWaits}
      action={
        !view.pending &&
        mayEdit && (
          <Link to={artifactUrl(view.kind, view.slug, 'edit')} className={buttonVariants()}>
            {strings.artifacts.actions.edit}
          </Link>
        )
      }
    />
  );
}

/** In place of a version that is not there; `last` is the number of the current one, if it is known. */
function NoVersion({ kind, slug, last }: { kind: ArtifactKind; slug: string; last?: number }) {
  return (
    <>
      <BackLink to={artifactUrl(kind)}>{kindText(kind).title}</BackLink>
      <EmptyState
        title={t.versionNotFound}
        {...(last !== undefined && { description: t.versions(slug, last) })}
        action={
          <Link to={artifactUrl(kind, slug)} className={buttonVariants()}>
            {t.toCurrent}
          </Link>
        }
      />
    </>
  );
}

function Artifact({
  view,
  known,
  requested,
}: {
  view: ArtifactView;
  /** It is not out of date. */
  known: boolean;
  requested: number | undefined;
}) {
  const { kind, slug } = view;
  const current = view.current && hasNumber(view.current) ? view.current : null;
  const old = current !== null && requested !== undefined && requested !== current.number;
  const asked = useLoaded(
    useVersion(kind, slug, requested ?? 0, { enabled: old }),
    String(requested),
  );
  const page = useRef<HTMLDivElement>(null);

  const earlier = asked.data && hasNumber(asked.data) ? asked.data : undefined;
  const shown = old ? earlier : current;
  if (shown === undefined) {
    return (
      <div ref={page} tabIndex={-1} className="flex flex-col gap-7 outline-none">
        {isMissing(asked.failure) ? (
          <NoVersion kind={kind} slug={slug} {...(current && { last: current.number })} />
        ) : (
          <NotLoaded kind={kind} request={asked} title={t.versionFailed} heir={page} />
        )}
      </div>
    );
  }
  return (
    // The same one for both: it takes the focus of what leads from an old version to the current one.
    <ArtifactFrame view={view} known={known} shown={shown} old={old} tab="contents">
      {shown ? (
        <Contents key={shown.number} view={view} version={shown} old={old} />
      ) : (
        known && <NothingPublished view={view} />
      )}
    </ArtifactFrame>
  );
}

/** `/skills/:slug` and `/subagents/:slug`; `?version=N` shows an old version. */
export function ArtifactPage({ kind }: { kind: ArtifactKind }) {
  const { slug = '' } = useParams();
  const [params] = useSearchParams();
  const requested = parseVersionParam(params.get('version'));
  // A malformed version is refused before anything is requested.
  if (requested === 'invalid') {
    return (
      <div className="flex flex-col gap-7">
        <NoVersion kind={kind} slug={slug} />
      </div>
    );
  }
  return (
    // Another artifact is another page: an open question must not stay.
    <ArtifactGate key={`${kind}/${slug}`} kind={kind} slug={slug}>
      {(view, { known }) => <Artifact view={view} known={known} requested={requested} />}
    </ArtifactGate>
  );
}
