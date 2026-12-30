import type { FolderView } from '@mcp/contracts';
import { useState } from 'react';
import { useUpdateFolder } from '@/api/artifactMutations.ts';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog';
import { VisibleText } from '@/components/VisibleText.tsx';
import { strings } from '@/strings.ts';
import { FolderDetailsForm } from './FolderDetailsForm.tsx';

const t = strings.folders;

/** The name and the description of a folder, in a window. */
export function EditFolderDialog({ folder }: { folder: FolderView }) {
  const { mutateAsync, isPending } = useUpdateFolder(folder.slug);
  const [open, setOpen] = useState(false);
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!isPending) setOpen(next);
      }}
    >
      <DialogTrigger render={<Button variant="outline">{t.edit}</Button>} />
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="pr-10 wrap-anywhere">
            <VisibleText text={t.editTitle(folder.name)} />
          </DialogTitle>
        </DialogHeader>
        <FolderDetailsForm
          folder={folder}
          save={({ name, description }) => mutateAsync({ name, description })}
          onSaved={() => setOpen(false)}
          cancel={
            <DialogClose render={<Button type="button" variant="outline" disabled={isPending} />}>
              {strings.confirm.cancel}
            </DialogClose>
          }
        />
      </DialogContent>
    </Dialog>
  );
}
