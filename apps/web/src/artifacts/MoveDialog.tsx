import type { ArtifactView } from '@mcp/contracts';
import { useId, useRef, useState } from 'react';
import { useMoveArtifact } from '@/api/artifactMutations.ts';
import { useArtifactAccess, useFolders } from '@/api/artifacts.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { together, useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { FolderSelect } from './FolderSelect.tsx';
import { MoveChanges, opensToEveryone, type AccessChange, type Move } from './MoveChanges.tsx';
import { moveTargets } from './moveTargets.ts';

const t = strings.artifacts.actions;

/** Where the artifact can go, and what going to the chosen folder changes. */
function useMove(artifact: ArtifactView, chosen: string | null) {
  const { kind, slug } = artifact;
  const { me } = useAuth();
  const isAdmin = me?.role === 'admin';
  const [openedAt] = useState(() => Date.now());
  const folders = useLoaded(useFolders('all'));
  const { offered, notOffered } = moveTargets(artifact, folders.data ?? [], {
    userId: me?.userId ?? '',
    isAdmin,
  });
  const to = offered.find((f) => f.slug === chosen);
  const asks = { enabled: isAdmin && to !== undefined };
  const now = useLoaded(useArtifactAccess(kind, slug, {}, asks));
  const after = useLoaded(
    useArtifactAccess(kind, slug, to ? { folder: to.slug } : {}, asks),
    to?.slug,
  );
  let access: AccessChange | undefined;
  // Not an answer kept from before: people act on what they read here.
  if (
    asks.enabled &&
    now.data &&
    after.data &&
    Math.min(now.updatedAt, after.updatedAt) >= openedAt
  )
    access = { now: now.data, after: after.data };
  const known = isAdmin
    ? now.known !== undefined && after.known !== undefined
    : folders.known !== undefined;
  const move: Move | undefined =
    to && (access !== undefined || !isAdmin)
      ? {
          artifact,
          from: folders.data?.find((f) => f.slug === artifact.folder.slug),
          to,
          access,
          known,
        }
      : undefined;
  let failed: string = move
    ? strings.artifactAccess.move.stale
    : strings.artifactAccess.move.failed;
  if (folders.failure) failed = folders.data ? t.foldersStale : t.foldersFailed;
  const request = together(asks.enabled ? [folders, now, after] : [folders]);
  return {
    artifact,
    offered,
    notOffered,
    to,
    move,
    /** The list of folders is not out of date: what it lacks is not there. */
    listed: folders.known !== undefined,
    ready: move !== undefined && known && folders.known !== undefined,
    failed,
    request,
    loading: !request.failure && (folders.loading || (to !== undefined && !move)),
  };
}

/** One opening of the window. */
function MoveForm({
  artifact,
  move,
  onMoved,
}: {
  artifact: ArtifactView;
  move: ReturnType<typeof useMoveArtifact>;
  onMoved: () => void;
}) {
  const id = useId();
  const body = useRef<HTMLDivElement>(null);
  const [chosen, setChosen] = useState<string | null>(null);
  /** The folder for which "everyone will see it" was confirmed: another choice asks again. */
  const [confirmedFor, setConfirmedFor] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const live = useMove(artifact, chosen);
  // The artifact is in its new folder before the window closes: until then it shows what was asked.
  const [sent, setSent] = useState<typeof live | null>(null);
  const shown = sent ?? live;
  const { offered, notOffered, to, listed, request } = shown;
  const confirmed = to !== undefined && confirmedFor === to.slug;
  const ready =
    shown.ready && shown.move !== undefined && (confirmed || !opensToEveryone(shown.move));

  async function confirm() {
    if (to === undefined || !ready) return;
    setError(null);
    setSent(live);
    try {
      await move.mutateAsync(to.slug);
      notify.success(t.moved(visibleText(to.name)));
      onMoved();
    } catch (e) {
      setError(e);
      setSent(null);
    }
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle className="pr-10 wrap-anywhere">
          <VisibleText text={t.moveTitle(shown.artifact.name || shown.artifact.slug)} />
        </DialogTitle>
      </DialogHeader>
      <div ref={body} tabIndex={-1} className="flex min-w-0 flex-col gap-5 outline-none">
        {offered.length > 0 && (
          <div className="flex flex-col gap-2">
            <Label htmlFor={id} className="block wrap-anywhere">
              <VisibleText text={t.moveFolder(shown.artifact.folder.name)} />
            </Label>
            <FolderSelect
              id={id}
              folders={offered}
              value={to?.slug ?? null}
              onChange={(slug) => {
                setChosen(slug);
                setConfirmedFor(null);
                setError(null);
              }}
            />
          </div>
        )}
        {listed && offered.length === 0 && <p>{t.noOtherFolders}</p>}
        {listed && notOffered.length > 0 && (
          <p className="text-[0.8125rem] wrap-anywhere text-muted-foreground">
            <VisibleText
              text={t.notOffered(notOffered.map(({ folder, why }) => ({ name: folder.name, why })))}
            />
          </p>
        )}
        {request.failure && (
          <ListAlert
            title={shown.failed}
            message={artifactErrorText(request.failure)}
            {...request.retry}
            results={body}
          />
        )}
        {shown.loading && (
          <div role="status">
            <span className="sr-only">{strings.common.loading}</span>
            <Skeleton className="h-28 w-full" />
          </div>
        )}
        {shown.move && (
          <MoveChanges
            move={shown.move}
            confirmed={confirmed}
            onConfirmed={(yes) => setConfirmedFor(yes && to ? to.slug : null)}
          />
        )}
        {error !== null && <ErrorAlert message={artifactErrorText(error)} />}
      </div>
      <DialogFooter>
        <DialogClose render={<Button variant="outline" disabled={sent !== null} />}>
          {offered.length > 0 ? strings.confirm.cancel : strings.common.close}
        </DialogClose>
        {offered.length > 0 && (
          <Button disabled={sent !== null || !ready} onClick={() => void confirm()}>
            {t.move}
          </Button>
        )}
      </DialogFooter>
    </>
  );
}

/**
 * Moves the artifact to another active folder. What the move changes is on screen before it can be
 * made, and one that shows the artifact to everyone waits for a separate confirmation. Any refusal
 * is shown as the server sent it.
 */
export function MoveDialog({ artifact }: { artifact: ArtifactView }) {
  const move = useMoveArtifact(artifact.kind, artifact.slug);
  const [open, setOpen] = useState(false);
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!move.isPending) setOpen(next);
      }}
    >
      <DialogTrigger render={<Button variant="outline">{t.move}</Button>} />
      <DialogContent>
        <MoveForm artifact={artifact} move={move} onMoved={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}
