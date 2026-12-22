import type { ArtifactView } from '@mcp/contracts';
import { useState } from 'react';
import { useMoveArtifact } from '@/api/artifactMutations.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { MoveChanges, opensToEveryone } from './MoveChanges.tsx';
import { useFolderRights, usePublishableFolders } from './rights.ts';

const t = strings.artifacts.actions;

/**
 * Moves the artifact to another active folder. A review-required target is offered only when the
 * server will take the move: the caller reviews there and (unless an admin) did not write the
 * current version. Any refusal is still shown as the server sent it. What the move changes is on
 * screen, and one that shows the artifact to everyone waits for a separate confirmation.
 */
export function MoveDialog({ artifact }: { artifact: ArtifactView }) {
  const { me } = useAuth();
  const folders = usePublishableFolders();
  const { folder: from, isAdmin } = useFolderRights(artifact.folder.slug);
  const move = useMoveArtifact(artifact.kind, artifact.slug);
  const [open, setOpen] = useState(false);
  const [chosen, setChosen] = useState<string | null>(null);
  /** The folder for which "everyone will see it" was confirmed: another choice asks again. */
  const [confirmedFor, setConfirmedFor] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);

  const ownVersion = me?.role !== 'admin' && artifact.current?.authorId === me?.userId;
  const targets = folders.filter(
    (f) =>
      f.slug !== artifact.folder.slug && (f.review !== 'required' || (f.canReview && !ownVersion)),
  );
  const target = targets.find((f) => f.slug === chosen) ?? targets[0];
  const confirmed = target !== undefined && confirmedFor === target.slug;
  const blocked = target !== undefined && opensToEveryone(from, target) && !confirmed;

  function onOpenChange(next: boolean) {
    if (move.isPending) return;
    setOpen(next);
    if (next) {
      setChosen(null);
      setConfirmedFor(null);
      setError(null);
    }
  }

  function choose(slug: unknown) {
    setChosen(String(slug));
    setConfirmedFor(null);
  }

  async function confirm() {
    if (target === undefined || blocked) return;
    setError(null);
    try {
      await move.mutateAsync(target.slug);
      notify.success(t.moved(target.name));
      setOpen(false);
    } catch (e) {
      setError(e);
    }
  }

  const items = targets.map((f) => ({ value: f.slug, label: f.name }));
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogTrigger render={<Button variant="outline">{t.move}</Button>} />
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t.moveTitle(artifact.kind)}</DialogTitle>
          {target === undefined && <DialogDescription>{t.noOtherFolders}</DialogDescription>}
        </DialogHeader>
        {target !== undefined && (
          <div className="flex flex-col gap-2">
            <Label htmlFor="move-folder">{t.moveFolder}</Label>
            <Select value={target.slug} onValueChange={choose} items={items}>
              <SelectTrigger id="move-folder" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {items.map((i) => (
                  <SelectItem key={i.value} value={i.value}>
                    {i.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {target.review === 'required' && (
              <p className="text-sm text-muted-foreground">{t.moveNeedsReview}</p>
            )}
            <MoveChanges
              artifact={artifact}
              from={from}
              to={target}
              isAdmin={isAdmin}
              confirmed={confirmed}
              onConfirmed={(yes) => setConfirmedFor(yes ? target.slug : null)}
            />
          </div>
        )}
        {error !== null && <ErrorAlert message={artifactErrorText(error)} />}
        {target !== undefined && (
          <DialogFooter>
            <Button disabled={move.isPending || blocked} onClick={() => void confirm()}>
              {t.move}
            </Button>
          </DialogFooter>
        )}
      </DialogContent>
    </Dialog>
  );
}
