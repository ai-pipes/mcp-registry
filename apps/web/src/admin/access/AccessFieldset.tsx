import { useRef } from 'react';
import { Field } from '@/components/Field.tsx';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { GroupsInput } from '@/admin/servers/GroupsInput.tsx';
import { PeoplePicker } from '@/admin/users/PeoplePicker.tsx';
import { strings } from '@/strings.ts';
import type { AccessValue } from './accessModel.ts';

const t = strings.accessField;

export interface AccessFieldsetProps {
  legend: string;
  /** Without the choice of everyone: groups and people only. */
  groupsOnly?: boolean | undefined;
  /** The label of the first choice, kind `all`; "Everyone" unless given. */
  allLabel?: string | undefined;
  /** Prefix of the ids of the groups and people inputs, unique on the page. */
  idPrefix: string;
  value: AccessValue;
  onChange: (v: AccessValue) => void;
  errors?: { groups?: string | undefined; users?: string | undefined } | undefined;
}

/** Who an access lets in: everyone, or the groups (`GroupsInput`) and people (`PeoplePicker`) named. */
export function AccessFieldset({
  legend,
  allLabel = t.all,
  groupsOnly = false,
  idPrefix,
  value,
  onChange,
  errors,
}: AccessFieldsetProps) {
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
      {!groupsOnly && (
        <RadioGroup
          value={value.kind}
          onValueChange={(v) => (v === 'all' || v === 'groups') && change({ kind: v })}
        >
          <Label className="font-normal">
            <RadioGroupItem value="all" />
            {allLabel}
          </Label>
          <Label className="font-normal">
            <RadioGroupItem value="groups" />
            {t.groupsOnly}
          </Label>
        </RadioGroup>
      )}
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
