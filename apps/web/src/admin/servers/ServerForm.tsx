import { ServerView, type CreateServerRequest } from '@mcp/contracts';
import { useMutation } from '@tanstack/react-query';
import { useId, useState, type FormEvent } from 'react';
import { AccessFieldset } from '@/admin/access/AccessFieldset.tsx';
import { api } from '@/api/client.ts';
import { isAnswerLost, isApiError } from '@/api/errors.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { Button } from '@/components/ui/button';
import { Textarea } from '@/components/ui/textarea';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import {
  accessOf,
  build,
  initialState,
  serverErrorField,
  withAccess,
  type FieldErrors,
  type FormState,
} from './formModel.ts';
import { LimitFields } from './LimitFields.tsx';
import { useRefreshServers } from './serverActions.ts';
import { SignInFields } from './SignInFields.tsx';
import { TextField } from './TextField.tsx';

const t = strings.form;

/** The form of a new server. One that exists is edited by parts on its page. */
export function ServerForm({ onSaved }: { onSaved: (server: ServerView) => void }) {
  const formId = useId();
  const refresh = useRefreshServers();
  const [f, setF] = useState<FormState>(() => initialState());
  const [errors, setErrors] = useState<FieldErrors>({});
  const [formError, setFormError] = useState<unknown>(null);
  const change = (patch: Partial<FormState>) => setF((prev) => ({ ...prev, ...patch }));

  const save = useMutation({
    mutationFn: (body: CreateServerRequest) => api.post('/api/servers', body, ServerView),
    gcTime: 0, // it holds the typed secret; `submit` resets it after the answer
    onSuccess: async (saved) => {
      change({ secret: '' }); // a typed secret is never kept after saving
      await refresh();
      notify.success(strings.servers.created);
      onSaved(saved);
    },
    onError: (e) => {
      if (isApiError(e)) {
        const mapped = serverErrorField(e.code, e.message);
        if (mapped) return setErrors({ [mapped.field]: mapped.text });
        if (e.code.startsWith('invalid_')) return setFormError(e.message);
      }
      setFormError(e);
    },
  });

  function submit(e: FormEvent) {
    e.preventDefault();
    setFormError(null);
    const built = build(f, 'create');
    if (!built.ok) return setErrors(built.errors);
    setErrors({});
    save.mutate(built.body, { onSettled: () => save.reset() });
  }

  return (
    <form className="flex max-w-2xl flex-col gap-5" noValidate onSubmit={submit}>
      {formError !== null && (
        <ErrorAlert
          title={isAnswerLost(formError) ? t.maybeSaved : t.errorTitle}
          {...(typeof formError === 'string' ? { message: formError } : { error: formError })}
        />
      )}
      <TextField
        label={t.slug}
        hint={t.slugHint}
        error={errors.slug}
        maxLength={64}
        value={f.slug}
        onChange={(slug) => change({ slug })}
      />
      <TextField
        label={t.name}
        error={errors.name}
        maxLength={100}
        value={f.name}
        onChange={(name) => change({ name })}
      />
      <Field label={t.description} hint={t.descriptionHint} error={errors.description}>
        {({ id, invalid, describedBy }) => (
          <Textarea
            id={id}
            value={f.description}
            maxLength={500}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => change({ description: e.target.value })}
          />
        )}
      </Field>
      <TextField
        label={t.url}
        hint={t.urlHint}
        error={errors.url}
        value={f.url}
        onChange={(url) => change({ url })}
      />
      <h2 className="font-medium">{t.signIn}</h2>
      <SignInFields f={f} errors={errors} onChange={change} secretCleared={false} />
      <AccessFieldset
        legend={t.access}
        idPrefix={`${formId}-access`}
        value={accessOf(f)}
        onChange={(v) => setF((prev) => withAccess(prev, v))}
        errors={{ groups: errors.groups, users: errors.users }}
      />
      <LimitFields f={f} errors={errors} onChange={change} creating />
      <div>
        <Button type="submit" disabled={save.isPending}>
          {save.isPending ? strings.common.saving : strings.common.save}
        </Button>
      </div>
    </form>
  );
}
