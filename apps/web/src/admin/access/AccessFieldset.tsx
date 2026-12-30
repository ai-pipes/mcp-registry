import { useId, useRef } from 'react';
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
  /** The label of the first choice, kind `all`; "Everyone" unless given. */
  allLabel?: string | undefined;
  /** Under the first choice. */
  allHint?: string | undefined;
  /** The label of the choice of groups and people, and what is said under it. */
  groupsLabel?: string | undefined;
  groupsHint?: string | undefined;
  /** A choice before the others: nobody at all. While it is selected, `value` does not count. */
  nobody?: { label: string; selected: boolean; onSelect: () => void } | undefined;
  /** Prefix of the ids of the groups and people inputs, unique on the page. */
  idPrefix: string;
  value: AccessValue;
  onChange: (v: AccessValue) => void;
  errors?: { groups?: string | undefined; users?: string | undefined } | undefined;
}

function Choice({
  value,
  label,
  hint,
}: {
  value: string;
  label: string;
  hint?: string | undefined;
}) {
  const id = useId();
  return (
    <div className="flex flex-col gap-0.5">
      <Label className="font-normal">
        <RadioGroupItem value={value} aria-describedby={hint === undefined ? undefined : id} />
        {label}
      </Label>
      {hint !== undefined && (
        <p id={id} className="pl-[25px] text-[0.8125rem] text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}

/** Who an access lets in: everyone, or the groups (`GroupsInput`) and people (`PeoplePicker`) named. */
export function AccessFieldset({
  legend,
  allLabel = t.all,
  allHint,
  groupsLabel = t.groupsOnly,
  groupsHint,
  nobody,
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
      <RadioGroup
        value={nobody?.selected ? 'nobody' : value.kind}
        onValueChange={(v) => {
          if (v === 'nobody') nobody?.onSelect();
          else if (v === 'all' || v === 'groups') change({ kind: v });
        }}
      >
        {nobody && <Choice value="nobody" label={nobody.label} />}
        <Choice value="all" label={allLabel} hint={allHint} />
        <Choice value="groups" label={groupsLabel} hint={groupsHint} />
      </RadioGroup>
      {value.kind === 'groups' && !nobody?.selected && (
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
                showHidden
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
