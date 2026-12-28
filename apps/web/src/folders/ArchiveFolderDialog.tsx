import type { FolderView } from '@mcp/contracts';
import type { RefObject } from 'react';
import { useSetFolderArchived } from '@/api/artifactMutations.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.folders;

/**
 * The question before a folder is archived or restored. It is outside the row, which leaves the list
 * before the answer to the question is there.
 */
export function ArchiveFolderDialog({
  folder: { slug, name, status, counts },
  open,
  onOpenChange,
  heir,
}: {
  /** As it was when the question was asked. */
  folder: FolderView;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Takes the focus when the button that asked is gone. */
  heir: RefObject<HTMLElement | null>;
}) {
  const { mutateAsync } = useSetFolderArchived(slug);
  const finalFocus = useReturnFocus(open, heir);
  const shown = visibleText(name);
  const texts =
    status === 'archived'
      ? {
          title: t.restoreTitle(shown),
          description: t.restoreDescription,
          confirmLabel: t.restore,
          done: t.restored,
        }
      : {
          title: t.archiveTitle(shown),
          description: t.archiveDescription(counts.skill.active, counts.subagent.active),
          confirmLabel: t.archive,
          done: t.archived,
        };
  return (
    <ConfirmDialog
      trigger={null}
      open={open}
      onOpenChange={onOpenChange}
      title={texts.title}
      description={texts.description}
      confirmLabel={texts.confirmLabel}
      destructive={status === 'active'}
      errorText={artifactErrorText}
      finalFocus={finalFocus}
      onConfirm={async () => {
        await mutateAsync(status === 'active');
        notify.success(texts.done);
      }}
    />
  );
}
