import type { ArtifactView, MoveArtifactRequest } from '@mcp/contracts';
import { useId, useRef, useState, type RefObject } from 'react';
import { useMoveArtifact } from '@/api/artifactMutations.ts';
import { useArtifact, useArtifactAccess, useFolders } from '@/api/artifacts.ts';
import { isApiError, isOutdated } from '@/api/errors.ts';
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
import { focusAfterDialog } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { useStillHere } from '@/lib/useStillHere.ts';
import { together, useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { FolderSelect } from './FolderSelect.tsx';
import {
  isOut,
  MoveChanges,
  opensToEveryone,
  readOf,
  type AccessChange,
  type Move,
} from './MoveChanges.tsx';
import { moveTargets } from './moveTargets.ts';
import { sameState } from './sameState.ts';

const t = strings.artifacts.actions;
const changes = strings.artifactAccess.move;

/** What is on the screen was read at these, when the server tells it of all three. */
function seenOf({ artifact, from, to }: Move): MoveArtifactRequest['seen'] {
  return artifact.revision !== undefined &&
    from?.revision !== undefined &&
    to.revision !== undefined
    ? { artifact: artifact.revision, from: from.revision, to: to.revision }
    : undefined;
}

/** Whether the artifact and both folders are as they were, also in what `readOf` leaves out. */
const sameStates = (a: Move, b: Move): boolean =>
  sameState(a.artifact, b.artifact) &&
  sameState(a.to, b.to) &&
  (a.from && b.from ? sameState(a.from, b.from) : a.from === b.from);

/** Its text says why. */
class NotMoved extends Error {
  constructor(
    message: string,
    /** What the tick was given for is no longer so. */
    readonly untick = true,
  ) {
    super(message);
  }
}

/**
 * Where the artifact can go, and what going to the chosen folder changes. It rests only on answers
 * that came since the window was opened: people act on what they read here.
 */
function useMove(artifact: ArtifactView, chosen: string | null) {
  const { kind, slug } = artifact;
  const { me } = useAuth();
  const isAdmin = me?.role === 'admin';
  const [openedAt] = useState(() => Date.now());
  const fresh = (part: Loaded<unknown>) => part.data !== undefined && part.updatedAt >= openedAt;
  // The page has it already, perhaps from before somebody else moved it.
  const itselfQuery = useArtifact(kind, slug, { again: true });
  const foldersQuery = useFolders('all', { again: true });
  const itself = useLoaded(itselfQuery);
  const folders = useLoaded(foldersQuery);
  const list = fresh(itself) && fresh(folders) ? folders.data : undefined;
  const mine = { userId: me?.userId ?? '', isAdmin };
  const { offered, notOffered } = moveTargets(artifact, list ?? [], mine);
  const to = offered.find((f) => f.slug === chosen);
  const asks = { enabled: isAdmin && to !== undefined };
  const nowQuery = useArtifactAccess(kind, slug, {}, asks);
  const afterQuery = useArtifactAccess(kind, slug, to ? { folder: to.slug } : {}, asks);
  const now = useLoaded(nowQuery);
  const after = useLoaded(afterQuery, to?.slug);
  const access: AccessChange | undefined =
    asks.enabled && fresh(now) && fresh(after) && now.data && after.data
      ? { now: now.data, after: after.data }
      : undefined;
  const parts = asks.enabled ? [itself, folders, now, after] : [itself, folders];
  const known = parts.every((part) => part.known !== undefined);
  const move: Move | undefined =
    to && (access !== undefined || !isAdmin)
      ? {
          artifact,
          from: list?.find((f) => f.slug === artifact.folder.slug),
          to,
          access,
          known,
        }
      : undefined;

  /**
   * Asks the server whether the move still changes what is on the screen: another administrator may
   * have opened the folder since. What changes after these answers the server finds by the
   * revisions that were on the screen; who gets the skill by a baseline or a group is not in them.
   */
  async function check(): Promise<{ seen: MoveArtifactRequest['seen'] } | NotMoved> {
    const { changed, outdated, unknown, already, gone } = changes.notMoved;
    if (!move) return new NotMoved(unknown, false);
    const [view, all] = await Promise.all([itselfQuery.refetch(), foldersQuery.refetch()]);
    if (!view.isSuccess || !all.isSuccess) return new NotMoved(unknown, false);
    if (view.data.folder.slug === move.to.slug) return new NotMoved(already(move.to.name));
    const left = moveTargets(view.data, all.data, mine).offered;
    const target = left.find((f) => f.slug === move.to.slug);
    if (!target) return new NotMoved(gone(move.to.name, left.length > 0));
    // After the revisions: a folder changed between the two would pass for the one that was read.
    const [was, will] = isAdmin
      ? await Promise.all([nowQuery.refetch(), afterQuery.refetch()])
      : [undefined, undefined];
    if (isAdmin && !(was?.isSuccess && will?.isSuccess)) return new NotMoved(unknown, false);
    if (view.data.status !== 'active') return new NotMoved(changed);
    const latest: Move = {
      artifact: view.data,
      from: all.data.find((f) => f.slug === view.data.folder.slug),
      to: target,
      access: was?.data && will?.data ? { now: was.data, after: will.data } : undefined,
      known: true,
    };
    if (readOf(latest) !== readOf(move)) return new NotMoved(changed);
    return sameStates(latest, move) ? { seen: seenOf(move) } : new NotMoved(outdated);
  }

  let failed: string = move ? changes.stale : changes.failed;
  if (itself.failure) failed = t.artifactFailed(kind);
  else if (folders.failure) failed = t.foldersFailed;
  const request = together(parts);
  return {
    artifact,
    offered,
    notOffered,
    to,
    move,
    /** The list is there and not out of date: what it lacks is not there. */
    listed: list !== undefined && itself.known !== undefined && folders.known !== undefined,
    // Not while something is asked again: the answer may be that everyone will see it.
    ready: move !== undefined && known && !parts.some((part) => part.retry.retrying),
    check,
    failed,
    request,
    loading: !request.failure && (list === undefined || (to !== undefined && !move)),
  };
}

/** One opening of the window. */
function MoveForm({
  artifact,
  body,
  move,
  onMoved,
  busy,
  onBusy,
}: {
  artifact: ArtifactView;
  /** Takes the focus at the opening, and that of what goes. */
  body: RefObject<HTMLDivElement | null>;
  move: ReturnType<typeof useMoveArtifact>;
  onMoved: () => void;
  /** From the press of Move to its answer. */
  busy: boolean;
  onBusy: (busy: boolean) => void;
}) {
  const id = useId();
  const [chosen, setChosen] = useState<string | null>(null);
  /** For what "everyone will see it" was confirmed: another folder asks again. */
  const [confirmedFor, setConfirmedFor] = useState<{ to: string; out: boolean } | null>(null);
  const [error, setError] = useState<unknown>(null);
  const live = useMove(artifact, chosen);
  const stillHere = useStillHere();
  // The artifact is in its new folder before the window closes: until then it shows what was asked.
  const [sent, setSent] = useState<typeof live | null>(null);
  const shown = sent ?? live;
  // It no longer opens it to everyone, or was published meanwhile: that is another question.
  if (
    confirmedFor !== null &&
    shown.move &&
    (!opensToEveryone(shown.move) || isOut(shown.move) !== confirmedFor.out)
  ) {
    setConfirmedFor(null);
  }
  const { offered, notOffered, to, listed, request } = shown;
  const confirmed = to !== undefined && confirmedFor?.to === to.slug;
  const none = listed && offered.length === 0;
  const ready =
    !busy && shown.ready && shown.move !== undefined && (confirmed || !opensToEveryone(shown.move));

  async function confirm() {
    if (to === undefined || !ready) return;
    setError(null);
    onBusy(true);
    try {
      const found = await live.check();
      if (!stillHere()) return;
      if (found instanceof NotMoved) {
        setError(found);
        if (found.untick) setConfirmedFor(null);
        return;
      }
      setSent(live);
      await move.mutateAsync({ folder: to.slug, seen: found.seen });
      notify.success(t.moved(visibleText(to.name)));
      onMoved();
    } catch (e) {
      // Archived at that very moment, a folder is no longer what was on the screen either.
      const archived = isApiError(e) && e.code === 'archived';
      if (archived || isOutdated(e)) {
        const now = await live.check();
        if (now instanceof NotMoved) setError(now);
        else setError(archived ? e : new NotMoved(changes.notMoved.outdated));
        setConfirmedFor(null);
      } else {
        setError(e);
      }
      setSent(null);
    } finally {
      onBusy(false);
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
                // It is being moved to the one that is shown.
                if (busy) return;
                setChosen(slug);
                setConfirmedFor(null);
                setError(null);
              }}
            />
          </div>
        )}
        {none && <p>{t.noOtherFolders}</p>}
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
            heir={body}
            onConfirmed={(yes) => {
              if (busy) return;
              setConfirmedFor(
                yes && shown.move ? { to: shown.move.to.slug, out: isOut(shown.move) } : null,
              );
              setError(null);
            }}
          />
        )}
        {error !== null && (
          <ErrorAlert
            title={error instanceof NotMoved ? changes.notMoved.title : undefined}
            message={
              error instanceof NotMoved ? (
                <VisibleText text={error.message} />
              ) : (
                artifactErrorText(error)
              )
            }
          />
        )}
      </div>
      <DialogFooter>
        <DialogClose render={<Button variant="outline" disabled={busy} />}>
          {none ? strings.common.close : strings.confirm.cancel}
        </DialogClose>
        {!none && (
          // It may go off for a moment while it has the focus.
          <Button disabled={!ready} focusableWhenDisabled onClick={() => void confirm()}>
            {busy ? t.moving : t.move}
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
export function MoveDialog({
  artifact,
  heir,
}: {
  artifact: ArtifactView;
  /** Takes the focus when the window goes with its button: somebody archived or moved it. */
  heir: RefObject<HTMLElement | null>;
}) {
  const move = useMoveArtifact(artifact.kind, artifact.slug);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const body = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!busy) setOpen(next);
      }}
    >
      <DialogTrigger ref={trigger} render={<Button variant="outline">{t.move}</Button>} />
      <DialogContent initialFocus={body} finalFocus={() => focusAfterDialog(trigger.current, heir)}>
        <MoveForm
          artifact={artifact}
          body={body}
          move={move}
          onMoved={() => setOpen(false)}
          busy={busy}
          onBusy={setBusy}
        />
      </DialogContent>
    </Dialog>
  );
}
