import type { ArtifactKind, ArtifactView, VersionView } from '@mcp/contracts';
import { Link, useParams, useSearchParams } from 'react-router';
import { useArtifact, useVersion } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import { formatDateTime } from '@/lib/format.ts';
import { SubscribeButton } from '@/skills/SubscribeButton.tsx';
import { SkillFiles } from '@/skills/SkillFiles.tsx';
import { SubagentBody } from '@/subagents/SubagentBody.tsx';
import { strings } from '@/strings.ts';
import { AccessPanel } from './AccessPanel.tsx';
import { ArtifactActions } from './ArtifactActions.tsx';
import { ChecksPanel } from './ChecksPanel.tsx';
import { PendingBanner } from './PendingBanner.tsx';
import { artifactErrorText } from './errors.ts';
import { artifactUrl, kindText } from './kinds.ts';
import { parseVersionParam } from './versionParam.ts';

const t = strings.artifacts.page;

/** `repo/path @ sha7`; the commit only when the version has one, the path only when not the root. */
function sourceText(view: ArtifactView, commit: string | null): string | undefined {
  if (view.source === null) return undefined;
  const path = view.source.path === '' ? '' : `/${view.source.path}`;
  const at = commit === null ? '' : ` @ ${commit.slice(0, 7)}`;
  return `${view.source.repo}${path}${at}`;
}

interface HeaderProps {
  view: ArtifactView;
  /** The version whose name and description are shown; null when nothing is published. */
  version: VersionView | null;
}

function Header({ view, version }: HeaderProps) {
  const source = sourceText(view, version?.sourceCommit ?? null);
  return (
    <header className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="text-2xl font-semibold">{version?.name ?? (view.name || view.slug)}</h1>
        {view.status === 'archived' && (
          <Badge variant="secondary">{strings.artifacts.archivedBadge}</Badge>
        )}
      </div>
      <p className="text-muted-foreground">
        <VisibleText text={version?.description ?? view.description} />
      </p>
      <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
        <span>{view.folder.name}</span>
        {version?.number != null && <span>{t.version(version.number)}</span>}
        <time dateTime={view.updatedAt}>{t.updated(formatDateTime(view.updatedAt))}</time>
        {source !== undefined && <span>{t.importedFrom(source)}</span>}
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <ArtifactActions artifact={view} />
        <SubscribeButton artifact={view} />
      </div>
      <PendingBanner artifact={view} />
    </header>
  );
}

interface BodyProps {
  kind: ArtifactKind;
  slug: string;
  version: VersionView & { number: number };
  entry: ArtifactView['entry'];
  /** An old version is viewed. */
  old: boolean;
}

function Body({ kind, slug, version, entry, old }: BodyProps) {
  if (kind === 'skill') {
    return (
      <SkillFiles
        kind={kind}
        slug={slug}
        version={version.number}
        files={version.files}
        entry={entry}
        old={old}
      />
    );
  }
  return <SubagentBody slug={slug} version={version} entry={entry} />;
}

/** Where a finding leads: to the file on this page; a subagent has only one. */
const fileHref = (kind: ArtifactKind, version?: number) =>
  kind === 'skill'
    ? {
        fileHref: (path: string) =>
          `?file=${encodeURIComponent(path)}${version === undefined ? '' : `&version=${version}`}`,
      }
    : {};

const hasNumber = (v: VersionView): v is VersionView & { number: number } => v.number !== null;

interface LoadedProps {
  kind: ArtifactKind;
  slug: string;
  view: ArtifactView;
  requested: number | undefined;
}

function Loaded({ kind, slug, view, requested }: LoadedProps) {
  const current = view.current;
  const isOld = current !== null && requested !== undefined && requested !== current.number;
  const old = useVersion(kind, slug, requested ?? 0, { enabled: isOld });

  if (current === null || !hasNumber(current)) {
    return (
      <div className="flex flex-col gap-6">
        <Header view={view} version={null} />
        <AccessPanel artifact={view} />
        <Card size="sm">
          <CardHeader>
            <CardTitle>{t.notPublished}</CardTitle>
          </CardHeader>
        </Card>
      </div>
    );
  }

  if (!isOld) {
    return (
      <div className="flex flex-col gap-6">
        <Header view={view} version={current} />
        <AccessPanel artifact={view} />
        <ChecksPanel kind={kind} slug={slug} version={current.number} {...fileHref(kind)} />
        <Body kind={kind} slug={slug} version={current} entry={view.entry} old={false} />
      </div>
    );
  }

  if (old.isError) {
    return isApiError(old.error) && old.error.status === 404 ? (
      <EmptyState title={t.versionNotFound} />
    ) : (
      <ErrorAlert message={artifactErrorText(old.error)} />
    );
  }
  if (old.data === undefined || !hasNumber(old.data)) return <Skeleton className="h-64 w-full" />;
  return (
    <div className="flex flex-col gap-6">
      <Header view={view} version={old.data} />
      <p className="flex flex-wrap items-center gap-3 rounded-md border bg-muted px-3 py-2 text-sm">
        <span>{t.oldVersion(old.data.number)}</span>
        <Link to={artifactUrl(kind, slug)} className="text-primary underline underline-offset-4">
          {t.viewCurrent}
        </Link>
      </p>
      <ChecksPanel
        kind={kind}
        slug={slug}
        version={old.data.number}
        {...fileHref(kind, old.data.number)}
      />
      <Body kind={kind} slug={slug} version={old.data} entry={null} old />
    </div>
  );
}

function Artifact({
  kind,
  slug,
  requested,
}: {
  kind: ArtifactKind;
  slug: string;
  requested: number | undefined;
}) {
  const artifact = useArtifact(kind, slug);
  if (artifact.isError) {
    // Hidden and missing are the same to the UI.
    return isApiError(artifact.error) && artifact.error.status === 404 ? (
      <EmptyState title={kindText(kind).notFound} />
    ) : (
      <ErrorAlert message={artifactErrorText(artifact.error)} />
    );
  }
  if (artifact.data === undefined) return <Skeleton className="h-64 w-full" />;
  return <Loaded kind={kind} slug={slug} view={artifact.data} requested={requested} />;
}

/** `/skills/:slug` and `/subagents/:slug`; `?version=N` shows an old version. */
export function ArtifactPage({ kind }: { kind: ArtifactKind }) {
  const { slug = '' } = useParams();
  const [params] = useSearchParams();
  const requested = parseVersionParam(params.get('version'));
  // A malformed version is refused before anything is requested.
  if (requested === 'invalid') return <EmptyState title={t.versionNotFound} />;
  return <Artifact kind={kind} slug={slug} requested={requested} />;
}
