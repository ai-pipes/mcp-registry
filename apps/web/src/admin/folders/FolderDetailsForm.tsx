import { CreateFolderRequest, type FolderView } from '@mcp/contracts';
import { FolderIcon } from 'lucide-react';
import { useState, type FormEvent, type ReactNode } from 'react';
import { isApiError } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { Bar } from '@/components/Bar.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { VisibleText } from '@/components/VisibleText.tsx';
import { notify } from '@/lib/notify.ts';
import { codePoints } from '@/lib/text.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.folders;

type FieldName = 'slug' | 'name' | 'description';
type Errors = Partial<Record<FieldName, string>>;

/** The bounds of the request, checked on the trimmed values (the domain trims first). */
function check(slug: string | undefined, name: string, description: string): Errors {
  const errors: Errors = {};
  if (slug !== undefined && !CreateFolderRequest.shape.slug.safeParse(slug).success) {
    errors.slug = t.slugInvalid;
  }
  if (name === '') errors.name = t.nameRequired;
  else if (codePoints(name) > 100) errors.name = t.nameTooLong;
  else if (name.includes('\0')) errors.name = t.noNul;
  if (description === '') errors.description = t.descriptionRequired;
  else if (codePoints(description) > 1000) errors.description = t.descriptionTooLong;
  else if (description.includes('\0')) errors.description = t.noNul;
  return errors;
}

/** Which field a refusal belongs to, with its text; null for the form alert. */
function fieldOf(error: unknown): { field: FieldName; text: string } | null {
  if (!isApiError(error)) return null;
  if (error.code === 'exists') return { field: 'slug', text: t.slugTaken };
  if (error.code === 'invalid_slug') return { field: 'slug', text: artifactErrorText(error) };
  if (error.code === 'invalid_folder') {
    // `folder name must be …`, `folder description must be …`; the NUL one names both: an alert.
    if (error.message.startsWith('folder name must '))
      return { field: 'name', text: error.message };
    if (error.message.startsWith('folder description must ')) {
      return { field: 'description', text: error.message };
    }
  }
  if (error.code === 'invalid_request') {
    for (const field of ['slug', 'name', 'description'] as const) {
      if (error.message.startsWith(`${field}: `)) return { field, text: error.message };
    }
  }
  return null;
}

/**
 * The folder's details: slug (only when creating), name and description. With `folder` it edits that
 * one; `onSaved` gets the folder the server answered with.
 */
export function FolderDetailsForm({
  folder,
  save,
  onSaved,
  cancel,
}: {
  folder?: FolderView;
  save: (values: CreateFolderRequest) => Promise<FolderView>;
  onSaved: (folder: FolderView) => void;
  /** The way out without saving, beside the button. */
  cancel: ReactNode;
}) {
  const creating = folder === undefined;
  const [slug, setSlug] = useState('');
  const [name, setName] = useState(folder?.name ?? '');
  const [description, setDescription] = useState(folder?.description ?? '');
  const [errors, setErrors] = useState<Errors>({});
  const [formError, setFormError] = useState<unknown>(null);
  const [saving, setSaving] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (saving) return;
    const trimmed = { name: name.trim(), description: description.trim() };
    const found = check(creating ? slug : undefined, trimmed.name, trimmed.description);
    setErrors(found);
    setFormError(null);
    if (Object.keys(found).length > 0) return;
    setSaving(true);
    try {
      const saved = await save({ slug: folder?.slug ?? slug, ...trimmed });
      notify.success(creating ? t.created : t.saved);
      onSaved(saved);
    } catch (error) {
      const field = fieldOf(error);
      if (field && (creating || field.field !== 'slug')) setErrors({ [field.field]: field.text });
      else setFormError(error);
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="flex flex-col gap-4" noValidate onSubmit={(e) => void submit(e)}>
      <Field label={t.fields.name} error={errors.name}>
        {({ id, invalid, describedBy }) => (
          <Input
            id={id}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            value={name}
            autoComplete="off"
            onChange={(e) => setName(e.target.value)}
          />
        )}
      </Field>
      {creating && (
        <Field label={t.fields.slug} hint={t.slugHint} error={errors.slug}>
          {({ id, invalid, describedBy }) => (
            <Input
              id={id}
              aria-invalid={invalid}
              aria-describedby={describedBy}
              value={slug}
              maxLength={64}
              placeholder={t.slugPlaceholder}
              autoComplete="off"
              onChange={(e) => setSlug(e.target.value)}
            />
          )}
        </Field>
      )}
      <Field label={t.fields.description} error={errors.description}>
        {({ id, invalid, describedBy }) => (
          <Textarea
            id={id}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            value={description}
            rows={3}
            onChange={(e) => setDescription(e.target.value)}
          />
        )}
      </Field>
      {creating ? (
        <Bar tone="info" icon={FolderIcon}>
          {t.createOpen}
        </Bar>
      ) : (
        <p className="text-[0.8125rem] wrap-anywhere text-muted-foreground">
          <VisibleText text={t.slugStays(folder.slug)} />
        </p>
      )}
      {formError !== null && <ErrorAlert message={artifactErrorText(formError)} />}
      <div className={cn('flex flex-wrap gap-2.5', !creating && 'flex-row-reverse')}>
        <Button type="submit" disabled={saving} focusableWhenDisabled>
          {creating ? (saving ? t.creating : t.create) : saving ? t.saving : t.save}
        </Button>
        {cancel}
      </div>
    </form>
  );
}
