import { PlusIcon } from 'lucide-react';
import { useId, useState, type ReactElement, type ReactNode } from 'react';
import { Field } from '@/components/Field.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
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
import { Input } from '@/components/ui/input';
import { strings } from '@/strings.ts';
import type { DraftFile } from './draft.ts';
import { isTooLarge } from './limits.ts';
import { parsePath } from './paths.ts';

const t = strings.editor;

/** A window that begins anew each time it is opened: its content goes with it. */
function FileDialog({
  trigger,
  title,
  children,
}: {
  trigger: ReactElement;
  title: string;
  children: (close: () => void) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger render={trigger} />
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        {children(() => setOpen(false))}
      </DialogContent>
    </Dialog>
  );
}

const Cancel = () => <DialogClose render={<Button variant="outline">{t.cancel}</Button>} />;

/** Said when it comes, which the text under a field is not. */
const Refusal = ({ id, text }: { id: string; text: string | null }) => (
  <div id={id} role="alert" className="text-sm wrap-anywhere text-destructive empty:absolute">
    {text !== null && <VisibleText text={text} />}
  </div>
);

/** The field that is refused also reads out why, before its hint. */
const withRefusal = (error: string | null, refusal: string, hint: string | undefined) =>
  error === null ? hint : [refusal, hint].filter(Boolean).join(' ');

function NewFileForm({
  taken,
  onAdd,
}: {
  taken: (path: string) => boolean;
  onAdd: (path: string) => void;
}) {
  const [path, setPath] = useState('');
  const [error, setError] = useState<string | null>(null);
  const refusal = useId();

  function add() {
    if (path.trim() === '') return setError(t.pathRequired);
    const parsed = parsePath(path.trim());
    if ('error' in parsed) return setError(parsed.error);
    if (taken(parsed.path)) return setError(t.pathExists);
    onAdd(parsed.path);
  }

  return (
    <form
      className="flex flex-col gap-5"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        add();
      }}
    >
      <Field label={t.newFile.path} hint={t.newFile.hint}>
        {({ id, describedBy }) => (
          <Input
            id={id}
            value={path}
            placeholder={t.newFile.placeholder}
            spellCheck={false}
            autoComplete="off"
            aria-invalid={error !== null || undefined}
            aria-describedby={withRefusal(error, refusal, describedBy)}
            onChange={(e) => {
              setPath(e.target.value);
              setError(null);
            }}
          />
        )}
      </Field>
      <Refusal id={refusal} text={error} />
      <DialogFooter>
        <Cancel />
        <Button type="submit">{t.newFile.add}</Button>
      </DialogFooter>
    </form>
  );
}

/** Asks for the path of a new empty text file; `onAdd` gets it normalised and free. */
export function NewFileDialog({
  taken,
  onAdd,
  locked,
}: {
  taken: (path: string) => boolean;
  onAdd: (path: string) => void;
  locked: boolean;
}) {
  const button = (
    <Button variant="outline" size="sm" disabled={locked} focusableWhenDisabled>
      <PlusIcon aria-hidden />
      {t.newFile.open}
    </Button>
  );
  return (
    <FileDialog trigger={button} title={t.newFile.open}>
      {(close) => (
        <NewFileForm
          taken={taken}
          onAdd={(path) => {
            onAdd(path);
            close();
          }}
        />
      )}
    </FileDialog>
  );
}

/** The files under their paths in `folder`, or why one of them is refused: then none is taken. */
function uploadsOf(picked: File[], folder: string): DraftFile[] | { error: string } {
  const uploads: DraftFile[] = [];
  for (const file of picked) {
    if (isTooLarge(file.size)) return { error: t.limits.file(file.name) };
    const parsed = parsePath(folder === '' ? file.name : `${folder}/${file.name}`);
    if ('error' in parsed) return { error: t.upload.refused(file.name, parsed.error) };
    uploads.push({ path: parsed.path, kind: 'upload', file, size: file.size });
  }
  return uploads;
}

function UploadForm({
  entry,
  onUpload,
}: {
  entry: string;
  onUpload: (files: DraftFile[]) => void;
}) {
  const [folder, setFolder] = useState('');
  const [error, setError] = useState<string | null>(null);
  const refusal = useId();
  return (
    <>
      <Field label={t.upload.folder} hint={t.upload.folderHint(entry)}>
        {({ id, describedBy }) => (
          <Input
            id={id}
            value={folder}
            placeholder={t.upload.folderPlaceholder}
            spellCheck={false}
            autoComplete="off"
            aria-describedby={describedBy}
            onChange={(e) => {
              setFolder(e.target.value);
              setError(null);
            }}
          />
        )}
      </Field>
      <Field label={t.upload.files} hint={t.upload.limits}>
        {({ id, describedBy }) => (
          <Input
            id={id}
            type="file"
            multiple
            aria-invalid={error !== null || undefined}
            aria-describedby={withRefusal(error, refusal, describedBy)}
            onChange={(e) => {
              const picked = [...(e.target.files ?? [])];
              // Refused, the same file can be chosen again.
              e.target.value = '';
              if (picked.length === 0) return;
              const uploads = uploadsOf(picked, folder.trim());
              if ('error' in uploads) setError(uploads.error);
              else onUpload(uploads);
            }}
          />
        )}
      </Field>
      <Refusal id={refusal} text={error} />
      <DialogFooter>
        <Cancel />
      </DialogFooter>
    </>
  );
}

/** Takes files from the disk as soon as they are chosen, under normalised paths. */
export function UploadDialog({
  entry,
  onUpload,
  locked,
}: {
  entry: string;
  onUpload: (files: DraftFile[]) => void;
  locked: boolean;
}) {
  const button = (
    <Button variant="outline" size="sm" disabled={locked} focusableWhenDisabled>
      {t.upload.open}
    </Button>
  );
  return (
    <FileDialog trigger={button} title={t.upload.title}>
      {(close) => (
        <UploadForm
          entry={entry}
          onUpload={(files) => {
            onUpload(files);
            close();
          }}
        />
      )}
    </FileDialog>
  );
}
