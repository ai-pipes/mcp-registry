import type { ArtifactKind, ArtifactView, VersionView } from '@mcp/contracts';
import { useState } from 'react';
import { Link, useParams } from 'react-router';
import { useArtifact, useHistory } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Skeleton } from '@/components/ui/skeleton';
import { formatDateTime } from '@/lib/format.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { artifactUrl, kindText } from './kinds.ts';
import { RestoreDialog } from './RestoreDialog.tsx';
import { useFolderRights } from './rights.ts';

const t = strings.history;

type Numbered = VersionView & { number: number };
const hasNumber = (v: VersionView): v is Numbered => v.number !== null;

interface RowProps {
  artifact: ArtifactView & { version: number };
  version: Numbered;
  canRestore: boolean;
  picked: boolean;
  pickDisabled: boolean;
  onPick: (checked: boolean) => void;
}

function Row({ artifact, version, canRestore, picked, pickDisabled, onPick }: RowProps) {
  const isCurrent = version.number === artifact.version;
  return (
    <li className="flex flex-wrap items-center gap-3 rounded-lg border px-3 py-2">
      <Checkbox
        aria-label={t.pickLabel(version.number)}
        checked={picked}
        disabled={pickDisabled}
        onCheckedChange={onPick}
      />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-mono font-medium">{strings.artifacts.version(version.number)}</span>
          {isCurrent && <Badge>{t.current}</Badge>}
          {version.publishedAt !== null && (
            <time dateTime={version.publishedAt} className="text-xs text-muted-foreground">
              {formatDateTime(version.publishedAt)}
            </time>
          )}
          <span className="text-sm">{version.authorName ?? t.unknownAuthor}</span>
        </div>
        {version.message !== null && version.message !== '' && (
          <p className="text-sm">{version.message}</p>
        )}
        {(version.restoredFrom !== null || version.sourceCommit !== null) && (
          <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
            {version.restoredFrom !== null && <span>{t.restoredFrom(version.restoredFrom)}</span>}
            {version.sourceCommit !== null && (
              <span>{t.fromSource(version.sourceCommit.slice(0, 7))}</span>
            )}
          </p>
        )}
      </div>
      <div className="flex items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          render={
            <Link to={`${artifactUrl(artifact.kind, artifact.slug)}?version=${version.number}`} />
          }
        >
          {t.open}
        </Button>
        {canRestore && !isCurrent && (
          <RestoreDialog
            artifact={artifact}
            version={version}
            trigger={
              <Button variant="outline" size="sm">
                {t.restore}
              </Button>
            }
          />
        )}
      </div>
    </li>
  );
}

function List({ artifact }: { artifact: ArtifactView & { version: number } }) {
  const { kind, slug } = artifact;
  const history = useHistory(kind, slug);
  const { canPublish, folderActive } = useFolderRights(artifact.folder.slug);
  const [picked, setPicked] = useState<number[]>([]);

  if (history.isError) return <ErrorAlert message={artifactErrorText(history.error)} />;
  if (history.data === undefined) return <Skeleton className="h-40 w-full" />;

  const versions = history.data.filter(hasNumber).toSorted((a, b) => b.number - a.number);
  const canRestore = canPublish && folderActive && artifact.status === 'active';
  const [low, high] = picked.toSorted((a, b) => a - b);
  const ready = low !== undefined && high !== undefined;
  const toggle = (n: number, checked: boolean) =>
    setPicked((p) => (checked ? [...p.filter((x) => x !== n), n] : p.filter((x) => x !== n)));

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        {ready ? (
          <Button
            render={<Link to={`${artifactUrl(kind, slug, 'diff')}?from=${low}&to=${high}`} />}
          >
            {t.compare}
          </Button>
        ) : (
          <>
            <Button disabled>{t.compare}</Button>
            <span className="text-sm text-muted-foreground">{t.compareHint}</span>
          </>
        )}
      </div>
      <ul className="flex flex-col gap-2">
        {versions.map((v) => (
          <Row
            key={v.id}
            artifact={artifact}
            version={v}
            canRestore={canRestore}
            picked={picked.includes(v.number)}
            pickDisabled={picked.length >= 2 && !picked.includes(v.number)}
            onPick={(checked) => toggle(v.number, checked)}
          />
        ))}
      </ul>
    </div>
  );
}

function Loaded({ kind, slug }: { kind: ArtifactKind; slug: string }) {
  const artifact = useArtifact(kind, slug);
  if (artifact.isError) {
    return isApiError(artifact.error) && artifact.error.status === 404 ? (
      <EmptyState title={kindText(kind).notFound} />
    ) : (
      <ErrorAlert message={artifactErrorText(artifact.error)} />
    );
  }
  const view = artifact.data;
  if (view === undefined) return <Skeleton className="h-40 w-full" />;
  return (
    <div className="flex flex-col gap-4">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold">{t.title(view.name || view.slug)}</h1>
        <Link to={artifactUrl(kind, slug)} className="text-primary underline underline-offset-4">
          {t.backToArtifact}
        </Link>
      </header>
      {view.version === null ? (
        <p className="text-sm text-muted-foreground">{t.empty}</p>
      ) : (
        <List artifact={{ ...view, version: view.version }} />
      )}
    </div>
  );
}

/** `/skills/:slug/history` and `/subagents/:slug/history`: published versions, newest first. */
export function HistoryPage({ kind }: { kind: ArtifactKind }) {
  const { slug = '' } = useParams();
  return <Loaded kind={kind} slug={slug} />;
}
