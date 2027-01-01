import { AccessFieldset } from '@/admin/access/AccessFieldset.tsx';
import { Field } from '@/components/Field.tsx';
import { Textarea } from '@/components/ui/textarea';
import { strings } from '@/strings.ts';
import { newServer } from './addServer.ts';
import { Fold } from './Fold.tsx';
import { accessOf, isPrefix, PREFIX_MAX, type FieldErrors } from './formModel.ts';
import { keepEnter } from './keepEnter.ts';
import { LimitFields, NewToolsField } from './LimitFields.tsx';
import { SignInFields } from './SignInFields.tsx';
import { TextField } from './TextField.tsx';
import { UnknownGroups } from './UnknownGroups.tsx';
import type { AddServer } from './useAddServer.ts';

const t = strings.servers.add;
const form = strings.form;
const access = strings.servers.page.access;

const USUAL = newServer();
const NO_ERRORS: FieldErrors = {};

interface StepProps {
  add: AddServer;
}

const errorsIn = ({ problem }: AddServer) => problem?.fields ?? NO_ERRORS;

/** What the server is called and where it is. */
export function AddressStep({ add }: StepProps) {
  const { f, change } = add;
  const errors = errorsIn(add);
  return (
    <>
      <TextField
        label={form.url}
        hint={form.urlHint}
        error={errors.url}
        inputMode="url"
        placeholder={t.urlExample}
        value={f.url}
        onChange={(url) => change({ url })}
      />
      <TextField
        label={form.name}
        error={errors.name}
        maxLength={100}
        placeholder={t.nameExample}
        value={f.name}
        onChange={(name) => change({ name })}
      />
      <TextField
        label={form.slug}
        hint={t.prefixHint(isPrefix(f.slug) ? f.slug.trim() : null)}
        error={errors.slug}
        maxLength={PREFIX_MAX}
        value={f.slug}
        onChange={(slug) => change({ slug })}
      />
      <Field label={form.description} hint={t.descriptionHint} error={errors.description}>
        {({ id, invalid, describedBy }) => (
          <Textarea
            id={id}
            value={f.description}
            maxLength={500}
            placeholder={t.descriptionExample}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => change({ description: e.target.value })}
          />
        )}
      </Field>
    </>
  );
}

export function SignInStep({ add }: StepProps) {
  const { f, change, problem, secretLost } = add;
  return (
    <SignInFields
      f={f}
      errors={errorsIn(add)}
      onChange={change}
      secretCleared={false}
      secretLost={secretLost ? t.secretGone[secretLost] : undefined}
      refusal={problem?.n}
    />
  );
}

/** Who can use the server from the start, and how much. */
export function AccessStep({ add }: StepProps) {
  const { f, onlyMe, change, problem } = add;
  const errors = errorsIn(add);
  return (
    <>
      <div onKeyDown={keepEnter}>
        <AccessFieldset
          legend={access.legend}
          legendHidden
          first={{ label: t.me, hint: t.meHint, selected: onlyMe, onSelect: add.chooseMe }}
          allLabel={access.all}
          groupsLabel={access.some}
          groupsHint={t.someHint}
          idPrefix="new-server-access"
          value={accessOf(f)}
          onChange={add.chooseAccess}
          errors={errors}
          groupsNote={<UnknownGroups picked={f.groups} />}
        />
      </div>
      <hr />
      <NewToolsField f={f} onChange={change} hint={t.newToolsHint} />
      <Fold
        title={t.limits}
        unusual={f.dailyLimit !== USUAL.dailyLimit || f.timeoutSeconds !== USUAL.timeoutSeconds}
        errors={errors}
        refusal={problem?.n}
        fields={['dailyLimit', 'timeoutMs']}
      >
        <LimitFields f={f} errors={errors} onChange={change} />
      </Fold>
    </>
  );
}
