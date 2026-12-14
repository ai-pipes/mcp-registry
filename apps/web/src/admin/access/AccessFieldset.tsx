import { useId, useRef, type ReactNode } from 'react';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { GroupsInput } from '@/admin/servers/GroupsInput.tsx';
import { PeoplePicker } from '@/admin/users/PeoplePicker.tsx';
import { strings } from '@/strings.ts';
import type { AccessValue } from './accessModel.ts';

const t = strings.accessField;

interface FieldProps {
  label: string;
  /** The control's id; a generated one when omitted. */
  id?: string | undefined;
  hint?: string | undefined;
  error?: string | undefined;
  children: (a: {
    id: string;
    invalid: true | undefined;
    describedBy: string | undefined;
  }) => ReactNode;
}

/** Label, control, hint and the error under it (wired with aria-invalid / aria-describedby). */
export function Field({ label, id: givenId, hint, error, children }: FieldProps) {
  const generated = useId();
  const id = givenId ?? generated;
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const describedBy = [error ? errorId : null, hint ? hintId : null].filter(Boolean).join(' ');
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      {children({
        id,
        invalid: error ? true : undefined,
        describedBy: describedBy || undefined,
      })}
      {error && (
        <p id={errorId} className="text-sm text-destructive">
          {error}
        </p>
      )}
      {hint && (
        <p id={hintId} className="text-sm text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}

export interface AccessFieldsetProps {
  legend: string;
  /** Prefix of the ids of the groups and people inputs, unique on the page. */
  idPrefix: string;
  value: AccessValue;
  onChange: (v: AccessValue) => void;
  errors?: { groups?: string | undefined; users?: string | undefined } | undefined;
}

/** Who an access lets in: everyone, or the groups (`GroupsInput`) and people (`PeoplePicker`) named. */
export function AccessFieldset({ legend, idPrefix, value, onChange, errors }: AccessFieldsetProps) {
  // `GroupsInput` changes the groups and the draft in one event: each change builds on the last.
  const latest = useRef(value);
  latest.current = value;
  const change = (patch: Partial<AccessValue>) => {
    latest.current = { ...latest.current, ...patch };
    onChange(latest.current);
  };
  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-1 text-sm font-medium">{legend}</legend>
      <RadioGroup
        value={value.kind}
        onValueChange={(v) => (v === 'all' || v === 'groups') && change({ kind: v })}
      >
        <div className="flex items-center gap-2">
          <RadioGroupItem value="all" aria-label={t.all} />
          <span className="text-sm">{t.all}</span>
        </div>
        <div className="flex items-center gap-2">
          <RadioGroupItem value="groups" aria-label={t.groupsOnly} />
          <span className="text-sm">{t.groupsOnly}</span>
        </div>
      </RadioGroup>
      {value.kind === 'groups' && (
        <>
          <Field
            label={t.groups}
            id={`${idPrefix}-groups`}
            hint={t.groupsHint}
            error={errors?.groups}
          >
            {({ id, invalid, describedBy }) => (
              <GroupsInput
                id={id}
                value={value.groups}
                onChange={(groups) => change({ groups })}
                draft={value.groupsDraft}
                onDraftChange={(groupsDraft) => change({ groupsDraft })}
                invalid={invalid}
                describedBy={describedBy}
              />
            )}
          </Field>
          <Field
            label={t.people}
            id={`${idPrefix}-people`}
            hint={t.peopleHint}
            error={errors?.users}
          >
            {({ id, invalid, describedBy }) => (
              <PeoplePicker
                id={id}
                value={value.users}
                onChange={(users) => change({ users })}
                invalid={invalid}
                describedBy={describedBy}
              />
            )}
          </Field>
        </>
      )}
    </fieldset>
  );
}
