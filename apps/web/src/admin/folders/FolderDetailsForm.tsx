import { CreateFolderRequest, type FolderView } from '@mcp/contracts';
import { useState, type FormEvent } from 'react';
import { useCreateFolder, useUpdateFolder } from '@/api/artifactMutations.ts';
import { isApiError } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { notify } from '@/lib/notify.ts';
import { codePoints } from '@/lib/text.ts';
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
 * The folder's details: slug (only when creating), name and description. `folder` set edits it
 * (`PUT`), absent creates (`POST`); `onSaved` gets the folder the server answered with.
 */
export function FolderDetailsForm({
  folder,
  onSaved,
}: {
  folder?: FolderView;
  onSaved: (folder: FolderView) => void;
}) {
  const creating = folder === undefined;
  const create = useCreateFolder();
  const update = useUpdateFolder(folder?.slug ?? '');
  const [slug, setSlug] = useState('');
  const [name, setName] = useState(folder?.name ?? '');
  const [description, setDescription] = useState(folder?.description ?? '');
  const [errors, setErrors] = useState<Errors>({});
  const [formError, setFormError] = useState<unknown>(null);
  const [saving, setSaving] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    const trimmed = { name: name.trim(), description: description.trim() };
    const found = check(creating ? slug : undefined, trimmed.name, trimmed.description);
    setErrors(found);
    setFormError(null);
    if (Object.keys(found).length > 0) return;
    setSaving(true);
    try {
      const saved = creating
        ? await create.mutateAsync({ slug, ...trimmed })
        : await update.mutateAsync(trimmed);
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
      {creating && (
        <Field label={t.fields.slug} hint={t.slugHint} error={errors.slug}>
          {({ id, invalid, describedBy }) => (
            <Input
              id={id}
              aria-invalid={invalid}
              aria-describedby={describedBy}
              value={slug}
              maxLength={64}
              autoComplete="off"
              onChange={(e) => setSlug(e.target.value)}
            />
          )}
        </Field>
      )}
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
      {formError !== null && <ErrorAlert message={artifactErrorText(formError)} />}
      <div>
        <Button type="submit" disabled={saving}>
          {creating ? (saving ? t.creating : t.create) : saving ? t.saving : t.save}
        </Button>
      </div>
    </form>
  );
}
