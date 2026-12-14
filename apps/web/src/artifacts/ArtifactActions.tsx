import type { ArtifactView } from '@mcp/contracts';
import { Link } from 'react-router';
import { useSetArtifactArchived } from '@/api/artifactMutations.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { Button } from '@/components/ui/button';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { artifactUrl } from './kinds.ts';
import { MoveDialog } from './MoveDialog.tsx';
import { useFolderRights } from './rights.ts';

const t = strings.artifacts.actions;

function ArchiveButton({ artifact }: { artifact: ArtifactView }) {
  const { kind, slug } = artifact;
  const archived = artifact.status === 'archived';
  const mutation = useSetArtifactArchived(kind, slug);
  const label = archived ? t.unarchive : t.archive;
  return (
    <ConfirmDialog
      trigger={<Button variant="outline">{label}</Button>}
      title={archived ? t.unarchiveTitle(kind) : t.archiveTitle(kind)}
      description={archived ? undefined : t.archiveHint}
      confirmLabel={label}
      destructive={!archived}
      errorText={artifactErrorText}
      onConfirm={async () => {
        await mutation.mutateAsync(!archived);
        notify.success(archived ? t.unarchived(kind) : t.archived(kind));
      }}
    />
  );
}

/**
 * The actions on the artifact page. Without the server's publish right in the folder only History
 * shows. Unarchive needs only that right (the server answers 409 for an archived folder); Archive, Edit
 * and Move also need an active folder and an active artifact.
 */
export function ArtifactActions({ artifact }: { artifact: ArtifactView }) {
  const { canPublish, folderActive } = useFolderRights(artifact.folder.slug);
  const archived = artifact.status === 'archived';
  const active = !archived;
  const writable = canPublish && folderActive && active;
  return (
    <div className="flex flex-wrap items-center gap-2">
      {artifact.version !== null && (
        <Button
          variant="outline"
          render={<Link to={artifactUrl(artifact.kind, artifact.slug, 'history')} />}
        >
          {t.history}
        </Button>
      )}
      {writable && (
        <Button
          variant="outline"
          render={<Link to={artifactUrl(artifact.kind, artifact.slug, 'edit')} />}
        >
          {t.edit}
        </Button>
      )}
      {(archived || writable) && canPublish && <ArchiveButton artifact={artifact} />}
      {writable && <MoveDialog artifact={artifact} />}
    </div>
  );
}
