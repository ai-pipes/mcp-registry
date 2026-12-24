import type { FolderView } from '@mcp/contracts';
import { useState, type FormEvent } from 'react';
import { useClearFolderPolicy, useSetFolderPolicy } from '@/api/artifactMutations.ts';
import { isApiError } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { Warning } from '@/artifacts/Warning.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { AccessFieldset } from '../access/AccessFieldset.tsx';
import { accessFieldOf } from '../access/accessModel.ts';
import {
  policyBodyOf,
  policyErrorOf,
  policyFormOf,
  sentFields,
  type PolicyErrors,
  type PolicyForm,
} from './policyModel.ts';

const t = strings.policy;

/** The access field a refusal belongs to, or null for the form alert. */
function errorsOf(error: unknown, sent: PolicyForm): PolicyErrors | null {
  if (!isApiError(error)) return null;
  const named = policyErrorOf(error.code, error.message);
  if (named) return { [named.field]: { [named.sub]: named.text } };
  // `unknown user <id>` names no access: the one listing that person (the first, if several).
  const id = /^unknown user (\S+)$/.exec(error.message)?.[1];
  if (id !== undefined && accessFieldOf(error.code, error.message) === 'users') {
    const field = sentFields(sent).find(
      (f) => sent[f].kind === 'groups' && sent[f].users.includes(id),
    );
    if (field) return { [field]: { users: error.message } };
  }
  return null;
}

/**
 * The folder's policy (admins): who sees it, who publishes, whether versions need review and who
 * reviews. Saving gives the folder its own policy; "Use the default policy" removes it.
 */
export function PolicyEditor({ folder }: { folder: FolderView }) {
  const setPolicy = useSetFolderPolicy(folder.slug);
  const clearPolicy = useClearFolderPolicy(folder.slug);
  const [form, setForm] = useState<PolicyForm>(() => policyFormOf(folder.policy));
  const [errors, setErrors] = useState<PolicyErrors>({});
  const [formError, setFormError] = useState<string | null>(null);

  function reset(saved: FolderView) {
    setForm(policyFormOf(saved.policy));
    setErrors({});
    setFormError(null);
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setFormError(null);
    const built = policyBodyOf(form);
    if (!built.ok) {
      setErrors(built.errors);
      if (built.form !== undefined) setFormError(built.form);
      return;
    }
    setErrors({});
    const sent = form;
    try {
      const saved = await setPolicy.mutateAsync(built.body);
      notify.success(t.saved);
      reset(saved);
    } catch (error) {
      const mapped = errorsOf(error, sent);
      if (mapped) setErrors(mapped);
      else setFormError(artifactErrorText(error));
    }
  }

  const access = (field: 'visibility' | 'publishers' | 'reviewers', legend: string) => (
    <AccessFieldset
      legend={legend}
      idPrefix={`policy-${field}`}
      value={form[field]}
      onChange={(v) => setForm((prev) => ({ ...prev, [field]: v }))}
      errors={errors[field]}
    />
  );

  return (
    <section className="flex flex-col gap-4">
      <h2 className="text-xl font-semibold">{t.title}</h2>
      {folder.ownPolicy === false && (
        <p className="text-sm text-muted-foreground">{t.defaultPolicy}</p>
      )}
      <form className="flex flex-col gap-5" noValidate onSubmit={(e) => void submit(e)}>
        {formError !== null && <ErrorAlert message={formError} />}
        {access('visibility', t.visibility)}
        {access('publishers', t.publishers)}
        {form.visibility.kind === 'groups' && form.publishers.kind === 'all' && (
          <Warning>{t.openPublishers}</Warning>
        )}
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-1 text-sm font-medium">{t.review}</legend>
          <RadioGroup
            value={form.review}
            onValueChange={(v) =>
              (v === 'none' || v === 'required') && setForm((prev) => ({ ...prev, review: v }))
            }
          >
            <Label className="font-normal">
              <RadioGroupItem value="none" />
              {t.reviewNone}
            </Label>
            <Label className="font-normal">
              <RadioGroupItem value="required" />
              {t.reviewRequired}
            </Label>
          </RadioGroup>
          <p className="text-sm text-muted-foreground">{t.reviewHint}</p>
        </fieldset>
        {form.review === 'required' && access('reviewers', t.reviewers)}
        <div className="flex gap-2">
          <Button type="submit" disabled={setPolicy.isPending}>
            {setPolicy.isPending ? t.saving : t.save}
          </Button>
          {folder.ownPolicy === true && (
            <ConfirmDialog
              trigger={
                <Button type="button" variant="outline">
                  {t.useDefault}
                </Button>
              }
              title={t.useDefaultTitle}
              description={t.useDefaultDescription}
              confirmLabel={t.useDefault}
              errorText={artifactErrorText}
              onConfirm={async () => {
                const saved = await clearPolicy.mutateAsync(undefined);
                notify.success(t.cleared);
                reset(saved);
              }}
            />
          )}
        </div>
      </form>
    </section>
  );
}
