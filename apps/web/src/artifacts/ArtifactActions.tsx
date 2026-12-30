import type { ArtifactView } from '@mcp/contracts';
import { RefreshCwIcon } from 'lucide-react';
import { useState, type RefObject } from 'react';
import { Link } from 'react-router';
import { useSetArtifactArchived } from '@/api/artifactMutations.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Button } from '@/components/ui/button';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { artifactUrl } from './kinds.ts';
import { MoveDialog } from './MoveDialog.tsx';
import { useFolderRights } from './rights.ts';

const t = strings.artifacts.actions;

type Heir = RefObject<HTMLElement | null>;

function ArchiveButton({ artifact, heir }: { artifact: ArtifactView; heir: Heir }) {
  const { kind, slug } = artifact;
  const archived = artifact.status === 'archived';
  const mutation = useSetArtifactArchived(kind, slug);
  // What was asked: the answer changes the button before the question has closed.
  const [restores, setRestores] = useState(archived);
  const name = visibleText(artifact.name || slug);
  // Nobody has got what was never published, and it has no history.
  const hintFor = artifact.version === null ? 'unpublished' : kind;
  return (
    <ConfirmDialog
      trigger={
        // One button for both, so that it has the focus after the question.
        <HandOverButton
          heir={heir}
          size="default"
          variant={archived ? 'outline' : 'ghost'}
          className={
            archived
              ? undefined
              : 'text-destructive hover:text-destructive aria-expanded:text-destructive'
          }
        >
          {archived && <RefreshCwIcon aria-hidden />}
          {archived ? t.restore : t.archive}
        </HandOverButton>
      }
      onOpenChange={(open) => {
        if (open) setRestores(archived);
      }}
      title={restores ? t.restoreTitle(name) : t.archiveTitle(name)}
      description={(restores ? t.restoreHint : t.archiveHint)[hintFor]}
      confirmLabel={restores ? t.restore : t.archive}
      destructive={!restores}
      errorText={artifactErrorText}
      onConfirm={async () => {
        await mutation.mutateAsync(!restores);
        notify.success(restores ? t.restored(name) : t.archived(name));
      }}
    />
  );
}

/**
 * What a publisher may do with a skill or subagent; nothing for anybody else, nor in an archived
 * folder. An archived one is only restored.
 */
export function ArtifactActions({ artifact, heir }: { artifact: ArtifactView; heir: Heir }) {
  const { canPublish, folderActive } = useFolderRights(artifact.folder.slug);
  if (!canPublish || !folderActive) return null;
  const active = artifact.status === 'active';
  return (
    <div className="-mt-2.5 flex flex-wrap items-center gap-2.5">
      {active && (
        <Button
          variant="outline"
          render={<Link to={artifactUrl(artifact.kind, artifact.slug, 'edit')} />}
        >
          {t.edit}
        </Button>
      )}
      {active && <MoveDialog artifact={artifact} heir={heir} />}
      <ArchiveButton artifact={artifact} heir={heir} />
    </div>
  );
}
