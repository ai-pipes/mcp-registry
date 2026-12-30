import { ArtifactKind, type ArtifactView, type FileDiff, type VersionView } from '@mcp/contracts';
import { useQueryClient, type UseQueryResult } from '@tanstack/react-query';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { invalidateArtifacts, useReview } from '@/api/artifactMutations.ts';
import { useArtifact, useDiff } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { ChecksPanel } from '@/artifacts/ChecksPanel.tsx';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { FileDiffList } from '@/artifacts/FileDiffList.tsx';
import { artifactUrl, kindText } from '@/artifacts/kinds.ts';
import { useFolderRights } from '@/artifacts/rights.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { Textarea } from '@/components/ui/textarea';
import { formatDateTime } from '@/lib/format.ts';
import { notify } from '@/lib/notify.ts';
import { codePoints } from '@/lib/text.ts';
import { authorOf } from '@/artifacts/author.ts';
import { strings } from '@/strings.ts';

const t = strings.reviews;
const MAX_NOTE = 2000;

function PendingDiff({ diff }: { diff: UseQueryResult<FileDiff[]> }) {
  if (diff.isError) {
    return (
      <div className="flex flex-col items-start gap-2">
        <ErrorAlert message={artifactErrorText(diff.error)} className="w-full" />
        <Button
          type="button"
          variant="outline"
          disabled={diff.isFetching}
          onClick={() => void diff.refetch()}
        >
          {t.retryDiff}
        </Button>
      </div>
    );
  }
  if (diff.data === undefined) return <Skeleton className="h-40 w-full" />;
  return <FileDiffList diffs={diff.data} />;
}

interface BodyProps {
  artifact: ArtifactView;
  pending: VersionView;
  onError: (text: string | null) => void;
}

function Review({ artifact, pending, onError }: BodyProps) {
  const { me } = useAuth();
  const navigate = useNavigate();
  const client = useQueryClient();
  const review = useReview(artifact.kind, artifact.slug);
  const { canReview, isAdmin, folderActive } = useFolderRights(artifact.folder.slug);
  const [note, setNote] = useState('');
  const [noteError, setNoteError] = useState<string | null>(null);
  // Keyed by the pending version: the diff shown is the one of the versionId sent.
  const diff = useDiff(artifact.kind, artifact.slug, artifact.version ?? 0, 'pending', {
    pendingId: pending.id,
  });
  // Approve decides on the diff on screen: while it loads, refetches or failed there is none.
  // Reject needs no diff: rejecting what one could not see is safe, approving it is not.
  const diffShown = diff.data !== undefined && !diff.isFetching;
  const noteLength = codePoints(note);
  const mayReview = canReview && (isAdmin || pending.authorId !== me?.userId);
  // The server refuses both actions while the artifact or its folder is archived.
  const archived = artifact.status === 'archived' || !folderActive;

  async function act(action: 'approve' | 'reject') {
    onError(null);
    if (noteLength > MAX_NOTE) {
      setNoteError(t.noteTooLong);
      return;
    }
    try {
      // The versionId on screen: a version replaced meanwhile is refused, never approved unseen.
      const done = await review.mutateAsync({ action, versionId: pending.id, note });
      notify.success(action === 'approve' ? t.approved(done.version.number) : t.rejected);
      void navigate('/reviews');
    } catch (e) {
      onError(artifactErrorText(e));
      // The queue and the artifact may have moved (409, 403): show their current state.
      const gone = isApiError(e) && e.code === 'no_pending';
      await invalidateArtifacts(client, gone ? pending.id : undefined);
    }
  }

  return (
    <>
      <p className="text-sm text-muted-foreground">
        {t.submittedBy(authorOf(pending), formatDateTime(pending.createdAt))}
      </p>
      <p className="text-sm">
        {pending.message === null ? t.noMessage : <VisibleText text={pending.message} />}
      </p>
      <ChecksPanel
        kind={artifact.kind}
        slug={artifact.slug}
        version="pending"
        pendingId={pending.id}
        showClean
      />
      <section className="flex flex-col gap-3">
        <h2 className="text-xl font-semibold">{t.changes}</h2>
        <PendingDiff diff={diff} />
      </section>
      {mayReview && archived && <p className="text-sm text-muted-foreground">{t.archived}</p>}
      {mayReview && !archived && (
        <form className="flex flex-col gap-3" noValidate onSubmit={(e) => e.preventDefault()}>
          <Field
            label={t.noteLabel}
            hint={t.noteLeft(Math.max(0, MAX_NOTE - noteLength))}
            error={noteError ?? undefined}
          >
            {({ id, describedBy }) => (
              <Textarea
                id={id}
                aria-describedby={describedBy}
                value={note}
                placeholder={t.notePlaceholder}
                onChange={(e) => {
                  setNote(e.target.value);
                  setNoteError(null);
                }}
              />
            )}
          </Field>
          <div className="flex flex-wrap gap-2">
            <Button
              type="button"
              disabled={review.isPending || !diffShown}
              onClick={() => void act('approve')}
            >
              {review.isPending && review.variables.action === 'approve' ? t.approving : t.approve}
            </Button>
            <Button
              type="button"
              variant="outline"
              disabled={review.isPending}
              onClick={() => void act('reject')}
            >
              {review.isPending && review.variables.action === 'reject' ? t.rejecting : t.reject}
            </Button>
          </div>
        </form>
      )}
    </>
  );
}

function Loaded({ kind, slug }: { kind: ArtifactKind; slug: string }) {
  const artifact = useArtifact(kind, slug);
  const [error, setError] = useState<string | null>(null);
  const alert = error !== null && <ErrorAlert message={error} />;
  if (artifact.isError) {
    return isApiError(artifact.error) && artifact.error.status === 404 ? (
      <EmptyState title={kindText(kind).notFound} />
    ) : (
      <ErrorAlert message={artifactErrorText(artifact.error)} />
    );
  }
  if (artifact.data === undefined) return <Skeleton className="h-40 w-full" />;
  const view = artifact.data;
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-4">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold">
          {t.pageTitle(view.pending?.name ?? (view.name || view.slug))}
        </h1>
        <nav className="flex gap-4 text-sm">
          <Link to="/reviews" className="text-primary underline underline-offset-4">
            {t.backToQueue}
          </Link>
          <Link to={artifactUrl(kind, slug)} className="text-primary underline underline-offset-4">
            {t.openArtifact}
          </Link>
        </nav>
      </header>
      {alert}
      {view.pending === null ? (
        <EmptyState title={t.nothingPending} />
      ) : (
        <Review artifact={view} pending={view.pending} onError={setError} />
      )}
    </div>
  );
}

/** `/reviews/:kind/:slug`: the pending version's diff with Approve and Reject for a reviewer. */
export function ReviewPage() {
  const { kind: rawKind = '', slug = '' } = useParams();
  const kind = ArtifactKind.safeParse(rawKind);
  if (!kind.success) return <EmptyState title={strings.access.notFound} />;
  return <Loaded kind={kind.data} slug={slug} />;
}
