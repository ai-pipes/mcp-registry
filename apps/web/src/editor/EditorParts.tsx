import type { ArtifactKind, FolderView } from '@mcp/contracts';
import { useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { FolderSelect } from '@/artifacts/FolderSelect.tsx';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { codePoints } from '@/lib/text.ts';
import { strings } from '@/strings.ts';

/** The server's bound on a change message, in code points. */
const MAX_MESSAGE = 2000;
const t = strings.editor;

interface NewArtifactFieldsProps {
  kind: ArtifactKind;
  folders: FolderView[];
  folder: string;
  onFolderChange: (folder: string) => void;
  folderError: string | null;
  slug: string;
  onSlugChange: (slug: string) => void;
  slugError: string | null;
  slugHint: string;
}

/** What publishing into the folder leads to; nothing about an audience the server does not tell. */
function folderHint(kind: ArtifactKind, folder: FolderView | undefined): string {
  return [
    folder?.audience === undefined ? '' : t.folderAudience[folder.audience](kind),
    folder?.review === 'required' ? t.folderReview : '',
  ]
    .filter(Boolean)
    .join(' ');
}

/** Folder and slug of a new artifact, each with its refusal under it. */
export function NewArtifactFields({
  kind,
  folders,
  folder,
  onFolderChange,
  folderError,
  slug,
  onSlugChange,
  slugError,
  slugHint,
}: NewArtifactFieldsProps) {
  const hint = folderHint(
    kind,
    folders.find((f) => f.slug === folder),
  );
  const describedBy = [folderError ? `${kind}-folder-error` : '', hint ? `${kind}-folder-hint` : '']
    .filter(Boolean)
    .join(' ');
  return (
    <div className="flex max-w-md flex-col gap-2">
      <Label id={`${kind}-folder-label`}>{t.folder}</Label>
      <FolderSelect
        folders={folders}
        value={folder}
        onChange={onFolderChange}
        labelledBy={`${kind}-folder-label`}
        invalid={folderError !== null || undefined}
        describedBy={describedBy || undefined}
      />
      {hint !== '' && (
        <p id={`${kind}-folder-hint`} aria-live="polite" className="text-sm text-muted-foreground">
          {hint}
        </p>
      )}
      {folderError && (
        <p id={`${kind}-folder-error`} role="alert" className="text-sm text-destructive">
          {folderError}
        </p>
      )}
      <Label htmlFor={`${kind}-slug`}>{t.slug}</Label>
      <Input
        id={`${kind}-slug`}
        value={slug}
        maxLength={200}
        autoComplete="off"
        spellCheck={false}
        aria-invalid={slugError !== null || undefined}
        aria-describedby={slugError ? `${kind}-slug-error ${kind}-slug-hint` : `${kind}-slug-hint`}
        onChange={(e) => onSlugChange(e.target.value)}
      />
      <p id={`${kind}-slug-hint`} className="text-sm text-muted-foreground">
        {slugHint}
      </p>
      {slugError && (
        <p id={`${kind}-slug-error`} role="alert" className="text-sm text-destructive">
          {slugError}
        </p>
      )}
    </div>
  );
}

interface SaveFormProps {
  kind: ArtifactKind;
  slug: string | undefined;
  message: string;
  onMessageChange: (message: string) => void;
  formError: string | null;
  saving: boolean;
  /** Save is not offered yet (e.g. a field the server would refuse). */
  disabled?: boolean;
  onSave: () => void;
}

/**
 * The change message (counted in code points like the server, so no `maxLength`, which counts
 * UTF-16 units), the form's refusal, Save, and Cancel back to the artifact (or the list).
 */
export function SaveForm({
  kind,
  slug,
  message,
  onMessageChange,
  formError,
  saving,
  disabled = false,
  onSave,
}: SaveFormProps) {
  const [messageError, setMessageError] = useState<string | null>(null);
  const length = codePoints(message);
  return (
    <form
      className="flex flex-col gap-3"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        if (length > MAX_MESSAGE) {
          setMessageError(t.messageTooLong);
          return;
        }
        onSave();
      }}
    >
      <Field
        id="change-message"
        label={t.message}
        hint={t.messageLeft(Math.max(0, MAX_MESSAGE - length))}
        error={messageError ?? undefined}
      >
        {({ id, invalid, describedBy }) => (
          <Textarea
            id={id}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            value={message}
            placeholder={t.messagePlaceholder}
            onChange={(e) => {
              onMessageChange(e.target.value);
              setMessageError(null);
            }}
          />
        )}
      </Field>
      {formError !== null && <ErrorAlert message={formError} />}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={saving || disabled}>
          {saving ? t.saving : t.save}
        </Button>
        <Link
          to={slug === undefined ? artifactUrl(kind) : artifactUrl(kind, slug)}
          className={buttonVariants({ variant: 'outline' })}
        >
          {t.cancel}
        </Link>
      </div>
    </form>
  );
}

/** A plain notice above the editor. */
export function Notice({ children }: { children: ReactNode }) {
  return <p className="rounded-md border bg-muted px-3 py-2 text-sm">{children}</p>;
}
