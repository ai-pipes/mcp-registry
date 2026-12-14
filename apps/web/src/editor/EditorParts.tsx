import type { ArtifactKind, FolderView } from '@mcp/contracts';
import { useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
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
  const items = folders.map((f) => ({ value: f.slug, label: f.name }));
  return (
    <div className="flex max-w-md flex-col gap-2">
      <Label id={`${kind}-folder-label`}>{t.folder}</Label>
      <Select
        items={items}
        value={folder}
        onValueChange={(v) => {
          if (typeof v === 'string') onFolderChange(v);
        }}
      >
        <SelectTrigger
          aria-labelledby={`${kind}-folder-label`}
          aria-invalid={folderError !== null || undefined}
          aria-describedby={folderError ? `${kind}-folder-error` : undefined}
          className="w-full"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {items.map((f) => (
            <SelectItem key={f.value} value={f.value}>
              {f.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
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
